package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// clearingUp does work on a context that also ends when the program is told to stop: by
// timeout, by a CI runner, by closing the terminal it runs in, or at a line of its log that
// nothing reads any more, as with 2>&1 | head. So a command removes the copies it works on
// before it ends, as it does after Ctrl-C. The error is then the exit code,
// 128 and the signal's number, which is what a shell calls a program that a signal ended. A
// signal that is ignored, as nohup has it, stays ignored, and each does what it did before
// once the work is over.
func clearingUp[T any](ctx context.Context, work func(ctx context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	told := make(chan os.Signal, 1)
	for _, number := range []os.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE} {
		if !signal.Ignored(number) {
			signal.Notify(told, number)
		}
	}
	defer signal.Stop(told)
	go func() {
		select {
		case <-ctx.Done():
		case got := <-told:
			number, _ := got.(syscall.Signal)
			cancel(&ExitStatus{Code: 128 + int(number)})
		}
	}()
	made, err := work(ctx)
	if stopped := new(ExitStatus); errors.As(context.Cause(ctx), &stopped) {
		return made, stopped
	}
	return made, err
}
