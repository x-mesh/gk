package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// dashCacheMaxAge is the oldest saved snapshot the screen opens with.
const dashCacheMaxAge = 24 * time.Hour

// dashCacheSchema changes when an older saved snapshot would render wrong.
const dashCacheSchema = 1

// dashCache is the saved snapshot of one scope, in the git dir. The screen opens
// with it, marked as saved, while GitHub answers. --json never reads it.
type dashCache struct{ path string }

type dashCacheFile struct {
	Schema   int          `json:"schema"`
	Snapshot dashSnapshot `json:"snapshot"`
}

// openDashCache returns nil outside a repository, where there is no git dir to
// keep the file in.
func openDashCache(ctx context.Context, env dashEnv) *dashCache {
	path, ok := githubCacheFile(ctx, env.runner, "dash:"+env.prefix+"\x00"+env.reviewContext)
	if !ok {
		return nil
	}
	return &dashCache{path: path}
}

func (c *dashCache) load(scope string, now time.Time) (*dashSnapshot, bool) {
	if c == nil {
		return nil, false
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		return nil, false
	}
	var f dashCacheFile
	if json.Unmarshal(raw, &f) != nil || f.Schema != dashCacheSchema || f.Snapshot.Scope != scope {
		return nil, false
	}
	if age := now.Sub(f.Snapshot.FetchedAt); age < 0 || age > dashCacheMaxAge {
		return nil, false
	}
	return &f.Snapshot, true
}

// encode returns the file content for snap, or nil when a section failed: the
// last whole snapshot is the better one to open with.
func (c *dashCache) encode(snap dashSnapshot) []byte {
	if c == nil || snap.PRs.Error != "" || snap.Issues.Error != "" {
		return nil
	}
	raw, err := json.Marshal(dashCacheFile{Schema: dashCacheSchema, Snapshot: snap})
	if err != nil {
		return nil
	}
	return raw
}

// store writes the file for its owner only: it holds titles of pull requests
// and issues of private repositories. A failure costs the fast start, nothing
// else, so it is not reported.
func (c *dashCache) store(raw []byte) {
	if c == nil || raw == nil {
		return
	}
	dir := filepath.Dir(c.path)
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "dash-*.tmp") // mode 0600
	if err != nil {
		return
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), c.path) != nil {
		_ = os.Remove(tmp.Name())
	}
}
