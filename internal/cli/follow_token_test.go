package cli

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/x-mesh/gk/internal/testutil"
)

// Only a watch of GitHub events asks gh for the token.
func TestFollowAsksForTokenOnlyForEvents(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{"ref", []string{"--engine", "ref"}, false},
		{"auto", nil, false},
		{"auto with --on", []string{"--on", "pr:merged"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin := testutil.NewRepo(t)
			r := testutil.NewRepo(t)
			r.AddRemote("origin", origin.Dir)
			bin, gh, asked := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "asked")
			if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n: > '"+asked+"'\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gh, "hosts.yml"), []byte("github.com:\n    user: me\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("GH_CONFIG_DIR", gh)
			t.Setenv("GH_TOKEN", "")
			t.Setenv("GITHUB_TOKEN", "")
			restoreGlobalFlags(t)
			flagRepo = r.Dir
			cmd := newFollowCmd()
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmd.SetArgs(append([]string{"main", "--once"}, tc.args...))
			if err := cmd.ExecuteContext(t.Context()); err != nil {
				t.Fatalf("gk follow: %v", err)
			}
			if _, err := os.Stat(asked); (err == nil) != tc.want {
				t.Errorf("asked gh = %v, want %v", err == nil, tc.want)
			}
		})
	}
}
