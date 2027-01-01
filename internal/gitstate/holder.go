package gitstate

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// BranchHold is an unfinished operation that will move or check out a branch
// when it ends, although no worktree has the branch checked out now.
type BranchHold struct {
	Op       string // "rebase" or "bisect"
	Worktree string // path of the linked worktree; "" for the main worktree
}

// FindBranchHold reports the rebase or bisect that holds branch in any worktree
// of the repository at commonDir, or nil. `git worktree list` shows such a
// worktree as detached, so a caller that moves a ref has to ask for this too:
// git itself refuses `branch -f` in this state, and a rebase whose branch moved
// cannot finish.
//
// A file that exists and cannot be read is an error, not "no hold".
func FindBranchHold(commonDir, branch string) (*BranchHold, error) {
	op, err := heldBy(commonDir, branch)
	if err != nil {
		return nil, err
	}
	if op != "" {
		return &BranchHold{Op: op}, nil
	}
	admin := filepath.Join(commonDir, "worktrees")
	entries, err := os.ReadDir(admin)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		dir := filepath.Join(admin, e.Name())
		op, err := heldBy(dir, branch)
		if err != nil {
			return nil, err
		}
		if op == "" {
			continue
		}
		path := dir
		if link := readTrimmed(filepath.Join(dir, "gitdir")); link != "" {
			if !filepath.IsAbs(link) {
				link = filepath.Join(dir, link)
			}
			path = filepath.Dir(link)
		}
		return &BranchHold{Op: op, Worktree: path}, nil
	}
	return nil, nil
}

// heldBy reads the files that git's own check reads in one worktree's git dir.
func heldBy(gitDir, branch string) (string, error) {
	ref := "refs/heads/" + branch
	for _, name := range []string{"rebase-merge/head-name", "rebase-apply/head-name"} {
		lines, err := readLines(filepath.Join(gitDir, name))
		if err != nil {
			return "", err
		}
		if lines[0] == ref {
			return "rebase", nil
		}
	}
	// `rebase --update-refs` records each other branch that it will move as
	// three lines: the ref, its old tip, and its new tip.
	lines, err := readLines(filepath.Join(gitDir, "rebase-merge", "update-refs"))
	if err != nil {
		return "", err
	}
	for i := 0; i < len(lines); i += 3 {
		if lines[i] == ref {
			return "rebase", nil
		}
	}
	lines, err = readLines(filepath.Join(gitDir, "BISECT_START"))
	if err != nil {
		return "", err
	}
	if strings.TrimPrefix(lines[0], "refs/heads/") == branch {
		return "bisect", nil
	}
	return "", nil
}

// readLines returns the lines of a file, and one empty line for a missing file.
// Only the last newline goes: a branch name can end in a Unicode space.
func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), nil
}
