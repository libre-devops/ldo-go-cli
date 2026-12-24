package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// signals skips a test where a program cannot be sent one, and makes sure that none of them is
// ignored, as they are when the tests themselves run under nohup.
func signals(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no signals to send")
	}
	all := []os.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE}
	signal.Notify(make(chan os.Signal, 1), all...)
	signal.Reset(all...)
}

// raise sends this program a signal.
func raise(t *testing.T, number syscall.Signal) {
	t.Helper()
	self, err := os.FindProcess(os.Getpid())
	if err == nil {
		err = self.Signal(number)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// ends waits for ctx to end, though not for ever.
func ends(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(20 * time.Second):
		t.Error("the signal stops nothing")
	}
}

func TestACommandThatIsToldToStopClearsUpFirst(t *testing.T) {
	signals(t)
	for number, want := range map[syscall.Signal]int{syscall.SIGTERM: 143, syscall.SIGHUP: 129, syscall.SIGPIPE: 141} {
		if number == syscall.SIGPIPE && runtime.GOOS == "darwin" {
			continue // Go takes no notice of one that is sent there: https://go.dev/issue/33384
		}
		cleared := false
		_, err := clearingUp(t.Context(), func(ctx context.Context) (string, error) {
			defer func() { cleared = true }()
			raise(t, number)
			ends(t, ctx)
			return "", ctx.Err()
		})
		var stopped *ExitStatus
		if !errors.As(err, &stopped) || stopped.Code != want || !cleared {
			t.Errorf("%v: %v, want exit %d (cleared up: %v)", number, err, want, cleared)
		}
		if signal.Ignored(number) {
			t.Errorf("%v is ignored afterwards", number)
		}
	}
}

// The test runs itself as a program whose log nothing reads any more, as with 2>&1 | head.
func TestALineOfTheLogThatNothingReadsClearsUpFirstToo(t *testing.T) {
	const unread = "LDO_GO_TEST_UNREAD_LOG"
	if os.Getenv(unread) != "" {
		_, err := clearingUp(t.Context(), func(ctx context.Context) (string, error) {
			_, _ = os.Stderr.WriteString("a line of the log\n")
			ends(t, ctx)
			return "", ctx.Err()
		})
		var stopped *ExitStatus
		if !errors.As(err, &stopped) {
			os.Exit(ExitError)
		}
		os.Exit(stopped.Code)
	}
	signals(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	_ = reader.Close()
	program := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	program.Env = append(os.Environ(), unread+"=1")
	program.Stderr = writer
	if err := program.Run(); program.ProcessState.ExitCode() != 141 {
		t.Errorf("%v, want exit 141", err)
	}
}

func TestASignalThatIsIgnoredStaysIgnored(t *testing.T) {
	signals(t)
	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	_, err := clearingUp(t.Context(), func(ctx context.Context) (string, error) {
		raise(t, syscall.SIGHUP)
		raise(t, syscall.SIGTERM) // the one that is taken, so that nothing has to be waited for
		ends(t, ctx)
		return "", ctx.Err()
	})
	var stopped *ExitStatus
	if !errors.As(err, &stopped) || stopped.Code != 143 || !signal.Ignored(syscall.SIGHUP) {
		t.Errorf("stopped by %v", err)
	}
}

func TestWorkThatNothingStopsGivesWhatItMade(t *testing.T) {
	trouble := errors.New("no")
	for _, want := range []error{nil, trouble} {
		if made, err := clearingUp(t.Context(), func(context.Context) (string, error) { return "made", want }); made != "made" || err != want {
			t.Errorf("%q %v", made, err)
		}
	}
	// Ctrl-C ends the context that it is given, and is told apart from a signal to stop.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := clearingUp(ctx, func(ctx context.Context) (string, error) { return "", ctx.Err() }); err != context.Canceled {
		t.Error(err)
	}
}
