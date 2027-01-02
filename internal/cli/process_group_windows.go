//go:build windows

package cli

import (
	"context"
	"os/exec"
)

// processGroupOutput returns the output of cmd. Windows has no process groups
// like the ones of Unix, so the children of cmd are not killed with it.
func processGroupOutput(cmd *exec.Cmd, _ context.CancelFunc) ([]byte, error) {
	return cmd.Output()
}
