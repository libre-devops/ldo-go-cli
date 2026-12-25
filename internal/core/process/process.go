// Package process runs an external command line tool: checked exit codes, a timeout, and
// readable errors. Vendor layers build on Command for their own tools (the Azure CLI,
// terraform, terraform-docs), saying how that tool's errors read and what to suggest.
// Output is returned to the caller but never logged, because it can hold a token.
package process

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/colour"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
)

// Request is one run of a program.
type Request struct {
	Path string
	Args []string
	// Env is added to the process's own environment.
	Env []string
	// Interactive connects the terminal instead of capturing output.
	Interactive bool
	Dir         string
	// Stdin is what the program reads; nothing when nil.
	Stdin []byte
}

// String is the program and its arguments: what it reads can be a secret.
func (r Request) String() string { return r.Path + " " + strings.Join(r.Args, " ") }

// GoString is String, so %#v leaves the rest out too.
func (r Request) GoString() string { return r.String() }

// Result is what a run gave back.
type Result struct {
	Stdout string
	Stderr string
	// ExitCode is the program's own, or, when a signal stopped it, the signal's number
	// below zero, as Python has it.
	ExitCode int
}

// String is the exit code: what the program wrote can be a secret.
func (r Result) String() string { return "exit code " + strconv.Itoa(r.ExitCode) }

// GoString is String, so %#v leaves the rest out too.
func (r Result) GoString() string { return r.String() }

// Runner runs a program; tests give a fake, so nothing real runs.
type Runner interface {
	Run(ctx context.Context, request Request) (Result, error)
}

// Exec runs programs for real.
type Exec struct{}

// Run runs request's program and waits for it.
func (Exec) Run(ctx context.Context, request Request) (Result, error) {
	command := exec.CommandContext(ctx, request.Path, request.Args...)
	command.Env = append(os.Environ(), request.Env...)
	command.Dir = request.Dir
	// Once it is told to stop, a program it has started that holds on to its output is not
	// waited for.
	command.Cancel = func() error {
		command.WaitDelay = time.Second
		return command.Process.Kill()
	}
	var stdout, stderr bytes.Buffer
	if request.Interactive {
		command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	} else {
		command.Stdout, command.Stderr = &stdout, &stderr
		if request.Stdin != nil {
			command.Stdin = bytes.NewReader(request.Stdin)
		}
	}
	err := command.Run()
	result := Result{Stdout: stdout.String(), Stderr: stderr.String()}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = ExitCode(exitErr)
		return result, nil
	}
	return result, err
}

// ExitCode is a program's exit code, or, when a signal stopped it, the signal's number below
// zero, as Python has it.
func ExitCode(ended *exec.ExitError) int {
	if status, ok := ended.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return -int(status.Signal())
	}
	return ended.ExitCode()
}

// Outcome is how a run ended: its exit Code, and what it wrote to stdout (Out) and to
// stderr (Err), without the colour that some tools write even to a pipe.
type Outcome struct {
	Code int
	Out  string
	Err  string
}

// Text is all it wrote: stdout, then stderr. Read as one stream, their lines could mix.
func (o Outcome) Text() string {
	if o.Out == "" || o.Err == "" {
		return o.Out + o.Err
	}
	return o.Out + "\n" + o.Err
}

// LookPath finds a program on PATH; tests give their own.
type LookPath func(name string) (string, error)

// Command runs one program, found on PATH by Name unless Executable is set.
type Command struct {
	Name        string
	Executable  string
	InstallHint string
	Runner      Runner
	// LookPath finds the program; FindProgram when nil.
	LookPath LookPath
	// Env is added to every run's environment.
	Env func() []string
	// Timeout bounds a run that is not interactive; two minutes when zero.
	Timeout time.Duration
	// CleanStderr is the error message from stderr; its lines joined when nil.
	CleanStderr func(string) string
	// HintFor is a next step for a failed run, when the message points to one.
	HintFor func(string) string
	// Kind is the error kind a failure is; Command when zero.
	Kind errs.Kind
}

func (c *Command) fail(format string, args ...any) *errs.Error {
	err := errs.Commandf(format, args...)
	if c.Kind != 0 {
		err.Kind = c.Kind
	}
	return err
}

// Path is the program's path, found on first use so that nothing needs it installed
// until it is run.
func (c *Command) Path() (string, error) {
	if c.Executable != "" {
		return c.Executable, nil
	}
	look := c.LookPath
	if look == nil {
		look = FindProgram
	}
	found, err := look(c.Name)
	if err != nil {
		return "", c.fail("'%s' is not on PATH", c.Name).WithHint("%s", c.InstallHint)
	}
	c.Executable = found
	return found, nil
}

// Run runs the program with args and returns its stdout: an error on a non-zero exit.
func (c *Command) Run(ctx context.Context, args ...string) (string, error) {
	return c.run(ctx, false, nil, args)
}

// RunWith runs the program with args and extra environment.
func (c *Command) RunWith(ctx context.Context, env []string, args ...string) (string, error) {
	return c.run(ctx, false, env, args)
}

// RunInteractive runs the program on the terminal, for one that asks a person something
// (a sign-in); it is not timed out.
func (c *Command) RunInteractive(ctx context.Context, env []string, args ...string) error {
	_, err := c.run(ctx, true, env, args)
	return err
}

func (c *Command) run(ctx context.Context, interactive bool, extra []string, args []string) (string, error) {
	result, err := c.start(ctx, c.label(args), Request{Args: args, Env: extra, Interactive: interactive})
	switch {
	case err != nil && isFinal(err):
		return "", err
	case err != nil:
		return "", c.fail("cannot run %s: %v", c.label(args), err)
	case result.ExitCode != 0:
		detail := c.Clean(result.Stderr)
		if detail == "" {
			detail = "exit code " + strconv.Itoa(result.ExitCode)
		}
		failure := c.fail("%s failed: %s", c.label(args), detail)
		if c.HintFor != nil {
			failure.Hint = c.HintFor(detail)
		}
		return "", failure
	}
	return result.Stdout, nil
}

// Attempt runs the program with args and says how it ended, whatever its exit code, for
// one whose exit code is its answer. The error is for a run that gave none: it could not be
// started, took too long, or was stopped.
func (c *Command) Attempt(ctx context.Context, args ...string) (Outcome, error) {
	return c.AttemptWith(ctx, nil, args...)
}

// AttemptWith is Attempt with extra environment.
func (c *Command) AttemptWith(ctx context.Context, env []string, args ...string) (Outcome, error) {
	result, err := c.ended(ctx, c.label(args), Request{Args: args, Env: env})
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Code: result.ExitCode, Out: plain(result.Stdout), Err: plain(result.Stderr)}, nil
}

// Exchange is Attempt for a program that is given a secret, or gives one: stdin is what it
// reads, and what it wrote comes back as it was, with nothing stripped. None of that is
// logged, nor are the arguments: only that the program was run.
func (c *Command) Exchange(ctx context.Context, stdin []byte, args ...string) (Result, error) {
	return c.ended(ctx, c.Name, Request{Args: args, Stdin: stdin})
}

// ended runs request to an end of its own: an error when it had none.
func (c *Command) ended(ctx context.Context, label string, request Request) (Result, error) {
	result, err := c.start(ctx, label, request)
	switch {
	case err != nil && isFinal(err):
		return Result{}, err
	case err != nil:
		return Result{}, c.notRun(textfiles.Reason(err))
	case result.ExitCode < 0:
		return Result{}, c.notRun("it was stopped by signal " + strconv.Itoa(-result.ExitCode))
	}
	return result, nil
}

func (c *Command) notRun(why string) error {
	return c.fail("%s could not be run: %s", c.Name, why).WithHint("check that %s works by itself", c.Name)
}

// start runs the program to its end, as request says but for its path. label is what a log
// and an error call the run. The error is to be passed on as it is when isFinal says so; any
// other is the system's own, for a program that could not be started.
func (c *Command) start(ctx context.Context, label string, request Request) (Result, error) {
	path, err := c.Path()
	if err != nil {
		return Result{}, err
	}
	slog.Debug("running " + label)
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	if !request.Interactive {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var env []string
	if c.Env != nil {
		env = c.Env()
	}
	runner := c.Runner
	if runner == nil {
		runner = Exec{}
	}
	request.Path, request.Env = path, append(env, request.Env...)
	result, err := runner.Run(ctx, request)
	switch ended := ctx.Err(); {
	case errors.Is(ended, context.DeadlineExceeded):
		return Result{}, c.fail("%s timed out after %gs", label, timeout.Seconds())
	case ended != nil:
		return Result{}, ended
	}
	return result, err
}

// isFinal reports whether an error of start says all there is to say: one of this tool's
// own, or that the person stopped the whole run.
func isFinal(err error) bool { return errs.As(err) != nil || errors.Is(err, context.Canceled) }

// RunJSON runs the program and reads its stdout as JSON (nil for no output).
func (c *Command) RunJSON(ctx context.Context, args ...string) (any, error) {
	out, err := c.Run(ctx, args...)
	if err != nil {
		return nil, err
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return nil, nil
	}
	var value any
	if err := json.Unmarshal([]byte(out), &value); err != nil {
		return nil, c.fail("%s did not return JSON", c.label(args))
	}
	return value, nil
}

func (c *Command) label(args []string) string {
	words := []string{c.Name}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			break
		}
		words = append(words, arg)
	}
	return strings.Join(words, " ")
}

// Clean is the error message in what the program wrote to stderr: as CleanStderr finds it,
// else its lines in one, cut to 1,000 characters.
func (c *Command) Clean(stderr string) string {
	if c.CleanStderr != nil {
		return c.CleanStderr(stderr)
	}
	var lines []string
	for _, line := range strings.Split(stderr, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	joined := []rune(strings.Join(lines, " "))
	return string(joined[:min(len(joined), 1000)])
}

// plain is what a program wrote to one stream, without colour or blank lines around it.
func plain(text string) string {
	text = textfiles.Readable(text)
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return strings.Trim(colour.Strip(text), "\n")
}
