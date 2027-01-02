package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	ghapi "github.com/x-mesh/gk/internal/github"
)

// dashCacheMaxAge is the oldest saved snapshot the screen opens with.
const dashCacheMaxAge = 24 * time.Hour

// dashCacheSchema changes when an older saved snapshot would render wrong.
const dashCacheSchema = 2

// dashCache is the saved snapshot of one scope, in the git dir. The screen opens
// with it, marked as saved, while GitHub answers. --json never reads it.
type dashCache struct {
	path string

	mu      sync.Mutex
	encoded int // number of the last snapshot encoded
	stored  int // number of the last snapshot written
}

// dashCacheEntry is one encoded snapshot. The screen writes the file apart from
// the event loop, so seq tells an older snapshot from a newer one.
type dashCacheEntry struct {
	seq int
	raw []byte
}

type dashCacheFile struct {
	Schema   int          `json:"schema"`
	Snapshot dashSnapshot `json:"snapshot"`
	// Lists is what GitHub answered for Snapshot. The screen shows these rows
	// for a list that its first read fails to get.
	Lists *ghapi.DashResult `json:"lists,omitempty"`
}

// inputs returns the saved lists as the inputs of a screen, or nil without them.
func (f *dashCacheFile) inputs() *dashInputs {
	if f.Lists == nil {
		return nil
	}
	at := f.Snapshot.FetchedAt
	return &dashInputs{Scope: f.Snapshot.Scope, Now: at, Res: f.Lists, PRsAt: at, IssuesAt: at}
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

func (c *dashCache) load(scope string, now time.Time) (*dashCacheFile, bool) {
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
	return &f, true
}

// encode returns the file content for snap, or nil when a section failed: the
// last whole snapshot is the better one to open with. lists is what GitHub
// answered for snap.
func (c *dashCache) encode(snap dashSnapshot, lists *ghapi.DashResult) *dashCacheEntry {
	if c == nil || snap.PRs.Error != "" || snap.Issues.Error != "" {
		return nil
	}
	raw, err := json.Marshal(dashCacheFile{Schema: dashCacheSchema, Snapshot: snap, Lists: lists})
	if err != nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.encoded++
	return &dashCacheEntry{seq: c.encoded, raw: raw}
}

// store writes the file for its owner only: it holds titles of pull requests
// and issues of private repositories. An entry older than the last one written
// is dropped. A failure costs the fast start, nothing
// else, so it is not reported.
func (c *dashCache) store(entry *dashCacheEntry) {
	if c == nil || entry == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry.seq < c.stored {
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
	_, werr := tmp.Write(entry.raw)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), c.path) != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	c.stored = entry.seq
}
