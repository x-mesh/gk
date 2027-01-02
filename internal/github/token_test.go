package github

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestResolveTokenPrefersGHTokenEnv(t *testing.T) {
	t.Setenv("GH_TOKEN", "from-gh-token")
	t.Setenv("GITHUB_TOKEN", "from-github-token")
	if got := ResolveToken(); got != "from-gh-token" {
		t.Errorf("ResolveToken() = %q, want %q", got, "from-gh-token")
	}
}

func TestResolveTokenFallsBackToGitHubTokenEnv(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "from-github-token")
	if got := ResolveToken(); got != "from-github-token" {
		t.Errorf("ResolveToken() = %q, want %q", got, "from-github-token")
	}
}

func TestResolveTokenReadsGHConfigFile(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	dir := t.TempDir()
	hosts := "github.com:\n    oauth_token: from-gh-config\n    user: someone\n"
	if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(hosts), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CONFIG_DIR", dir)

	if got := ResolveToken(); got != "from-gh-config" {
		t.Errorf("ResolveToken() = %q, want %q", got, "from-gh-config")
	}
}

func TestResolveTokenEmptyWhenNothingConfigured(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())

	if got := ResolveToken(); got != "" {
		t.Errorf("ResolveToken() = %q, want empty", got)
	}
}

// gh runs only for a github.com login without a token in its file, and a gh
// that fails or is missing gives no token.
func TestResolveTokenAsksGH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	login := "github.com:\n    user: me\n"
	for name, tc := range map[string]struct{ hosts, gh, want string }{
		"credential store": {login, "echo from-store", "from-store"},
		"gh fails":         {login, "echo no token; exit 1", ""},
		"no gh":            {login, "", ""},
		"other host only":  {"ghe.example.com:\n    user: me\n", "echo from-store", ""},
		"token in file":    {"github.com:\n    oauth_token: from-file\n", "echo from-store", "from-file"},
	} {
		t.Run(name, func(t *testing.T) {
			bin, dir := t.TempDir(), t.TempDir()
			if tc.gh != "" {
				if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"+tc.gh+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(tc.hosts), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			t.Setenv("GH_CONFIG_DIR", dir)
			t.Setenv("GH_TOKEN", "")
			t.Setenv("GITHUB_TOKEN", "")
			if got := ResolveToken(); got != tc.want {
				t.Errorf("ResolveToken() = %q, want %q", got, tc.want)
			}
		})
	}
}
