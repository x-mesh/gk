//go:build unix

package cli

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// processGroupOutput returns the output of cmd, which has a context that cancel
// ends. When the context ends, it kills the children of cmd too: they are in a
// process group of their own. That group gets no Ctrl-C from the terminal, so
// a signal that stops gk ends the context first.
func processGroupOutput(cmd *exec.Cmd, cancel context.CancelFunc) ([]byte, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }

	signals := make(chan os.Signal, 1)
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(sig) {
			signal.Notify(signals, sig)
		}
	}
	var got os.Signal
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case got = <-signals:
			cancel()
		case <-done:
		}
	}()
	out, err := cmd.Output()
	signal.Stop(signals)
	close(done)
	<-stopped
	if got == nil {
		// One can come just as the command ends.
		select {
		case got = <-signals:
		default:
		}
	}
	if sig, ok := got.(syscall.Signal); ok {
		// Now it does to gk what it does without this function.
		_ = syscall.Kill(os.Getpid(), sig)
	}
	return out, err
}
