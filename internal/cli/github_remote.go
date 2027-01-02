package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/x-mesh/gk/internal/git"
)

// sshConfigTimeout bounds ssh -G, which runs the "Match exec" commands of the
// user's SSH config.
const sshConfigTimeout = 5 * time.Second

// checkGitHubRemote returns nil when the remote URL with this host is on
// GitHub, and else an error that says what the host is. The host of an SSH URL
// can be an alias of the SSH config with any name, as in git@work:o/r.git, so
// ssh says which host it is.
func checkGitHubRemote(ctx context.Context, runner git.Runner, url, host string) error {
	notGitHub := fmt.Errorf("host %q is not github.com", host)
	if !isSSHURL(url) {
		if isGitHubHost(host) {
			return nil
		}
		return notGitHub
	}
	dest := sshDestinationOf(url)
	if h := strings.ToLower(dest.host); h == "github.com" || h == "ssh.github.com" {
		return nil
	}
	var name string
	options, err := gitSSHOptions(ctx, runner)
	if err == nil {
		name, err = sshHostName(ctx, options, dest)
	}
	// Without an entry in the SSH config, or without an answer, the name in
	// the URL is all there is to go by.
	if (err != nil || strings.EqualFold(name, dest.host)) && isGitHubHost(dest.host) {
		return nil
	}
	switch {
	case err != nil:
		return fmt.Errorf("%w, and the SSH config could not be read for it: %w", notGitHub, err)
	case strings.EqualFold(name, dest.host):
		return notGitHub
	case isGitHubServer(name):
		return nil
	}
	return fmt.Errorf("host %q is %s in the SSH config, not github.com", dest.host, name)
}

// isGitHubServer reports whether the real name of a host is github.com, one of
// its subdomains, or a GitHub Enterprise name such as github.example.com. It
// is stricter than isGitHubHost, which also takes an alias such as
// github.com-work: that is no server name, because a top-level domain has no
// hyphen.
func isGitHubServer(name string) bool {
	labels := strings.Split(strings.ToLower(name), ".")
	return slices.Contains(labels, "github") && !strings.Contains(labels[len(labels)-1], "-")
}

// sshDestination is what git passes to ssh for a URL.
type sshDestination struct{ user, host, port string }

func sshDestinationOf(url string) (d sshDestination) {
	if _, rest, ok := strings.Cut(url, "://"); ok {
		d.host, _, _ = strings.Cut(rest, "/")
	} else {
		d.host, _, _ = strings.Cut(url, ":")
	}
	if at := strings.LastIndex(d.host, "@"); at >= 0 {
		d.user, _, _ = strings.Cut(d.host[:at], ":") // without a password
		d.host = d.host[at+1:]
	}
	if h, p, err := net.SplitHostPort(d.host); err == nil {
		d.host, d.port = h, p
	}
	return d
}

func isSSHURL(url string) bool {
	scheme, _, ok := strings.Cut(url, "://")
	return !ok || scheme == "ssh" || scheme == "git+ssh" || scheme == "ssh+git"
}

// sshHostName returns the HostName that the SSH config gives dest, which is
// its host without an entry. An entry can depend on the user and the port.
// options come before the ones for dest, as git passes them. It opens no
// connection.
func sshHostName(ctx context.Context, options []string, dest sshDestination) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, sshConfigTimeout)
	defer cancel()
	args := slices.Clone(options)
	if dest.port != "" {
		args = append(args, "-p", dest.port)
	}
	target := dest.host
	if dest.user != "" {
		target = dest.user + "@" + target
	}
	args = append(args, "-G", "--", target)
	cmd := exec.CommandContext(ctx, "ssh", args...)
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

// gitSSHOptions returns the options in the SSH command of git that can change
// the host that ssh connects to, such as -F and -o HostName. GIT_SSH_COMMAND
// comes before core.sshCommand, as for git. gk takes only these options and
// does not run the command.
func gitSSHOptions(ctx context.Context, runner git.Runner) ([]string, error) {
	source := "GIT_SSH_COMMAND"
	command, ok := os.LookupEnv(source)
	if !ok {
		source = "core.sshCommand"
		out, _, err := runner.Run(ctx, "config", "--get", source)
		if err != nil {
			return nil, nil // not set
		}
		command = strings.TrimSpace(string(out))
	}
	words, ok := splitShellWords(command)
	if !ok {
		if sshHostOptionInText.MatchString(command) {
			return nil, fmt.Errorf("%s is not a plain command, so gk cannot read its -F or HostName option", source)
		}
		return nil, nil
	}
	options := sshHostOptions(words)
	for i := 0; i < len(options); i += 2 {
		file := options[i+1]
		if options[i] != "-F" || file == "none" || filepath.IsAbs(file) {
			continue
		}
		// git runs ssh in the top directory of the worktree.
		top, _, err := runner.Run(ctx, "rev-parse", "--show-toplevel")
		if err != nil {
			return nil, fmt.Errorf("%s has the relative file %q, and there is no worktree to read it from", source, file)
		}
		options[i+1] = filepath.Join(strings.TrimRight(string(top), "\r\n"), file)
	}
	return options, nil
}

var sshHostOptionInText = regexp.MustCompile(`-F|(?i:hostname[ =])`)

const (
	// sshArgOptions are the options of ssh that take an argument.
	sshArgOptions = "BbcDEeFIiJLlmOoPpQRSWw"
	// sshHostArgOptions are those that can change the host name: the config
	// file, a config option, and the user, port and tag that a Match block of
	// the config can ask for.
	sshHostArgOptions = "FolpP"
)

// sshHostOptions returns the options of an ssh command that can change the
// host name, each as two words: the option and its argument.
func sshHostOptions(words []string) (options []string) {
	// Variables can be set before the program.
	for len(words) > 0 && strings.Contains(words[0], "=") {
		words = words[1:]
	}
	for i := 1; i < len(words); i++ {
		w := words[i]
		if len(w) < 2 || w[0] != '-' || w == "--" {
			break
		}
		for j := 1; j < len(w); j++ {
			if !strings.ContainsRune(sshArgOptions, rune(w[j])) {
				continue
			}
			arg := w[j+1:]
			if arg == "" && i+1 < len(words) {
				i++
				arg = words[i]
			}
			if arg != "" && strings.ContainsRune(sshHostArgOptions, rune(w[j])) {
				options = append(options, "-"+w[j:j+1], arg)
			}
			break
		}
	}
	return options
}

// splitShellWords splits a plain shell command into its words, with quotes,
// backslashes, a leading ~/ and $NAME handled as the shell does. ok is false
// for a command that needs a shell, such as one with a pipe or $(...).
func splitShellWords(s string) (words []string, ok bool) {
	var b strings.Builder
	var quote byte // the open quote, or 0
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '\'':
			if c == quote {
				quote = 0
			} else {
				b.WriteByte(c)
			}
		case c == '\\':
			if i++; i == len(s) {
				return nil, false
			}
			// In double quotes, a backslash only escapes these.
			if quote == '"' && !strings.ContainsRune("\"\\$`", rune(s[i])) {
				b.WriteByte(c)
			}
			b.WriteByte(s[i])
			inWord = true
		case c == '`':
			return nil, false
		case c == '$':
			m := shellVariable.FindStringSubmatch(s[i:])
			if m == nil {
				return nil, false
			}
			b.WriteString(os.Getenv(m[1] + m[2]))
			i += len(m[0]) - 1
			inWord = true
		case quote == '"':
			if c == quote {
				quote = 0
			} else {
				b.WriteByte(c)
			}
		case c == '"' || c == '\'':
			quote, inWord = c, true
		case c == ' ' || c == '\t' || c == '\n':
			if inWord {
				words = append(words, b.String())
				b.Reset()
				inWord = false
			}
		case strings.ContainsRune(";|&<>()*?[#", rune(c)):
			return nil, false
		case c == '~' && !inWord && strings.HasPrefix(s[i:], "~/"):
			b.WriteString(strings.TrimSuffix(expandHome("~/"), "/"))
			inWord = true
		default:
			b.WriteByte(c)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if inWord {
		words = append(words, b.String())
	}
	return words, true
}

var shellVariable = regexp.MustCompile(`^\$(?:([A-Za-z_][A-Za-z0-9_]*)|\{([A-Za-z_][A-Za-z0-9_]*)\})`)
