package secretcommand

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
)

// SizeLimit is the most bytes read of what a command prints: no password or token is as long.
const SizeLimit = 65536

// Inside is set for a command, so that one which runs this tool again cannot go round for ever.
var Inside = brand.EnvVar("SECRET_COMMAND")

// Runner runs the commands that profiles give. The zero one is ready to use.
type Runner struct {
	// Context stops a command that is waited for, on Ctrl-C.
	Context context.Context
	// Env is added to a command's environment: the config file's proxy and certificates.
	Env func() []string
	// waits are how long it waits for what; the usual ones when nil.
	waits *waits
}

// waits are how long a Runner waits for what.
type waits struct {
	// limit is how long a command has, as a person may have a password to type into it, and
	// tell is after how long they are told what is being waited for.
	limit, tell time.Duration
	// moment is how long one that is told to stop has to put the terminal back as it was, and
	// how long its output is waited for once it has ended.
	moment time.Duration
}

var usualWaits = waits{limit: 2 * time.Minute, tell: 10 * time.Second, moment: time.Second}

// Read runs command, and is the secret it prints: an Auth error when it prints none.
func (r Runner) Read(command Command) (string, error) {
	if os.Getenv(Inside) != "" {
		return "", errs.Authf("%s is not run, as this is already inside a command like it", command.Setting).
			WithHint("give the profile that command uses its secret in the keychain, or in an environment variable")
	}
	program, err := command.Program()
	if err != nil {
		return "", err
	}
	name := command.ProgramName()
	printed, code, err := r.run(command, program)
	switch {
	case err != nil:
		return "", err
	case len(printed) > SizeLimit:
		return "", refused(command, "it is too long")
	case code != 0:
		how := fmt.Sprintf("ended with exit code %d", code)
		if code < 0 {
			how = fmt.Sprintf("was stopped by signal %d", -code)
		}
		return "", errs.Authf("%s %s, so %s gave no secret", name, how, command.Setting).
			WithHint("any message above this one is from %s: check that it works by itself", name)
	}
	secret, err := secretIn(printed)
	if err != nil {
		return "", refused(command, err.Error())
	}
	return secret, nil
}

func refused(command Command, why string) error {
	return errs.Authf("what %s printed is not taken for a secret: %s", command.ProgramName(), why).
		WithHint("%s must print the secret and nothing else, on one line", command.Setting)
}

// run is what the command writes to stdout, and its exit code: an error when it had no end of
// its own. The terminal is the command's meanwhile, so it can ask for what it needs and say what
// is wrong.
func (r Runner) run(command Command, program string) ([]byte, int, error) {
	waits, whole := usualWaits, r.Context
	if r.waits != nil {
		waits = *r.waits
	}
	if whole == nil {
		whole = context.Background()
	}
	ctx, stop := context.WithTimeout(whole, waits.limit)
	defer stop()
	output := &printed{stop: stop}
	running, err := prepared(ctx, program, command.Words[1:])
	if err != nil {
		return nil, 0, err
	}
	running.Stdout, running.Stderr, running.Env = output, os.Stderr, r.environment()
	// What is piped in to this tool is not the command's to read.
	if term.IsTerminal(int(os.Stdin.Fd())) {
		running.Stdin = os.Stdin
	}
	stopGently(running, waits.moment)

	name := command.ProgramName()
	slog.Debug("running " + name + " for " + command.Setting)
	telling := time.AfterFunc(waits.tell, func() {
		slog.Warn("waiting for " + name + ", which " + command.Setting + " runs")
	})
	defer telling.Stop()
	err = running.Run()

	var ended *exec.ExitError
	switch {
	// Something that it started, and left running, can hold its output open: that is read as far
	// as it goes once the command itself has ended.
	case err == nil, errors.Is(err, exec.ErrWaitDelay), len(output.data) > SizeLimit:
		return output.data, 0, nil
	case interrupted(whole):
		return nil, 0, whole.Err()
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, 0, errs.Authf("%s did not end in %g seconds, so %s gave no secret", name, waits.limit.Seconds(), command.Setting).
			WithHint("run %s by itself to see what it waits for", name)
	case errors.As(err, &ended):
		return output.data, process.ExitCode(ended), nil
	}
	return nil, 0, errs.Authf("%s could not be run for %s: %s", name, command.Setting, textfiles.Reason(err)).
		WithHint("check that %s works by itself", name)
}

// environment is this tool's own, with what takes the command through the config file's proxy,
// as the Azure CLI goes, and a mark that says what this is.
func (r Runner) environment() []string {
	env := os.Environ()
	if r.Env != nil {
		env = append(env, r.Env()...)
	}
	env = append(env, Inside+"=1")
	if runtime.GOOS == "windows" {
		// A batch file then finds what it runs on PATH, and not in the current folder first.
		env = append(env, "NoDefaultCurrentDirectoryInExePath=1")
	}
	return env
}

// stopGently has a command that is told to stop end by itself first, since the Ctrl+C that
// stops this tool reaches it too, and it may have the terminal's settings to put back. After a
// moment it is asked to, and after another it is made to.
func stopGently(running *exec.Cmd, moment time.Duration) {
	running.WaitDelay = moment
	running.Cancel = func() error {
		running.WaitDelay = 2 * moment
		time.AfterFunc(moment, func() {
			if running.Process.Signal(syscall.SIGTERM) != nil { // Windows cannot ask
				_ = running.Process.Kill()
			}
		})
		return nil
	}
}

// interrupted reports whether a person has stopped this tool. The Ctrl+C they do it with reaches
// the command too, which can end of it before this tool has heard.
func interrupted(whole context.Context) bool {
	select {
	case <-whole.Done():
		return true
	case <-time.After(50 * time.Millisecond):
		return false
	}
}

// printed is what a command has written to stdout. It is stopped once that is more than a
// secret can be.
type printed struct {
	data []byte
	stop context.CancelFunc
}

func (p *printed) Write(part []byte) (int, error) {
	if p.data = append(p.data, part...); len(p.data) > SizeLimit {
		p.stop()
		return 0, errors.New("that is more than a secret can be")
	}
	return len(part), nil
}
