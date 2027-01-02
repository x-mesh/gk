package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"
)

// sshConfigTimeout bounds ssh -G, which runs the "Match exec" commands of the
// user's SSH config.
const sshConfigTimeout = 5 * time.Second

// checkGitHubRemote returns nil when the remote URL with this host is on
// GitHub, and else an error that says what the host is. The host of an SSH URL
// can be an alias of the SSH config, as in git@work:o/r.git, so a name without
// "github" is looked up there.
func checkGitHubRemote(ctx context.Context, url, host string) error {
	if isGitHubHost(host) {
		return nil
	}
	if !isSSHURL(url) {
		return fmt.Errorf("host %q is not github.com", host)
	}
	name, err := sshHostName(ctx, host)
	switch {
	case err != nil:
		return fmt.Errorf("host %q is not github.com, and the SSH config could not be read for it: %w", host, err)
	case isGitHubHost(name):
		return nil
	case strings.EqualFold(name, host):
		return fmt.Errorf("host %q is not github.com", host)
	}
	return fmt.Errorf("host %q is %s in the SSH config, not github.com", host, name)
}

func isSSHURL(url string) bool {
	scheme, _, ok := strings.Cut(url, "://")
	return !ok || scheme == "ssh" || scheme == "git+ssh" || scheme == "ssh+git"
}

// sshHostName returns the HostName that the SSH config gives host, which is
// host itself without an entry. It opens no connection.
func sshHostName(ctx context.Context, host string) (string, error) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ctx, cancel := context.WithTimeout(ctx, sshConfigTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-G", "--", host)
	// A child of ssh that keeps the pipes open must not hold the command.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if msg := strings.TrimSpace(stripControlChars(string(exit.Stderr))); msg != "" {
				return "", fmt.Errorf("ssh -G: %s", msg)
			}
		}
		return "", fmt.Errorf("ssh -G: %w", err)
	}
	for sc := bufio.NewScanner(bytes.NewReader(out)); sc.Scan(); {
		if name, ok := strings.CutPrefix(sc.Text(), "hostname "); ok {
			return strings.TrimSpace(name), nil
		}
	}
	return "", errors.New("ssh -G: no hostname in the output")
}
