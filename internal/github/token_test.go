package github

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestResolveTokenPrefersGHTokenEnv(t *testing.T) {
	t.Setenv("GH_TOKEN", "from-gh-token")
	t.Setenv("GITHUB_TOKEN", "from-github-token")
	if got, _ := ResolveToken(context.Background()); got != "from-gh-token" {
		t.Errorf("ResolveToken() = %q, want %q", got, "from-gh-token")
	}
}

func TestResolveTokenFallsBackToGitHubTokenEnv(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "from-github-token")
	if got, _ := ResolveToken(context.Background()); got != "from-github-token" {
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

	if got, _ := ResolveToken(context.Background()); got != "from-gh-config" {
		t.Errorf("ResolveToken() = %q, want %q", got, "from-gh-config")
	}
}

func TestResolveTokenEmptyWhenNothingConfigured(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())

	if got, _ := ResolveToken(context.Background()); got != "" {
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
	for name, tc := range map[string]struct{ hosts, gh, want, fail string }{
		"credential store": {login, "echo from-store", "from-store", ""},
		"gh fails":         {login, "echo out; echo no oauth token >&2; exit 1", "", "no oauth token"},
		"no gh":            {login, "", "", "executable file not found"},
		"other host only":  {"ghe.example.com:\n    user: me\n", "echo from-store", "", ""},
		"token in file":    {"github.com:\n    oauth_token: from-file\n", "echo from-store", "from-file", ""},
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
			got, err := ResolveToken(context.Background())
			if got != tc.want {
				t.Errorf("ResolveToken() = %q, want %q", got, tc.want)
			}
			if tc.fail == "" && err != nil || tc.fail != "" && (err == nil || !strings.Contains(err.Error(), tc.fail)) {
				t.Errorf("err = %v, want %q", err, tc.fail)
			}
		})
	}
}

// A locked credential store that nobody unlocks is a failure with its reason.
func TestResolveTokenReportsLockedStore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	prev := ghTokenTimeout
	ghTokenTimeout = 200 * time.Millisecond
	t.Cleanup(func() { ghTokenTimeout = prev })
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexec sleep 20\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte("github.com:\n    user: me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_CONFIG_DIR", dir)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	if got, err := ResolveToken(context.Background()); got != "" || err == nil || !strings.Contains(err.Error(), "locked") {
		t.Errorf("ResolveToken() = %q, %v, want the locked store as the reason", got, err)
	}
}

func TestResolveTokenConfigDirOrder(t *testing.T) {
	gh, xdg, home := t.TempDir(), t.TempDir(), t.TempDir()
	for dir, token := range map[string]string{gh: "gh-dir", filepath.Join(xdg, "gh"): "xdg", filepath.Join(home, ".config", "gh"): "home"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte("github.com:\n    oauth_token: "+token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, tc := range []struct{ gh, xdg, want string }{{gh, xdg, "gh-dir"}, {"", xdg, "xdg"}, {"", "", "home"}} {
		t.Setenv("GH_CONFIG_DIR", tc.gh)
		t.Setenv("XDG_CONFIG_HOME", tc.xdg)
		if got, err := ResolveToken(context.Background()); got != tc.want || err != nil {
			t.Errorf("GH_CONFIG_DIR=%q XDG_CONFIG_HOME=%q: %q, %v, want %q", tc.gh, tc.xdg, got, err, tc.want)
		}
	}
}
