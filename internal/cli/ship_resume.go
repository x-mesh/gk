package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fatih/color"

	"github.com/x-mesh/gk/internal/git"
)

// shipResumeFile is in the git dir. ship writes it once the release commit is
// there and removes it when the tag is on the remote, so its presence means a
// release that was prepared and not published.
const shipResumeFile = "gk-ship-resume.json"

const shipResumeSchema = 1

// shipResume is a prepared release. It is good only for the exact commit in
// Head: any other commit was not checked by the preflight it records.
type shipResume struct {
	Schema      int    `json:"schema"`
	Tag         string `json:"tag"`
	Head        string `json:"head"`
	Branch      string `json:"branch"`
	LatestTag   string `json:"latest_tag"`
	Bump        string `json:"bump"`
	CommitCount int    `json:"commit_count"`
	// Prepared has the tag of each release commit since the last published
	// release: every failed run can add one with another version.
	Prepared  []string  `json:"prepared"`
	Preflight bool      `json:"preflight"` // false when the run skipped it
	SavedAt   time.Time `json:"saved_at"`
}

// shipResumePath returns "" when git cannot name the path.
func shipResumePath(ctx context.Context, r git.Runner) string {
	out, _, err := r.Run(ctx, "rev-parse", "--path-format=absolute", "--git-path", shipResumeFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func shipHead(ctx context.Context, r git.Runner) (string, error) {
	out, _, err := r.Run(ctx, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("ship: read HEAD: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// readShipResume returns the recorded release, or nil. An unreadable file is nil
// too: the full release is always a correct answer.
func readShipResume(ctx context.Context, r git.Runner) *shipResume {
	path := shipResumePath(ctx, r)
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var rec shipResume
	if json.Unmarshal(raw, &rec) != nil || rec.Schema != shipResumeSchema || rec.Tag == "" {
		return nil
	}
	return &rec
}

// loadShipResume returns the prepared release at HEAD, or nil.
func loadShipResume(ctx context.Context, r git.Runner) *shipResume {
	rec := readShipResume(ctx, r)
	if rec == nil {
		return nil
	}
	if head, err := shipHead(ctx, r); err != nil || head != rec.Head {
		return nil
	}
	return rec
}

// unpublishedShipTag returns the local tag that a failed run on branch left, or
// "". HEAD can be past that release or a rewrite of it. The fetch in planning
// prunes the tag only with fetch.prune set, so ship must not depend on that. A
// remote that cannot be read gives "": the tag can be public then.
func unpublishedShipTag(ctx context.Context, r git.Runner, remote, branch string) string {
	rec := readShipResume(ctx, r)
	if rec == nil || rec.Branch != branch {
		return ""
	}
	at, _, err := r.Run(ctx, "rev-parse", "--verify", "--quiet", "refs/tags/"+rec.Tag+"^{commit}")
	if err != nil || strings.TrimSpace(string(at)) != rec.Head {
		return ""
	}
	out, _, err := r.Run(ctx, "ls-remote", "--tags", remote, "refs/tags/"+rec.Tag)
	if err != nil || strings.TrimSpace(string(out)) != "" {
		return ""
	}
	return rec.Tag
}

// saveShipResume records the release that plan prepared at HEAD.
func saveShipResume(ctx context.Context, r git.Runner, plan shipPlan, flags shipFlags) error {
	path := shipResumePath(ctx, r)
	if path == "" {
		return nil
	}
	head, err := shipHead(ctx, r)
	if err != nil {
		return err
	}
	prepared := []string{plan.NextTag}
	if prev := readShipResume(ctx, r); prev != nil {
		prepared = append(prepared, prev.Prepared...)
	}
	raw, err := json.Marshal(shipResume{
		Schema: shipResumeSchema, Tag: plan.NextTag, Head: head, Branch: plan.Branch,
		LatestTag: plan.LatestTag, Bump: plan.Bump, CommitCount: plan.CommitCount,
		Prepared:  prepared,
		Preflight: !flags.skipPreflight, SavedAt: time.Now(),
	})
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Clean(path))
}

func clearShipResume(ctx context.Context, r git.Runner) {
	if path := shipResumePath(ctx, r); path != "" {
		_ = os.Remove(path)
	}
}

// wrote reports whether message is a release commit of ship. It compares the
// version and not the commit ID, because `gk sync` rewrites the commit.
func (rec *shipResume) wrote(message string) bool {
	if rec == nil {
		return false
	}
	tag, ok := strings.CutPrefix(strings.TrimSpace(message), "release: ")
	return ok && slices.Contains(rec.Prepared, tag)
}

// check refuses a run that asks for something other than the prepared release.
// To start another release on top of it would leave two versions in the
// changelog and only one tag.
func (rec *shipResume) check(branch string, flags shipFlags) error {
	what := ""
	switch {
	case branch != rec.Branch:
		what = fmt.Sprintf("it is on branch %s, and the current branch is %s", rec.Branch, branch)
	case flags.version != "" && normalizeShipVersion(flags.version) != rec.Tag:
		what = "not " + normalizeShipVersion(flags.version)
	case flags.bump != "" && flags.bump != rec.Bump:
		what = fmt.Sprintf("a %s release, not %s", rec.Bump, flags.bump)
	default:
		return nil
	}
	return WithBlocked(
		fmt.Errorf("ship: %s is prepared at %s but not published: %s", rec.Tag, shortSHA(rec.Head), what),
		"ship-release-pending",
		fmt.Sprintf("run `%s` on %s without a version or a bump to publish %s", selfCmd("ship"), rec.Branch, rec.Tag),
		errRemedy{Command: selfCmd("ship --dry-run"), Safety: "safe"},
	)
}

// describe is the plan's line about the first run.
func (rec *shipResume) describe() string {
	check := "preflight passed in the first run"
	if !rec.Preflight {
		check = "preflight was skipped in the first run"
	}
	return fmt.Sprintf("release prepared at %s on %s; %s", shortSHA(rec.Head), rec.SavedAt.Local().Format("Jan 2 15:04"), check)
}

// tagShipRelease creates the release tag at HEAD. A resumed run keeps the tag
// that is there. It can be gone: with fetch.prune set, planning prunes the tags
// the remote lacks. A full run moves the tag that a failed run left.
func tagShipRelease(ctx context.Context, r git.Runner, out io.Writer, plan shipPlan) error {
	ok := color.New(color.FgGreen, color.Bold).SprintFunc()
	tag := color.New(color.FgMagenta, color.Bold).SprintFunc()
	if plan.Resume != nil {
		at, _, err := r.Run(ctx, "rev-parse", "--verify", "--quiet", "refs/tags/"+plan.NextTag+"^{commit}")
		if err == nil {
			if got := strings.TrimSpace(string(at)); got != plan.Resume.Head {
				return fmt.Errorf("ship: tag %s is at %s, not at the prepared release %s", plan.NextTag, shortSHA(got), shortSHA(plan.Resume.Head))
			}
			fmt.Fprintf(out, "%s kept tag %s\n", ok("✓"), tag(plan.NextTag))
			return nil
		}
	}
	args := []string{"tag", "-a", plan.NextTag, "-m", "Release " + plan.NextTag}
	if plan.ReplaceTag {
		args = append(args, "--force")
	}
	if _, stderr, err := r.Run(ctx, args...); err != nil {
		return fmt.Errorf("ship: create tag: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	fmt.Fprintf(out, "%s tagged %s\n", ok("✓"), tag(plan.NextTag))
	return nil
}

// shipPushErr says how to go on after a failed push. A remote that moved needs
// its commits first; anything else needs only another run.
func shipPushErr(what string, stderr []byte, err error) error {
	hint := fmt.Sprintf("run `%s` again to continue: the release commit is kept, and preflight does not run again", selfCmd("ship"))
	if s := string(stderr); strings.Contains(s, "non-fast-forward") || strings.Contains(s, "fetch first") {
		hint = fmt.Sprintf("the remote has commits that you do not have: integrate them (`%s`), then run `%s` again (gk does not force-push)", selfCmd("sync"), selfCmd("ship"))
	}
	return WithHint(fmt.Errorf("ship: push %s: %w", what, err), hint)
}
