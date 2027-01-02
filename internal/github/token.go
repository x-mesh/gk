// Package github is a minimal, dependency-free client for the slice of the
// GitHub REST API gk needs (currently: listing an owner's repositories for
// `gk clone` with no arguments). It talks to api.github.com directly over
// net/http, so no `gh` binary is required at runtime — only reused, if
// present, as a source of an existing auth token.
package github

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ghTokenTimeout bounds `gh auth token`. A locked credential store asks the
// user to unlock it, so it leaves time to answer. Tests shorten it.
var ghTokenTimeout = time.Minute

// ResolveToken finds a GitHub API token without requiring `gh` to be
// installed. SSH keys authenticate the git wire protocol (clone/push) but not
// this REST API, so they are not a source here — listing repositories needs a
// bearer token.
//
// Resolution order:
//
//  1. GH_TOKEN / GITHUB_TOKEN env vars — the same names `gh`, GitHub
//     Actions, and most other GitHub tooling read.
//  2. gh's own stored auth (hosts.yml in the directory of ghConfigDir) —
//     read as a plain file, not invoked as a binary, so a prior
//     `gh auth login` is reused even where the CLI itself isn't on PATH.
//  3. `gh auth token`, only when that file has a github.com login without a
//     token: gh keeps the token in the system credential store by default.
//
// Returns "" when none of the above yield a token; callers fall back to
// an unauthenticated request (public repos only, lower rate limit). The error
// is set only when gh has a login and its token could not be read, so a caller
// does not tell a user who is logged in to log in.
func ResolveToken(ctx context.Context) (string, error) {
	if t := os.Getenv("GH_TOKEN"); t != "" {
		return t, nil
	}
	if t := os.Getenv("GITHUB_TOKEN"); t != "" {
		return t, nil
	}
	return tokenFromGHConfig(ctx)
}

// ghHostEntry mirrors the one field of gh's hosts.yml we need. The real
// file carries more (user, git_protocol, users…); yaml.Unmarshal ignores
// keys we don't declare.
type ghHostEntry struct {
	OauthToken string `yaml:"oauth_token"`
}

// ghConfigDir is where gh keeps its config, in the order of gh itself.
func ghConfigDir() string {
	if dir := os.Getenv("GH_CONFIG_DIR"); dir != "" {
		return dir
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "gh")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "gh")
}

func tokenFromGHConfig(ctx context.Context) (string, error) {
	dir := ghConfigDir()
	if dir == "" {
		return "", nil
	}
	data, err := os.ReadFile(filepath.Join(dir, "hosts.yml"))
	if err != nil {
		return "", nil
	}
	var hosts map[string]ghHostEntry
	if err := yaml.Unmarshal(data, &hosts); err != nil {
		return "", nil
	}
	for host, entry := range hosts {
		if !strings.EqualFold(host, "github.com") {
			continue
		}
		if entry.OauthToken != "" {
			return entry.OauthToken, nil
		}
		return tokenFromGHCommand(ctx)
	}
	return "", nil
}

func tokenFromGHCommand(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ghTokenTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com")
	cmd.WaitDelay = time.Second // a child of gh can keep the pipe open
	out, err := cmd.Output()
	token := strings.TrimSpace(string(out))
	if err == nil && token != "" {
		return token, nil
	}
	reason := "it printed no token"
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		reason = "it did not answer in time; the credential store may be locked"
	case errors.As(err, &exit) && len(strings.TrimSpace(string(exit.Stderr))) > 0:
		reason, _, _ = strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
	case err != nil:
		reason = err.Error()
	}
	return "", fmt.Errorf("gh is logged in to github.com, but `gh auth token` failed: %s — unlock the credential store, or set GH_TOKEN", reason)
}
