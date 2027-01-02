package cli

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// fakeSSH puts an ssh in the PATH that answers -G as an SSH config with the
// hosts work, work443 and lab would. It returns a count of its runs.
func fakeSSH(t *testing.T) (runs func() int) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	script := `#!/bin/sh
echo run >> '` + log + `'
port=22
[ "$1" = -p ] && { port=$2; shift 2; }
[ "$1 $2" = "-G --" ] || exit 9
host=${3#*@}
case "$host" in
work) name=github.com ;;
work443) name=ssh.github.com ;;
lab | github-lab) name=gitlab.com ;;
mirror) name=github.com-work ;;
ghe) name=github.example.com ;;
broken) echo "bad configuration option" >&2; exit 255 ;;
*) name=$host ;;
esac
printf 'host %s\nuser git\nhostname %s\nport %s\n' "$host" "$name" "$port"
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() int {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "run")
	}
}

func TestCurrentRepoSlugReadsTheSSHAlias(t *testing.T) {
	r := testutil.NewRepo(t)
	runner := &git.ExecRunner{Dir: r.Dir}
	r.RunGit("remote", "add", "origin", "x")
	for _, tc := range []struct {
		url, wantErr string
		ssh          int // runs of ssh
	}{
		{"git@work:o/r.git", "", 1},
		{"work:o/r.git", "", 1},
		{"work:o/r", "", 1},
		{"ssh://git@work/o/r.git", "", 1},
		{"ssh://git@work:2222/o/r.git", "", 1},
		{"git@work443:o/r.git", "", 1},
		{"git@github.com:o/r.git", "", 0},
		{"github.com:o/r.git", "", 0},
		{"ssh://git@ssh.github.com:443/o/r.git", "", 0},
		{"git@github.com-work:o/r.git", "", 1},
		{"git@github.example.com:o/r.git", "", 1},
		{"git@ghe:o/r.git", "", 1},
		{"git@github-lab:o/r.git", `"github-lab" is gitlab.com in the SSH config`, 1},
		{"github-lab:o/r.git", `"github-lab" is gitlab.com in the SSH config`, 1},
		{"git@mirror:o/r.git", `"mirror" is github.com-work in the SSH config`, 1},
		{"https://github.com/o/r.git", "", 0},
		{"git@lab:o/r.git", `"lab" is gitlab.com in the SSH config`, 1},
		{"git@gitlab.com:o/r.git", `"gitlab.com" is not github.com`, 1},
		{"git@broken:o/r.git", "bad configuration option", 1},
		{"https://work/o/r.git", `"work" is not github.com`, 0},
		{"/srv/o:x/r.git", "could not parse", 0},
		{"./work:o/r.git", "could not parse", 0},
	} {
		t.Run(tc.url, func(t *testing.T) {
			runs := fakeSSH(t)
			r.RunGit("remote", "set-url", "origin", tc.url)
			owner, repo, err := currentRepoSlug(context.Background(), config.Config{}, runner)
			if got := runs(); got != tc.ssh {
				t.Errorf("ssh ran %d times, want %d", got, tc.ssh)
			}
			wantOwner, wantSlug := "o", "o/r"
			if tc.wantErr != "" {
				wantOwner, wantSlug = "", ""
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("err = %v, want %q", err, tc.wantErr)
				}
			} else if err != nil || owner != "o" || repo != "r" {
				t.Errorf("slug = %s/%s, %v", owner, repo, err)
			}
			if got := originOwner(context.Background(), config.Config{}, runner); got != wantOwner {
				t.Errorf("originOwner = %q, want %q", got, wantOwner)
			}
			if got := githubSlugForRemote(context.Background(), r.Dir, "origin"); got != wantSlug {
				t.Errorf("githubSlugForRemote = %q, want %q", got, wantSlug)
			}
		})
	}
}

func TestCurrentRepoSlugWithoutSSH(t *testing.T) {
	r := testutil.NewRepo(t)
	r.RunGit("remote", "add", "origin", "git@work:o/r.git")
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(gitPath, filepath.Join(dir, "git")); err != nil {
		t.Skip(err)
	}
	t.Setenv("PATH", dir)
	_, _, err = currentRepoSlug(context.Background(), config.Config{}, &git.ExecRunner{Dir: r.Dir})
	if err == nil || !strings.Contains(err.Error(), "SSH config could not be read") {
		t.Errorf("err = %v", err)
	}
}

func TestDashCmdWithAnSSHAlias(t *testing.T) {
	withAgentMode(t, false)
	fakeSSH(t)
	r, oid := dashCmdRepo(t)
	r.RunGit("remote", "set-url", "origin", "git@work:o/r.git")
	out, err := runDashCmd(t, r.Dir, (&dashFake{}).server(t, oid), "tok")
	if err != nil || !strings.Contains(out, "feat: a dashboard") {
		t.Errorf("gk dash: %v\n%s", err, out)
	}
}

func TestRewriteRemoteRepoWithoutUser(t *testing.T) {
	got, err := rewriteRemoteRepo("work:a/b.git", "o", "r")
	if err != nil || got != "work:o/r.git" {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := rewriteRemoteRepo("./work:a/b.git", "o", "r"); err == nil {
		t.Errorf("a local path became %q", got)
	}
}

func TestPushCreateRemoteThroughAnSSHAlias(t *testing.T) {
	withAgentMode(t, true)
	fakeSSH(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for url, want := range map[string]bool{"git@work:o/r.git": true, "git@lab:o/r.git": false} {
		r := testutil.NewRepo(t)
		r.RunGit("remote", "add", "origin", url)
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetErr(io.Discard)
		handled, err := maybeCreateRemoteAndRetry(cmd, &git.ExecRunner{Dir: r.Dir}, "origin", "main", "ERROR: Repository not found.", nil)
		if handled != want || (err != nil) != want {
			t.Errorf("%s: handled = %v, err = %v; want %v", url, handled, err, want)
		}
	}
}
