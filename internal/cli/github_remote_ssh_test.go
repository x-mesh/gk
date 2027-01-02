package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

func TestSplitShellWords(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	t.Setenv("CFG", "/c d")
	t.Setenv("SPACED", "-F x")
	t.Setenv("GLOB", "*")
	t.Setenv("EMPTY", "")
	for in, want := range map[string][]string{
		`ssh -F /a/b`:              {"ssh", "-F", "/a/b"},
		"  ssh\t-F  x ":            {"ssh", "-F", "x"},
		`ssh -F "/a b/c" -i 'd e'`: {"ssh", "-F", "/a b/c", "-i", "d e"},
		`ssh -F /a\ b`:             {"ssh", "-F", "/a b"},
		`ssh -F "a\"b\c"`:          {"ssh", "-F", `a"b\c`},
		`ssh -F ~/x '~/y' a~/z`:    {"ssh", "-F", "/home/me/x", "~/y", "a~/z"},
		`ssh -F $HOME/x '$HOME'`:   {"ssh", "-F", "/home/me/x", "$HOME"},
		`ssh -F "${CFG}/x" ''`:     {"ssh", "-F", "/c d/x", ""},
		`ssh $EMPTY -F ${EMPTY} x`: {"ssh", "-F", "x"},
		`$EMPTY ssh -F"$EMPTY" x`:  {"ssh", "-F", "x"},
		`ssh "$EMPTY" x$EMPTY`:     {"ssh", "", "x"},
		``:                         nil,
	} {
		if got, ok := splitShellWords(in); !ok || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{`ssh $(x)`, "ssh `x`", `a; ssh`, `a | b`, `ssh "x`, `ssh 'x`, `ssh \`, `ssh ${A:-b}`, `ssh > x`, `a && b`, "a\nb", `ssh -F ~me/x`, `ssh $SPACED`, `ssh $GLOB`} {
		if got, ok := splitShellWords(in); ok {
			t.Errorf("%s: %q, want no words", in, got)
		}
	}
}

func TestSSHHostOptions(t *testing.T) {
	for in, want := range map[string]string{
		"ssh":                         "",
		"ssh -F a":                    "-F a",
		"ssh -Fa":                     "-F a",
		"ssh -vF a":                   "-F a",
		"/usr/bin/ssh -i k -F a -p 1": "-F a -p 1",
		"ssh -F a -F b":               "-F a -F b",
		"ssh -i -F a":                 "", // -F is the key file
		"ssh -o HostName=h -4 -oPort=2 -l me -P tag -J jump": "-o HostName=h -o Port=2 -l me -P tag",
		"ssh host -F a": "",
		"ssh -F":        "",
		"ssh -F none":   "-F none",
	} {
		if got := strings.Join(sshHostOptions(strings.Fields(in)), " "); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// The real ssh reads the file that git would give it.
func TestCurrentRepoSlugReadsTheSSHConfigFileOfGit(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh")
	}
	r := testutil.NewRepo(t)
	r.RunGit("remote", "add", "origin", "git@gk-test-alias:o/r.git")
	dir := filepath.Join(t.TempDir(), "a b")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	hub, lab := filepath.Join(dir, "hub"), filepath.Join(dir, "lab")
	for path, host := range map[string]string{hub: "github.com", lab: "gitlab.com", filepath.Join(r.Dir, "rel"): "github.com"} {
		if err := os.WriteFile(path, []byte("Host gk-test-alias\n  HostName "+host+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// For ssh, a user in an option comes before the one of the URL.
	user := filepath.Join(dir, "user")
	if err := os.WriteFile(user, []byte("Match originalhost gk-test-alias user me\n  HostName github.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// ssh runs the command of a Match block in its own directory, with its own
	// variables.
	top, role := filepath.Join(dir, "top"), filepath.Join(dir, "role")
	for path, command := range map[string]string{top: "test -f rel", role: "test x$GK_TEST_ROLE = xwork"} {
		if err := os.WriteFile(path, []byte("Match originalhost gk-test-alias exec \""+command+"\"\n  HostName github.com\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(r.Dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GK_TEST_SSH_OPTIONS", "-o HostName=github.com")
	const unset = "\x00"
	for _, tc := range []struct{ name, env, conf, wantErr string }{
		{"no command", unset, "", `"gk-test-alias" is not github.com`},
		{"core.sshCommand", unset, "ssh -F '" + hub + "'", ""},
		{"GIT_SSH_COMMAND", "ssh -F '" + hub + "'", "", ""},
		{"the variable wins", "ssh -F '" + lab + "'", "ssh -F '" + hub + "'", "gitlab.com in the SSH config"},
		{"the variable without a file wins", "ssh -v", "ssh -F '" + hub + "'", "is not github.com"},
		{"a file relative to the worktree", unset, "ssh -F rel", ""},
		{"a missing file", unset, "ssh -F /missing/cfg", "/missing/cfg"},
		{"a host name", unset, "ssh -o HostName=github.com", ""},
		{"a host name with a space", "ssh -i k -o 'hostname github.com'", "", ""},
		{"a host name before the file", unset, "ssh -F '" + lab + "' -oHostName=github.com", ""},
		{"another host name", "ssh -o HostName=gitlab.com -F '" + hub + "'", "", "gitlab.com in the SSH config"},
		{"a file for a user", unset, "ssh -F '" + user + "' -o User=me", ""},
		{"a file for another user", unset, "ssh -F '" + user + "'", `"gk-test-alias" is not github.com`},
		{"a file that depends on the directory", unset, "ssh -F '" + top + "'", ""},
		{"a file that depends on a variable", unset, "GK_TEST_ROLE=work ssh -F '" + role + "'", ""},
		{"a file without its variable", unset, "ssh -F '" + role + "'", `"gk-test-alias" is not github.com`},
		{"a variable from another one", "A=work GK_TEST_ROLE=$A ssh -F '" + role + "'", "", ""},
		{"an empty variable before the file", "ssh $GK_TEST_NOT_SET -F '" + hub + "'", "", ""},
		{"a bad option", "ssh -o NoSuchOption=1", "", "nosuchoption"},
		// git gives these to a shell, and so does gk.
		{"two commands", unset, "true; ssh -F '" + hub + "'", ""},
		{"two commands without an option", unset, "true; ssh", `"gk-test-alias" is not github.com`},
		{"a substitution", "ssh -o HostName=$(echo github.com)", "", ""},
		{"a substitution with another host", "ssh -o HostName=$(echo gitlab.com)", "", "gitlab.com in the SSH config"},
		{"a function", unset, "f() { ssh -F '" + hub + "' \"$@\"; }; f", ""},
		{"a pattern relative to the worktree", unset, "ssh -F re?", ""},
		{"a variable with two words", "ssh $GK_TEST_SSH_OPTIONS", "", ""},
		{"a default value", "ssh -F \"${GK_TEST_NOT_SET:-" + hub + "}\"", "", ""},
		{"a shell command that fails", unset, "echo no key >&2; exit 3;", "core.sshCommand: no key"},
		{"a shell command that is no ssh", "true; echo", "", "GIT_SSH_COMMAND: no hostname in the output"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GIT_SSH_COMMAND", strings.Trim(tc.env, unset))
			if tc.env == unset {
				os.Unsetenv("GIT_SSH_COMMAND")
			}
			r.RunGit("config", "core.sshCommand", tc.conf)
			if tc.conf == "" {
				r.RunGit("config", "--unset", "core.sshCommand")
			}
			owner, _, err := currentRepoSlug(context.Background(), config.Config{}, &git.ExecRunner{Dir: sub})
			if tc.wantErr == "" {
				if err != nil || owner != "o" {
					t.Errorf("owner = %q, %v", owner, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// ssh gets the user and the port of the URL, as from git: the config can have
// another host for each.
func TestCurrentRepoSlugReadsTheSSHConfigForTheUserAndThePort(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh")
	}
	r := testutil.NewRepo(t)
	r.RunGit("remote", "add", "origin", "x")
	file := filepath.Join(t.TempDir(), "cfg")
	if err := os.WriteFile(file, []byte(`Match originalhost gk-test-user user gk-git
  HostName github.com
Match originalhost gk-test-port exec "test %p = 443"
  HostName github.com
Host gk-test-user gk-test-port
  HostName gitlab.example
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", "ssh -F '"+file+"'")
	for url, ok := range map[string]bool{
		"gk-git@gk-test-user:o/r.git":          true,
		"ssh://gk-git@gk-test-user/o/r.git":    true,
		"ssh://gk-git:pw@gk-test-user/o/r.git": true,
		"other@gk-test-user:o/r.git":           false,
		"gk-test-user:o/r.git":                 false,
		"ssh://git@gk-test-port:443/o/r.git":   true,
		"ssh://gk-test-port:443/o/r.git":       true,
		"ssh://git@gk-test-port:22/o/r.git":    false,
		"git@gk-test-port:o/r.git":             false,
	} {
		r.RunGit("remote", "set-url", "origin", url)
		_, _, err := currentRepoSlug(context.Background(), config.Config{}, &git.ExecRunner{Dir: r.Dir})
		if (err == nil) != ok || (!ok && !strings.Contains(err.Error(), "is gitlab.example in the SSH config")) {
			t.Errorf("%s: err = %v, want accepted = %v", url, err, ok)
		}
	}
}

// Without an answer from ssh, a name with github in it is good enough.
func TestGitHubNameWithoutAnSSHAnswer(t *testing.T) {
	r := testutil.NewRepo(t)
	t.Setenv("GIT_SSH_COMMAND", "ssh -F /missing/cfg")
	runner := &git.ExecRunner{Dir: r.Dir}
	if err := checkGitHubRemote(context.Background(), runner, "git@github.com-work:o/r.git", "github.com-work"); err != nil {
		t.Error(err)
	}
}

func TestSSHCommandThatHangs(t *testing.T) {
	defer func(d time.Duration) { sshConfigTimeout = d }(sshConfigTimeout)
	sshConfigTimeout = 100 * time.Millisecond
	r := testutil.NewRepo(t)
	t.Setenv("GIT_SSH_COMMAND", "sleep 30; ssh")
	start := time.Now()
	err := checkGitHubRemote(context.Background(), &git.ExecRunner{Dir: r.Dir}, "git@gk-test-alias:o/r.git", "gk-test-alias")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
}

// A command that gk stops does not go on in the background.
func TestSSHCommandThatHangsLeavesNoChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no process groups")
	}
	defer func(d time.Duration) { sshConfigTimeout = d }(sshConfigTimeout)
	sshConfigTimeout = 200 * time.Millisecond
	r := testutil.NewRepo(t)
	dir := t.TempDir()
	started, finished := filepath.Join(dir, "started"), filepath.Join(dir, "finished")
	t.Setenv("GIT_SSH_COMMAND", "(: >'"+started+"'; sleep 1; : >'"+finished+"'); ssh")
	_ = checkGitHubRemote(context.Background(), &git.ExecRunner{Dir: r.Dir}, "git@gk-test-alias:o/r.git", "gk-test-alias")
	if _, err := os.Stat(started); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(finished); err == nil {
		t.Error("the child of the command was still running")
	}
}
