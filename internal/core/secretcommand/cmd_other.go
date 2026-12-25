//go:build !windows

package secretcommand

import (
	"context"
	"errors"
	"os/exec"
)

// throughCmd is for Windows: nothing else has batch files.
func throughCmd(context.Context, string) (*exec.Cmd, error) {
	return nil, errors.New("only Windows runs a batch file")
}
