package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

type fake struct {
	result Result
	err    error
	seen   []Request
	wait   bool
}

func (f *fake) Run(ctx context.Context, request Request) (Result, error) {
	f.seen = append(f.seen, request)
	if f.wait {
		<-ctx.Done()
	}
	return f.result, f.err
}

func found(string) (string, error) { return "/bin/tool", nil }

func TestARunGivesItsOutput(t *testing.T) {
	runner := &fake{result: Result{Stdout: `{"a": 1}`}}
	command := &Command{Name: "tool", Runner: runner, LookPath: found, Env: func() []string { return []string{"A=1"} }}
	value, err := command.RunJSON(context.Background(), "show", "--flag")
	if err != nil || value.(map[string]any)["a"] != float64(1) {
		t.Errorf("%v %v", value, err)
	}
	if runner.seen[0].Path != "/bin/tool" || runner.seen[0].Env[0] != "A=1" {
		t.Errorf("%+v", runner.seen[0])
	}
	runner.result.Stdout = " "
	if value, err := command.RunJSON(context.Background(), "show"); value != nil || err != nil {
		t.Errorf("%v %v", value, err)
	}
	runner.result.Stdout = "not json"
	if _, err := command.RunJSON(context.Background(), "show"); err == nil || err.Error() != "tool show did not return JSON" {
		t.Errorf("%v", err)
	}
}

func TestAFailedRunSaysWhyWithAHint(t *testing.T) {
	runner := &fake{result: Result{ExitCode: 2, Stderr: "\n  bad thing\n\n"}}
	command := &Command{Name: "tool", Runner: runner, LookPath: found, Kind: errs.Auth,
		HintFor: func(detail string) string { return "fix " + detail }}
	_, err := command.Run(context.Background(), "go", "--now")
	if !errs.Is(err, errs.Auth) || err.Error() != "tool go failed: bad thing" || errs.HintOf(err) != "fix bad thing" {
		t.Errorf("%v (%s)", err, errs.HintOf(err))
	}
	runner.result.Stderr = ""
	if _, err := command.RunWith(context.Background(), []string{"B=2"}, "go"); !strings.Contains(err.Error(), "exit code 2") {
		t.Errorf("%v", err)
	}
	runner.err, runner.result = errors.New("no such file"), Result{}
	if err := command.RunInteractive(context.Background(), nil, "login"); !strings.Contains(err.Error(), "cannot run tool login") {
		t.Errorf("%v", err)
	}
	if !runner.seen[len(runner.seen)-1].Interactive {
		t.Error("not interactive")
	}
}

func TestARunThatHangsTimesOut(t *testing.T) {
	command := &Command{Name: "tool", Runner: &fake{wait: true}, LookPath: found, Timeout: 2 * time.Millisecond}
	if _, err := command.Run(context.Background(), "wait"); err == nil || err.Error() != "tool wait timed out after 0.002s" {
		t.Errorf("%v", err)
	}
	if _, err := command.Attempt(context.Background(), "wait", "-now"); !errs.Is(err, errs.Command) || err.Error() != "tool wait timed out after 0.002s" {
		t.Errorf("%v", err)
	}
}

func TestARunThePersonStopsIsNoFailureOfTheTool(t *testing.T) {
	stopped, stop := context.WithCancel(context.Background())
	stop()
	// A tool that is stopped too can still have an exit code, or none.
	for _, result := range []Result{{ExitCode: 130}, {ExitCode: -2}} {
		command := &Command{Name: "tool", Runner: &fake{result: result}, LookPath: found}
		if _, err := command.Run(stopped, "go"); !errors.Is(err, context.Canceled) {
			t.Errorf("%v", err)
		}
		if _, err := command.Attempt(stopped, "go"); !errors.Is(err, context.Canceled) {
			t.Errorf("%v", err)
		}
	}
}

func TestAnAttemptGivesTheExitCodeAndEachStreamWithoutColour(t *testing.T) {
	runner := &fake{result: Result{ExitCode: 3, Stdout: "\x1b[1mchecked\x1b[0m\r\n", Stderr: "\n  \x1b[31mError: no\x1b[0m\xff\xff\n\n"}}
	command := &Command{Name: "tool", Runner: runner, LookPath: found}
	outcome, err := command.Attempt(context.Background(), "validate", "-json")
	if err != nil || outcome != (Outcome{Code: 3, Out: "checked", Err: "  Error: no\uFFFD\uFFFD"}) {
		t.Errorf("%+v %v", outcome, err)
	}
	// All of the one, then all of the other.
	if got := outcome.Text(); got != "checked\n  Error: no\uFFFD\uFFFD" {
		t.Errorf("%q", got)
	}
	if got := strings.Join(runner.seen[0].Args, " "); got != "validate -json" || len(runner.seen[0].Env) != 0 {
		t.Error(runner.seen[0])
	}
	command.Env = func() []string { return []string{"A=1"} }
	if _, err := command.AttemptWith(context.Background(), []string{"PWD=/module"}, "fmt"); err != nil || strings.Join(runner.seen[1].Env, " ") != "A=1 PWD=/module" {
		t.Errorf("%v %v", runner.seen[1], err)
	}
	for _, test := range []struct{ out, err, want string }{{"", "", ""}, {"", "no", "no"}, {"yes", "", "yes"}} {
		if got := (Outcome{Out: test.out, Err: test.err}).Text(); got != test.want {
			t.Errorf("%q and %q: %q", test.out, test.err, got)
		}
	}
}

func TestAToolThatIsThereButCannotStartIsAnError(t *testing.T) {
	for _, test := range []struct {
		err error
		why string
	}{
		{&fs.PathError{Op: "fork/exec", Path: "/bin/tool", Err: syscall.EACCES}, "Permission denied"},
		{errors.New("no words of the system"), "no words of the system"},
	} {
		command := &Command{Name: "tool", Runner: &fake{err: test.err}, LookPath: found}
		_, err := command.Attempt(context.Background(), "fmt", "-recursive")
		if !errs.Is(err, errs.Command) || err.Error() != "tool could not be run: "+test.why || errs.HintOf(err) != "check that tool works by itself" {
			t.Errorf("%v (%s)", err, errs.HintOf(err))
		}
		if _, err := command.Run(context.Background(), "fmt", "-recursive"); err == nil || !strings.HasPrefix(err.Error(), "cannot run tool fmt: ") {
			t.Errorf("%v", err)
		}
	}
}

func TestAnAttemptThatWasStoppedGaveNoAnswer(t *testing.T) {
	command := &Command{Name: "tool", Runner: &fake{result: Result{ExitCode: -9, Stdout: "half"}}, LookPath: found}
	if _, err := command.Attempt(context.Background(), "validate"); err == nil || err.Error() != "tool could not be run: it was stopped by signal 9" {
		t.Errorf("%v", err)
	}
}

func TestAMissingToolSaysHowToInstallIt(t *testing.T) {
	command := &Command{Name: "tool", InstallHint: "install it", LookPath: func(string) (string, error) {
		return "", errors.New("not found")
	}}
	if _, err := command.Run(context.Background()); errs.HintOf(err) != "install it" || !strings.Contains(err.Error(), "not on PATH") {
		t.Errorf("%v", err)
	}
}

func TestExecRunsARealProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sh")
	}
	result, err := Exec{}.Run(context.Background(), Request{Path: "/bin/sh", Args: []string{"-c", "echo out; echo err >&2; exit 3"}})
	if err != nil || result.Stdout != "out\n" || result.Stderr != "err\n" || result.ExitCode != 3 {
		t.Errorf("%+v %v", result, err)
	}
	result, err = Exec{}.Run(context.Background(), Request{Path: "/bin/sh", Args: []string{"-c", "kill -9 $$"}})
	if err != nil || result.ExitCode != -9 {
		t.Errorf("%+v %v", result, err)
	}
}

func TestARealProgramThatIsStoppedIsNotWaitedForThroughOneItHasStarted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sh")
	}
	started := filepath.Join(t.TempDir(), "started")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() {
		for _, err := os.Stat(started); err != nil && ctx.Err() == nil; _, err = os.Stat(started) {
			time.Sleep(5 * time.Millisecond)
		}
		stop()
	}()
	// The program it starts has its output too, and is still there when it goes.
	command := &Command{Name: "tool", Executable: "/bin/sh"}
	begun := time.Now()
	_, err := command.Attempt(ctx, "-c", `sleep 20 & touch "$0"; wait`, started)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	if took := time.Since(begun); took > 10*time.Second {
		t.Errorf("it took %s", took)
	}
}

func TestARealProgramThatCannotStartSaysWhyInTheSystemsWords(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs permissions and interpreters as POSIX has them")
	}
	for _, test := range []struct {
		text string
		mode os.FileMode
		why  string
	}{
		{"#!/bin/sh\n", 0o600, "Permission denied"}, {"just text\n", 0o700, "Exec format error"},
		{"#!/nowhere/sh\n", 0o700, "No such file or directory"},
	} {
		path := filepath.Join(t.TempDir(), "tool")
		if err := os.WriteFile(path, []byte(test.text), test.mode); err != nil {
			t.Fatal(err)
		}
		_, err := (&Command{Name: "tool", Executable: path}).Attempt(context.Background(), "go")
		if err == nil || err.Error() != "tool could not be run: "+test.why {
			t.Errorf("%v, want %s", err, test.why)
		}
	}
}

func TestAnExchangePassesBytesBothWaysAndNeverLogsOrShowsThem(t *testing.T) {
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })
	runner := &fake{result: Result{Stdout: "  k\xc3\xa4y\r\n\x1b[0m\n", Stderr: "n\xffte", ExitCode: 3}}
	command := &Command{Name: "vault", Runner: runner, LookPath: found}
	done, err := command.Exchange(context.Background(), []byte("s3cret"), "store", "soc-app")
	if err != nil || done.Stdout != runner.result.Stdout || done.Stderr != runner.result.Stderr || done.ExitCode != 3 {
		t.Errorf("%q %q %d %v", done.Stdout, done.Stderr, done.ExitCode, err)
	}
	if string(runner.seen[0].Stdin) != "s3cret" {
		t.Errorf("%q", runner.seen[0].Stdin)
	}
	shown := fmt.Sprintf("%v %+v %#v %v %+v %#v", done, done, done, runner.seen[0], runner.seen[0], runner.seen[0]) + logged.String()
	if strings.Contains(shown, "s3cret") || strings.Contains(shown, "k\xc3") || strings.Contains(shown, "115 51") {
		t.Error(shown)
	}
	if said := logged.String(); !strings.Contains(said, `msg="running vault"`) || strings.Contains(said, "soc-app") {
		t.Errorf("the log says %s", said)
	}
}

func TestAnExchangeWithAToolThatIsStoppedOrCannotStartIsAnError(t *testing.T) {
	for _, test := range []struct {
		runner *fake
		why    string
	}{
		{&fake{result: Result{ExitCode: -9}}, "stopped by signal 9"},
		{&fake{err: &fs.PathError{Op: "fork/exec", Path: "/bin/tool", Err: syscall.EACCES}}, "ermission denied"},
	} {
		command := &Command{Name: "vault", Runner: test.runner, LookPath: found}
		if _, err := command.Exchange(context.Background(), nil, "lookup"); !errs.Is(err, errs.Command) || !strings.Contains(err.Error(), test.why) {
			t.Errorf("%s: %v", test.why, err)
		}
	}
}

func TestARealProgramReadsWhatItIsGivenAndNothingOtherwise(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there is no cat")
	}
	command := &Command{Name: "cat"}
	for _, given := range []string{"p\xc3\xa4ss \r\n", ""} {
		done, err := command.Exchange(context.Background(), []byte(given))
		if err != nil || done.Stdout != given {
			t.Errorf("%q came back as %q: %v", given, done.Stdout, err)
		}
	}
	// It never gets this process's own standard input, which it could wait on.
	if done, err := command.Exchange(context.Background(), nil); err != nil || done.Stdout != "" {
		t.Errorf("%q %v", done.Stdout, err)
	}
}

func TestLongStderrIsCut(t *testing.T) {
	command := &Command{Name: "tool", Runner: &fake{result: Result{ExitCode: 1, Stderr: strings.Repeat("\u2502", 2000)}}, LookPath: found}
	// By its characters, so that none is cut in two.
	if _, err := command.Run(context.Background()); err.Error() != "tool failed: "+strings.Repeat("\u2502", 1000) {
		t.Errorf("%q", err)
	}
}
