// Package rules holds the built-in gk guard policy rule implementations.
package rules

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/policy"
	"github.com/x-mesh/gk/internal/scan"
	"github.com/x-mesh/gk/internal/secrets"
	"github.com/x-mesh/gk/internal/secrets/gitleaksrules"
)

const secretFindingHint = "rotate the secret; add a gitleaks:allow comment on the line only if it was intentional"

// SecretPatternsRule scans with the gitleaks ruleset embedded in gk and adds
// an informational Violation naming the scanner. The embedded engine follows
// the gitleaks detection steps (it matched gitleaks 8.30.1 finding for
// finding on the gk history) and scans faster because large files are split
// across cores. The gitleaks binary
// runs instead only when the repo carries a gitleaks config (.gitleaks.toml,
// .gitleaksignore, or GITLEAKS_CONFIG*), because the embedded engine does
// not read those files.
type SecretPatternsRule struct {
	// GitleaksOpts are forwarded to scan.RunGitleaks. WorkDir is filled
	// from Input.WorkDir so callers typically leave it empty.
	GitleaksOpts scan.GitleaksOptions

	// ScanDiff scans a unified diff and ScanFile one file's content with the
	// built-in patterns. The rules package cannot import the cli package that
	// owns the scanners, so the caller injects them. Either nil disables the
	// built-in scan.
	ScanDiff func(diff string) []secrets.Finding
	ScanFile func(path, content string) []secrets.Finding

	// ScanDiffGK and ScanFileGK scan with only the rules that gk adds to the
	// gitleaks ruleset. When the gitleaks binary runs, they scan the same
	// scope next to it, and the files inside archives get the whole ruleset
	// through ScanFile, because gitleaks does not open archives by default.
	// Either nil leaves the gitleaks result alone.
	ScanDiffGK func(diff string) []secrets.Finding
	ScanFileGK func(path, content string) []secrets.Finding

	// ScanDiffBlobs and ScanDiffGKBlobs, when set, replace ScanDiff and
	// ScanDiffGK for a patch, and read the post-image of a YAML file through
	// the blob func to find the parent keys above a hunk.
	ScanDiffBlobs   func(diff string, blob func(id string) (string, bool)) []secrets.Finding
	ScanDiffGKBlobs func(diff string, blob func(id string) (string, bool)) []secrets.Finding

	// DisabledRule reports whether the config turns a rule off by its ID
	// (secrets.disable_rules). Its findings are dropped, and a notice counts
	// them. Nil keeps every rule.
	DisabledRule func(id string) bool

	// SkippedPath reports whether the config skips the file at a path
	// (secrets.skip_paths). Its findings are dropped and counted with those
	// of DisabledRule. Nil skips nothing.
	SkippedPath func(path string) bool

	// NoScanBesideGitleaks turns off the scan next to the gitleaks binary
	// (secrets.scan_beside_gitleaks: false).
	NoScanBesideGitleaks bool

	// SkipPath reports whether the ruleset skips a path, as its global path
	// allowlist skips images and fonts. A scan does not read such a blob to
	// look for UTF-16 text. Nil skips nothing.
	SkipPath func(path string) bool

	// textScan, when set, replaces ScanFile for a file that is not inside an
	// archive. The scan next to gitleaks sets it to ScanFileGK.
	textScan func(path, content string) []secrets.Finding

	// ScannerLabel describes the injected scanner in the fallback notice. It
	// is a func so a lazily loaded ruleset is not compiled until a scan
	// actually falls back. Nil reports the built-in pattern count.
	ScannerLabel func() string

	// Verify checks the credentials the embedded engine attached to its
	// findings when Input.Verify is set, keyed by Credential.ID. The caller
	// injects it so this package makes no network calls. Nil skips
	// verification.
	Verify func(context.Context, []*secrets.Credential) map[string]policy.Verification

	// runGitleaks is a test seam; nil means scan.RunGitleaks.
	runGitleaks func(context.Context, scan.GitleaksOptions) ([]scan.GitleaksFinding, error)
	// findOCIProfiles is a test seam; nil means secrets.FindOCIProfiles.
	findOCIProfiles func(string) []secrets.OCIProfile
	// archiveLimit is a test seam; nil means defaultArchiveLimit.
	archiveLimit *archiveLimit
	// patchBatch overrides patchBatchBytes in tests.
	patchBatch int
}

// ociProfileSink collects the OCI profiles in the text a scan reads. A nil
// sink collects nothing, which is the case unless verification asked for
// them. Scans run in parallel, so each unit of work fills its own slot and
// the slots are joined in order afterwards.
type ociProfileSink struct {
	find  func(string) []secrets.OCIProfile
	slots [][]secrets.OCIProfile
}

// grow adds n slots and returns the index of the first. The archives of a
// scan get their slots after the diff or files that named them.
func (s *ociProfileSink) grow(n int) int {
	if s == nil {
		return 0
	}
	base := len(s.slots)
	s.slots = append(s.slots, make([][]secrets.OCIProfile, n)...)
	return base
}

func (s *ociProfileSink) scan(slot int, text string) {
	if s != nil {
		s.slots[slot] = append(s.slots[slot], s.find(text)...)
	}
}

func (s *ociProfileSink) profiles() []secrets.OCIProfile {
	if s == nil {
		return nil
	}
	return slices.Concat(s.slots...)
}

// NewSecretPatternsRule returns a SecretPatternsRule with redaction enabled.
// The gitleaks mode follows the input scope; callers can add flags through
// GitleaksOpts.ExtraArgs after construction.
func NewSecretPatternsRule() *SecretPatternsRule {
	return &SecretPatternsRule{GitleaksOpts: scan.GitleaksOptions{Redact: true}}
}

// Name implements policy.Rule.
func (*SecretPatternsRule) Name() string { return "secret_patterns" }

// Evaluate scans with the embedded ruleset unless the repo has a gitleaks
// config, in which case it runs gitleaks and maps each finding to a
// Violation with SeverityError. A missing gitleaks binary falls back to the
// embedded ruleset with a notice that the config was not read.
func (r *SecretPatternsRule) Evaluate(ctx context.Context, in policy.Input) ([]policy.Violation, error) {
	opts := r.gitleaksOptions(in)
	if in.Runner != nil && r.builtinReady() && !scan.HasGitleaksConfig(opts.WorkDir) {
		return r.evaluateBuiltin(ctx, in, r.embeddedNotice(in))
	}
	run := r.runGitleaks
	if run == nil {
		run = scan.RunGitleaks
	}
	findings, err := run(ctx, opts)
	if err != nil {
		if errors.Is(err, scan.ErrGitleaksNotInstalled) {
			return r.evaluateBuiltin(ctx, in, r.builtinNotice(in, scan.HasGitleaksConfig(opts.WorkDir)))
		}
		return nil, fmt.Errorf("secret_patterns: %w", err)
	}

	kept := findings[:0]
	dropped := 0
	for _, f := range findings {
		if r.leftOut(f.RuleID, f.File) {
			dropped++
			continue
		}
		kept = append(kept, f)
	}
	out := append(convertFindings(kept, in.Reveal), r.disabledNotices(dropped)...)
	extra, err := r.scanBesideGitleaks(ctx, in, opts.WorkDir)
	if err != nil {
		return nil, err
	}
	out = append(out, extra...)
	if in.Verify {
		out = append(out, policy.Violation{
			RuleID:   r.Name(),
			Severity: policy.SeverityInfo,
			Message:  "nothing was verified: --verify checks findings of the embedded ruleset, and gitleaks ran instead",
			Hint:     "gitleaks runs because the repo has .gitleaks.toml or .gitleaksignore, or GITLEAKS_CONFIG or GITLEAKS_CONFIG_TOML is set",
		})
	}
	return out, nil
}

func (r *SecretPatternsRule) builtinReady() bool { return r.ScanDiff != nil && r.ScanFile != nil }

// gitleaksOptions maps the input scope onto a gitleaks invocation: staged
// changes, full history, or the default dir scan of tracked files. Push-time
// secret scanning for commits about to be published lives in cli.push
// (scanCommitsToPush); runGuardCheck never wired a push range here.
func (r *SecretPatternsRule) gitleaksOptions(in policy.Input) scan.GitleaksOptions {
	opts := r.GitleaksOpts
	if opts.WorkDir == "" {
		opts.WorkDir = in.WorkDir
	}
	if in.Reveal {
		opts.Redact = false
	}
	var scope []string
	switch {
	case in.Staged:
		opts.Mode, scope = "git", []string{"--staged"}
	case in.History:
		opts.Mode = "git"
	default:
		opts.Mode = "dir"
	}
	opts.ExtraArgs = append(scope, opts.ExtraArgs...)
	return opts
}

// scopeLabel names what a scan covered, for the notice.
func scopeLabel(in policy.Input) string {
	switch {
	case in.Staged:
		return "staged changes"
	case in.History:
		return "the history of every ref and stash entry"
	default:
		return "tracked and untracked files (ignored files excluded)"
	}
}

// evaluateBuiltin scans with the built-in patterns. Scope follows the input:
// staged changes, the history of every ref, or by default the current content
// of the tracked files.
func (r *SecretPatternsRule) evaluateBuiltin(ctx context.Context, in policy.Input, notice policy.Violation) ([]policy.Violation, error) {
	if in.Runner == nil || !r.builtinReady() {
		return []policy.Violation{{
			RuleID:   r.Name(),
			Severity: policy.SeverityInfo,
			Message:  "gitleaks not installed; secret_patterns is a no-op",
			Hint:     "brew install gitleaks  (gk doctor will confirm)",
		}}, nil
	}

	// An OCI key is checked with the profile that names its fingerprint, and
	// the profile is not a finding, so the scan collects profiles on the side.
	verify := in.Verify && r.Verify != nil
	var oci *ociProfileSink
	if verify {
		oci = &ociProfileSink{find: r.findOCIProfiles}
		if oci.find == nil {
			oci.find = secrets.FindOCIProfiles
		}
	}

	findings, archives, err := r.scanScope(ctx, in, oci)
	if err != nil {
		return nil, err
	}
	findings, dropped := r.dropDisabled(findings)
	if archives.opened > 0 {
		notice.Message += fmt.Sprintf(", including the files in %d archive(s)", archives.opened)
	}

	var verified map[string]policy.Verification
	if verify {
		bindOCIKeys(findings, oci.profiles())
		var creds []*secrets.Credential
		for _, f := range findings {
			// Most findings carry no credential. A private-key finding
			// that no OCI profile names carries a candidate, which is not
			// checked either.
			if c := f.Credential; c != nil && c.Verifiable() {
				creds = append(creds, c)
			}
		}
		if len(creds) > 0 {
			verified = r.Verify(ctx, creds)
		}
	}

	out := append([]policy.Violation{notice}, r.findingViolations(findings, in, verified)...)
	out = append(out, r.disabledNotices(dropped)...)
	out = append(out, archiveNotices(archives, in)...)
	if verify {
		out = append(out, verifySummary(r.Name(), verified))
	}
	return out, nil
}

// scanScope scans what the input asks for: the staged changes, the history
// of every ref, or by default the current content of the tracked files.
func (r *SecretPatternsRule) scanScope(ctx context.Context, in policy.Input, oci *ociProfileSink) ([]secrets.Finding, archiveReport, error) {
	readers := in.ArchiveReaders
	if readers < 1 {
		readers = DefaultArchiveReaders
	}
	switch {
	case in.Staged:
		return r.scanDiff(ctx, in.Runner, oci, readers,
			append([]string{"diff", "--cached", "--no-color"}, archivePatchExclude...),
			[]string{"diff", "--cached", "--raw", "-z", "--no-abbrev", "--no-renames"})
	case in.History:
		return r.scanHistory(ctx, in.Runner, oci, readers)
	default:
		return r.scanTrackedFiles(ctx, in.Runner, oci)
	}
}

// findingViolations maps findings of the embedded engine to violations.
// verified holds the results of --verify by Credential.ID, or nil.
func (r *SecretPatternsRule) findingViolations(findings []secrets.Finding, in policy.Input, verified map[string]policy.Verification) []policy.Violation {
	out := make([]policy.Violation, 0, len(findings))
	for _, f := range findings {
		v := policy.Violation{
			RuleID:   r.Name(),
			Severity: policy.SeverityError,
			File:     f.File,
			Line:     f.FileLine,
			Commit:   f.Commit,
			Message:  fmt.Sprintf("secret matched built-in pattern %s (%s)", f.Kind, f.Sample),
			Hint:     secretFindingHint,
		}
		if in.Reveal {
			v.Secret = f.Secret
		}
		if c := f.Credential; c != nil && c.Verifiable() && verified != nil {
			if res, ok := verified[c.ID()]; ok {
				v.Verification = &res
				if hint, ok := liveHint[res.Provider]; ok && res.Status == verifyStatusValid {
					v.Hint = hint
				}
			}
		}
		out = append(out, v)
	}
	return out
}

// archiveNotices returns the notices of the archives a scan could not open
// or read in full.
func archiveNotices(archives archiveReport, in policy.Input) []policy.Violation {
	out := make([]policy.Violation, 0, len(archives.notices))
	for _, n := range archives.notices {
		// A blob deep in the history cannot be removed without a rewrite,
		// so an archive there that the scan could not open does not fail
		// every check.
		if in.History {
			n.Severity = policy.SeverityInfo
		}
		out = append(out, n)
	}
	return out
}

// scanBesideGitleaks scans what the gitleaks binary does not when a repo's
// gitleaks config makes it run: the rules gk adds to the gitleaks ruleset,
// and the files inside archives with the whole embedded ruleset. Without it,
// adding a .gitleaksignore dropped those findings with no notice.
//
// A finding whose fingerprint .gitleaksignore lists is dropped, as gitleaks
// drops its own. The allowlists of .gitleaks.toml are not read; the notice
// says so.
func (r *SecretPatternsRule) scanBesideGitleaks(ctx context.Context, in policy.Input, workDir string) ([]policy.Violation, error) {
	if in.Runner == nil || !r.builtinReady() || r.ScanDiffGK == nil || r.ScanFileGK == nil || r.NoScanBesideGitleaks {
		return nil, nil
	}
	gk := *r
	gk.ScanDiff, gk.ScanDiffBlobs = r.ScanDiffGK, r.ScanDiffGKBlobs
	gk.textScan = r.ScanFileGK
	findings, archives, err := gk.scanScope(ctx, in, nil)
	if err != nil {
		return nil, err
	}
	ignored, err := readGitleaksIgnore(workDir)
	if err != nil {
		return nil, err
	}
	findings, dropped := r.dropDisabled(findings)
	kept := findings[:0]
	for _, f := range findings {
		if !ignoredByGitleaks(ignored, f) {
			kept = append(kept, f)
		}
	}
	notice := policy.Violation{
		RuleID:   r.Name(),
		Severity: policy.SeverityInfo,
		Message:  "gitleaks ran because of the repo gitleaks config; gk also scanned " + scopeLabel(in) + " with the rules it adds to gitleaks and the files inside .jar/.war/.ear/.zip archives with its whole ruleset",
		Hint:     "the allowlists of .gitleaks.toml do not apply to these findings; list a finding's fingerprint in .gitleaksignore or add a gitleaks:allow comment on its line",
	}
	if archives.opened > 0 {
		notice.Message += fmt.Sprintf(" (%d archive(s))", archives.opened)
	}
	out := append([]policy.Violation{notice}, r.findingViolations(kept, in, nil)...)
	out = append(out, r.disabledNotices(dropped)...)
	return append(out, archiveNotices(archives, in)...), nil
}

// leftOut reports whether the config leaves out a finding of rule id in the
// file at path.
func (r *SecretPatternsRule) leftOut(id, path string) bool {
	return r.DisabledRule != nil && r.DisabledRule(id) || r.SkippedPath != nil && r.SkippedPath(path)
}

// dropDisabled removes the findings that the config leaves out, by rule or
// by path, and returns how many it removed.
func (r *SecretPatternsRule) dropDisabled(findings []secrets.Finding) ([]secrets.Finding, int) {
	if r.DisabledRule == nil && r.SkippedPath == nil {
		return findings, 0
	}
	kept := findings[:0]
	for _, f := range findings {
		if !r.leftOut(f.Kind, f.File) {
			kept = append(kept, f)
		}
	}
	return kept, len(findings) - len(kept)
}

// disabledNotices counts the findings that secrets.disable_rules and
// secrets.skip_paths dropped, so what the config leaves out does not read as
// a clean scan.
func (r *SecretPatternsRule) disabledNotices(n int) []policy.Violation {
	if n == 0 {
		return nil
	}
	return []policy.Violation{{
		RuleID:   r.Name(),
		Severity: policy.SeverityInfo,
		Message:  fmt.Sprintf("%d finding(s) that secrets.disable_rules or secrets.skip_paths leave out were not reported", n),
		Hint:     "gk config get secrets.disable_rules and gk config get secrets.skip_paths show what is left out",
	}}
}

// readGitleaksIgnore reads the fingerprints that .gitleaksignore in dir
// lists, or none when there is no such file.
func readGitleaksIgnore(dir string) (map[string]bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, ".gitleaksignore"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("secret_patterns: read .gitleaksignore: %w", err)
	}
	set := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			set[line] = true
		}
	}
	return set, nil
}

// ignoredByGitleaks reports whether set lists the fingerprint of f in either
// form gitleaks 8.30.1 accepts: file:rule:line, which matches in every
// commit, or commit:file:rule:line.
func ignoredByGitleaks(set map[string]bool, f secrets.Finding) bool {
	fp := f.File + ":" + f.Kind + ":" + strconv.Itoa(f.FileLine)
	return set[fp] || (f.Commit != "" && set[f.Commit+":"+fp])
}

// scanText scans a file that is not inside an archive.
func (r *SecretPatternsRule) scanText(path, content string) []secrets.Finding {
	if r.textScan != nil {
		return r.textScan(path, content)
	}
	return r.ScanFile(path, content)
}

// archivePatchExclude leaves the archives out of the patches, because the
// archive scan reads them. Git decompresses a whole blob to call it binary,
// and on histories with many committed jars that took up to half of the
// scan time. A patch shows an archive only as "Binary files differ", and
// no built-in path rule matches an archive name.
var archivePatchExclude = func() []string {
	args := []string{"--"}
	for _, ext := range secrets.ArchiveExts {
		args = append(args, ":(top,exclude,glob,icase)**/*"+ext)
	}
	return args
}()

// patchBudgetBytes is how much patch text the patch scans of one run hold
// together before they scan it. The patch of a history with committed
// build output reached 21.9 GB, and holding chunks of it whole ran out of
// a 16 GB memory limit. A history scan splits the budget among the chunks
// that it reads at once. The engine leaves cores idle at the end of each
// batch, and with few chunks no other chunk fills them: with 4 chunks,
// 32 MiB batches made a scan 16% slower and 256 MiB batches 1.7% slower.
const patchBudgetBytes = 1 << 30

// patchBatchBytes is the batch size of each of n patch scans that run at
// once. A batch ends only between files, so it can hold one file more.
func (r *SecretPatternsRule) patchBatchBytes(n int) int {
	if r.patchBatch > 0 {
		return r.patchBatch
	}
	return patchBudgetBytes / max(n, 1)
}

// patchResult is what scanPatch found in one patch.
type patchResult struct {
	findings []secrets.Finding
	// yamlSkipped counts the YAML files scanned without the parent keys
	// above their hunks; see BlobReader.
	yamlSkipped int
	// binaries are the files that the patch calls binary, with full blob
	// ids, for the UTF-16 check. SkipPath leaves out images and fonts.
	binaries []archiveRef
}

// scanPatch scans the patch that git prints for args, a batch of whole
// files at a time. The engine scans each file on its own, and the OCI
// profile search stops at a file header, so the findings do not depend on
// where a batch ends.
func (r *SecretPatternsRule) scanPatch(ctx context.Context, runner git.Runner, oci *ociProfileSink, slot, limit int, args []string) (patchResult, error) {
	blobs := NewBlobReader(ctx, runner)
	scanDiff := r.ScanDiff
	if r.ScanDiffBlobs != nil {
		scanDiff = func(d string) []secrets.Finding { return r.ScanDiffBlobs(d, blobs.Read) }
	}
	var bins binaryFiles
	found, err := r.streamPatch(ctx, runner, oci, slot, limit, args, scanDiff, &bins)
	if err == nil {
		err = blobs.Err()
	}
	if err != nil {
		return patchResult{}, err
	}
	binaries, err := r.fullBlobIDs(ctx, runner, bins.refs)
	if err != nil {
		return patchResult{}, err
	}
	return patchResult{findings: found, yamlSkipped: blobs.Skipped(), binaries: binaries}, nil
}

// binaryFiles collects, line by line, the files of a patch that git calls
// binary: a "Binary files … differ" line in a file's header, with the
// post-image blob id of its index line.
type binaryFiles struct {
	header, blob string
	refs         []archiveRef
}

func (b *binaryFiles) line(line string) {
	switch {
	case strings.HasPrefix(line, "diff --git "):
		b.header, b.blob = strings.TrimRight(line, "\n"), ""
	case strings.HasPrefix(line, "index ") && b.header != "":
		if _, ids, ok := strings.Cut(strings.TrimRight(line, "\n"), ".."); ok {
			b.blob, _, _ = strings.Cut(ids, " ")
		}
	case strings.HasPrefix(line, "Binary files ") && b.header != "":
		if strings.Trim(b.blob, "0") != "" {
			b.refs = append(b.refs, archiveRef{blob: b.blob, path: gitleaksrules.HeaderPath(b.header), text: true})
		}
		b.header = ""
	}
}

// fullBlobIDs replaces the abbreviated blob ids of refs with full ones, and
// drops the refs whose path SkipPath skips or whose id names no blob.
func (r *SecretPatternsRule) fullBlobIDs(ctx context.Context, runner git.Runner, refs []archiveRef) ([]archiveRef, error) {
	var keep []archiveRef
	var ids strings.Builder
	for _, ref := range refs {
		if ref.path == "" || secrets.IsArchive(ref.path) || r.SkipPath != nil && r.SkipPath(ref.path) {
			continue
		}
		keep = append(keep, ref)
		ids.WriteString(ref.blob + "\n")
	}
	if len(keep) == 0 {
		return nil, nil
	}
	stream, ok := runner.(git.Streamer)
	if !ok {
		return nil, nil
	}
	var out bytes.Buffer
	if err := stream.Stream(ctx, strings.NewReader(ids.String()), &out, "cat-file", "--batch-check"); err != nil {
		return nil, fmt.Errorf("secret_patterns: built-in scan: %w", err)
	}
	lines := strings.Split(out.String(), "\n")
	var full []archiveRef
	for i, ref := range keep {
		if i >= len(lines) {
			break
		}
		// "<oid> blob <size>", or "<id> missing" and "<id> ambiguous".
		if f := strings.Fields(lines[i]); len(f) == 3 && f[1] == "blob" {
			ref.blob = f[0]
			full = append(full, ref)
		}
	}
	return full, nil
}

func (r *SecretPatternsRule) streamPatch(ctx context.Context, runner git.Runner, oci *ociProfileSink, slot, limit int, args []string, scanDiff func(string) []secrets.Finding, bins *binaryFiles) ([]secrets.Finding, error) {
	stream, ok := runner.(git.Streamer)
	if !ok {
		diff, err := scanCommand(ctx, runner, args...)
		if err != nil {
			return nil, err
		}
		for line := range strings.SplitSeq(diff, "\n") {
			bins.line(line)
		}
		oci.scan(slot, diff)
		return scanDiff(diff), nil
	}
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := stream.Stream(ctx, nil, pw, args...)
		pw.CloseWithError(err)
		done <- err
	}()
	var found []secrets.Finding
	var batch strings.Builder
	var currentCommit string
	attachCommit := func(fs []secrets.Finding) []secrets.Finding {
		if currentCommit == "" {
			return fs
		}
		for i := range fs {
			if fs[i].Commit == "" {
				fs[i].Commit = currentCommit
			}
		}
		return fs
	}
	flush := func() {
		if batch.Len() == 0 {
			return
		}
		diff := batch.String()
		batch.Reset()
		found = append(found, attachCommit(scanDiff(diff))...)
		oci.scan(slot, diff)
	}
	in := bufio.NewReaderSize(pr, 1<<20)
	var readErr error
	for {
		// ReadString has no line limit: a source map is one line of many MB.
		line, err := in.ReadString('\n')
		if strings.HasPrefix(line, "commit ") {
			if batch.Len() > 0 && strings.Contains(batch.String(), "diff --git ") {
				flush()
			}
			currentCommit = strings.TrimSpace(strings.TrimPrefix(line, "commit "))
		}
		if strings.HasPrefix(line, "diff --git ") && batch.Len() >= limit {
			flush()
		}
		bins.line(line)
		batch.WriteString(line)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
	}
	// Closing the read end ends a git process that a read error left
	// blocked on a full pipe. Close of a PipeReader always returns nil.
	_ = pr.Close()
	if err := <-done; err != nil {
		return nil, fmt.Errorf("secret_patterns: built-in scan: %w", err)
	}
	if readErr != nil {
		return nil, fmt.Errorf("secret_patterns: built-in scan: %w", readErr)
	}
	flush()
	return found, nil
}

// scanDiff scans the patch of one `git diff` and the archives that the raw
// form of the same diff adds or changes.
func (r *SecretPatternsRule) scanDiff(ctx context.Context, runner git.Runner, oci *ociProfileSink, readers int, patchArgs, rawArgs []string) ([]secrets.Finding, archiveReport, error) {
	res, err := r.scanPatch(ctx, runner, oci, oci.grow(1), r.patchBatchBytes(1), patchArgs)
	if err != nil {
		return nil, archiveReport{}, err
	}
	raw, err := scanCommand(ctx, runner, rawArgs...)
	if err != nil {
		return nil, archiveReport{}, err
	}
	found, report, err := r.scanArchiveBlobs(ctx, runner, oci, readers, append(rawArchives(raw), res.binaries...))
	report.notices = append(report.notices, r.yamlSkippedNotices(res.yamlSkipped)...)
	return append(res.findings, found...), report, err
}

// yamlSkippedNotices tells how many YAML files were scanned without the
// parent keys above their hunks, when any were.
func (r *SecretPatternsRule) yamlSkippedNotices(n int) []policy.Violation {
	if n == 0 {
		return nil
	}
	return []policy.Violation{{
		RuleID:   r.Name(),
		Severity: policy.SeverityInfo,
		Message:  fmt.Sprintf("%d YAML file(s) scanned without the keys above their changed lines", n),
		Hint:     fmt.Sprintf("a file larger than %d MiB or one whose content is not in the repository (a partial clone) is not read; the keys on the changed lines are still checked", mib(BlobReaderMax)),
	}}
}

// bindOCIKeys replaces the private-key candidates that a profile names with
// OCI credentials. The match is by key fingerprint, so the profile and the
// key can be in different files or commits.
func bindOCIKeys(findings []secrets.Finding, profiles []secrets.OCIProfile) {
	if len(profiles) == 0 {
		return
	}
	for i := range findings {
		if c := findings[i].Credential; c != nil && !c.Verifiable() {
			if bound := secrets.BindOCI(c, profiles); bound != nil {
				findings[i].Credential = bound
			}
		}
	}
}

// verifyStatusValid mirrors verify.StatusValid without importing the
// network package here.
const verifyStatusValid = "valid"

// liveHint replaces the generic hint on a finding the issuer accepted. A
// live GCP API key can be a client key that is public by design, so its
// hint points at restrictions instead of deletion only.
var liveHint = map[string]string{
	secrets.ProviderAWS:   "the key is live: deactivate it in IAM now, then rotate it",
	secrets.ProviderSlack: "the token is live: revoke it now (auth.revoke, or reinstall the app), then issue a new one",
	secrets.ProviderGCP:   "the key exists: delete it, or if it is a client key that must stay public, restrict it to its APIs and apps in the Google Cloud console",
	secrets.ProviderOCI:   "the key is live: delete this API key from its user in the OCI console now, then add a new key",
}

var providerLabel = map[string]string{
	secrets.ProviderAWS:   "AWS",
	secrets.ProviderSlack: "Slack",
	secrets.ProviderGCP:   "GCP",
	secrets.ProviderOCI:   "OCI",
}

// verifySummary counts the distinct credentials per outcome, so a value
// repeated across files or commits counts once.
func verifySummary(rule string, verified map[string]policy.Verification) policy.Violation {
	if len(verified) == 0 {
		return policy.Violation{RuleID: rule, Severity: policy.SeverityInfo, Message: "verify: no AWS, Slack, GCP, or OCI credential to check"}
	}
	counts := map[string]map[string]int{}
	for _, v := range verified {
		if counts[v.Provider] == nil {
			counts[v.Provider] = map[string]int{}
		}
		counts[v.Provider][v.Status]++
	}
	var groups []string
	for _, p := range []string{secrets.ProviderAWS, secrets.ProviderSlack, secrets.ProviderGCP, secrets.ProviderOCI} {
		var parts []string
		for _, s := range []string{"valid", "rejected", "unknown", "unverifiable"} {
			if n := counts[p][s]; n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", n, s))
			}
		}
		if len(parts) > 0 {
			groups = append(groups, providerLabel[p]+" "+strings.Join(parts, ", "))
		}
	}
	v := policy.Violation{
		RuleID:   rule,
		Severity: policy.SeverityInfo,
		Message:  fmt.Sprintf("verify: checked %d credential(s): %s", len(verified), strings.Join(groups, "; ")),
	}
	var hints []string
	if counts[secrets.ProviderAWS]["rejected"] > 0 {
		hints = append(hints, "AWS rejected means the global STS endpoint refused the key; a China or GovCloud key is refused there too")
	}
	if counts[secrets.ProviderOCI]["rejected"] > 0 {
		hints = append(hints, "OCI rejected means OCI answered 401 for the key in the profile's region; a tenancy that is not subscribed to that region gets the same answer")
	}
	v.Hint = strings.Join(hints, "; ")
	return v
}

func scanCommand(ctx context.Context, runner git.Runner, args ...string) (string, error) {
	stdout, _, err := runner.Run(ctx, args...)
	if err != nil {
		return "", fmt.Errorf("secret_patterns: built-in scan: %w", err)
	}
	return string(stdout), nil
}

// trackedWorktreeFile is one tracked path on disk. Size comes from Lstat, so
// an archive over the size limit is not read.
type trackedWorktreeFile struct {
	rel  string
	full string
	size int64
}

// sniff reads the first BinarySniff bytes, enough for secrets.LooksBinary.
func (f trackedWorktreeFile) sniff() ([]byte, error) {
	file, err := os.Open(f.full)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	buf := make([]byte, secrets.BinarySniff)
	n, err := io.ReadFull(file, buf)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return buf[:n], nil
	}
	if err != nil {
		return nil, err
	}
	return buf, nil
}

func (f trackedWorktreeFile) readAll() ([]byte, error) { return os.ReadFile(f.full) }

// scanWorktreeFile scans one tracked file. A binary archive over the size
// limit is not read, and a binary file that is not an archive is read only as
// far as the binary test needs. A text file is scanned whole at any size, also
// at an archive path, because a part that is not scanned would read as clean.
func (r *SecretPatternsRule) scanWorktreeFile(f trackedWorktreeFile, oci *ociProfileSink, slot int) ([]secrets.Finding, archiveResult, error) {
	readErr := func(err error) error { return fmt.Errorf("secret_patterns: read %s: %w", f.rel, err) }
	if secrets.IsArchive(f.rel) {
		if n := r.tooLarge(f.rel, f.size); n != nil {
			prefix, err := f.sniff()
			if err != nil {
				return nil, archiveResult{}, readErr(err)
			}
			content := ""
			if !secrets.LooksBinary(prefix) {
				data, err := f.readAll()
				if err != nil {
					return nil, archiveResult{}, readErr(err)
				}
				content = string(data)
			}
			oci.scan(slot, content)
			return r.scanText(f.rel, content), archiveResult{notice: n}, nil
		}
		data, err := f.readAll()
		if err != nil {
			return nil, archiveResult{}, readErr(err)
		}
		findings, arch := r.scanTrackedArchive(f.rel, data, oci, slot)
		return findings, arch, nil
	}
	prefix, err := f.sniff()
	if err != nil {
		return nil, archiveResult{}, readErr(err)
	}
	if _, ok := secrets.DecodeUTF16(prefix); ok {
		data, err := f.readAll()
		if err != nil {
			return nil, archiveResult{}, readErr(err)
		}
		content, _ := secrets.DecodeUTF16(data)
		oci.scan(slot, content)
		return r.scanText(f.rel, content), archiveResult{}, nil
	}
	if secrets.LooksBinary(prefix) {
		oci.scan(slot, "")
		return r.scanText(f.rel, ""), archiveResult{}, nil
	}
	data := prefix
	if len(prefix) == secrets.BinarySniff {
		if data, err = f.readAll(); err != nil {
			return nil, archiveResult{}, readErr(err)
		}
	}
	content := string(data)
	oci.scan(slot, content)
	return r.scanText(f.rel, content), archiveResult{}, nil
}

// scanTrackedArchive scans a tracked file at an archive path as
// scanArchiveBlob scans one in --staged and --history: text that does not
// open as a zip file is scanned as text, with no archive notice.
func (r *SecretPatternsRule) scanTrackedArchive(rel string, data []byte, oci *ociProfileSink, slot int) ([]secrets.Finding, archiveResult) {
	content := string(data)
	if !secrets.LooksBinary(data) && !secrets.OpensAsArchive(data) {
		oci.scan(slot, content)
		return r.scanText(rel, content), archiveResult{}
	}
	if secrets.LooksBinary(data) {
		content = ""
	}
	findings := r.scanText(rel, content)
	oci.scan(slot, content)
	arch := r.scanArchive(rel, data, oci, slot)
	return append(findings, arch.findings...), arch
}

// scanTrackedFiles scans the working-tree content of every tracked file and
// of every untracked file that is not ignored, so uncommitted edits and new
// files count and ignored files do not. Files are read and scanned in
// parallel; findings keep `git ls-files` order, tracked files first. A binary
// file is matched by path only, which is what path rules such as pkcs12-file
// need.
func (r *SecretPatternsRule) scanTrackedFiles(ctx context.Context, runner git.Runner, oci *ociProfileSink) ([]secrets.Finding, archiveReport, error) {
	top, err := scanCommand(ctx, runner, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, archiveReport{}, err
	}
	// Only the newline: a repo path may start or end with a space.
	root := strings.TrimSuffix(top, "\n")
	// The :/ pathspec lists the whole repo even when gk runs in a subdirectory.
	listing, err := scanCommand(ctx, runner, "ls-files", "-z", "--full-name", "--", ":/")
	if err != nil {
		return nil, archiveReport{}, err
	}
	// A new file is the one most often committed by mistake.
	untracked, err := scanCommand(ctx, runner, "ls-files", "-z", "--others", "--exclude-standard", "--full-name", "--", ":/")
	if err != nil {
		return nil, archiveReport{}, err
	}
	var paths []string
	for p := range strings.SplitSeq(listing+untracked, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}

	results := make([][]secrets.Finding, len(paths))
	archives := make([]archiveResult, len(paths))
	oci.grow(len(paths))
	var g errgroup.Group
	g.SetLimit(runtime.GOMAXPROCS(0))
	for i, p := range paths {
		g.Go(func() error {
			full := filepath.Join(root, filepath.FromSlash(p))
			info, err := os.Lstat(full)
			if errors.Is(err, fs.ErrNotExist) {
				// Deleted in the working tree: nothing left to scan.
				return nil
			}
			if err != nil {
				// An unreadable path is not a clean one.
				return fmt.Errorf("secret_patterns: stat %s: %w", p, err)
			}
			if !info.Mode().IsRegular() {
				// Symlinks and submodule directories have no content of their own.
				return nil
			}
			findings, arch, err := r.scanWorktreeFile(trackedWorktreeFile{rel: p, full: full, size: info.Size()}, oci, i)
			if err != nil {
				return err
			}
			results[i] = findings
			archives[i] = arch
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, archiveReport{}, err
	}
	var out []secrets.Finding
	for _, f := range results {
		out = append(out, f...)
	}
	return out, joinArchives(archives), nil
}

// History chunk bounds. Each chunk is one `git log --no-walk` process, so a
// chunk too small spends more on process start than on diffs, and the upper
// bound keeps the SHA list well under the OS argument-length limit.
const (
	historyChunkMin = 32
	historyChunkMax = 1000
)

// scanHistory scans every commit reachable from any ref. A single
// `git log -p --all` produces the diffs on one core and took longer than
// the scan itself, so the commits are split into chunks that git diffs in
// parallel, and each chunk is scanned as soon as its diff arrives. The
// options match gitleaks' git mode (-U0, all refs), and findings keep
// rev-list order. --remerge-diff also diffs each merge commit against the
// automatic merge of its parents, which plain `git log -p` leaves out, so a
// secret added while resolving a conflict is scanned. gk needs git 2.38 or
// later, and --remerge-diff came in 2.36.
func (r *SecretPatternsRule) scanHistory(ctx context.Context, runner git.Runner, oci *ociProfileSink, readers int) ([]secrets.Finding, archiveReport, error) {
	stashes, err := stashCommits(ctx, runner)
	if err != nil {
		return nil, archiveReport{}, err
	}
	revs, err := scanCommand(ctx, runner, append([]string{"rev-list", "--all"}, stashes...)...)
	if err != nil {
		return nil, archiveReport{}, err
	}
	shas := strings.Fields(revs)
	if len(shas) == 0 {
		return nil, archiveReport{}, nil
	}
	workers := runtime.GOMAXPROCS(0)
	per := min(max((len(shas)+workers-1)/workers, historyChunkMin), historyChunkMax)
	var chunks [][]string
	for lo := 0; lo < len(shas); lo += per {
		chunks = append(chunks, shas[lo:min(lo+per, len(shas))])
	}

	results := make([][]secrets.Finding, len(chunks))
	skipped := make([]int, len(chunks))
	refs := make([][]archiveRef, len(chunks))
	oci.grow(len(chunks))
	batch := r.patchBatchBytes(min(len(chunks), workers))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(workers)
	for i, chunk := range chunks {
		g.Go(func() error {
			// The commit of a finding comes from the "commit <sha>" header,
			// so the format must not follow format.pretty or log.decorate.
			args := append([]string{"log", "-p", "-U0", "--no-color", "--pretty=medium", "--no-decorate", "--remerge-diff", "--no-walk=unsorted"}, chunk...)
			res, err := r.scanPatch(gctx, runner, oci, i, batch, append(args, archivePatchExclude...))
			if err != nil {
				return err
			}
			results[i], skipped[i] = res.findings, res.yamlSkipped
			// A patch shows only "Binary files differ" for an archive, so
			// the blob ids come from a raw diff. Without rename detection a
			// renamed archive is listed as added, and its new content is
			// scanned even when the rename changed it.
			args = append([]string{"log", "--raw", "-z", "--no-abbrev", "--no-renames", "--remerge-diff", "--format=", "--no-walk=unsorted"}, chunk...)
			raw, err := scanCommand(gctx, runner, args...)
			if err != nil {
				return err
			}
			refs[i] = append(rawArchives(raw), res.binaries...)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, archiveReport{}, err
	}
	var out []secrets.Finding
	for _, f := range results {
		out = append(out, f...)
	}
	found, report, err := r.scanArchiveBlobs(ctx, runner, oci, readers, slices.Concat(refs...))
	if err != nil {
		return nil, archiveReport{}, err
	}
	sum := 0
	for _, n := range skipped {
		sum += n
	}
	report.notices = append(report.notices, r.yamlSkippedNotices(sum)...)
	out = append(out, found...)

	worktree, wtReport, err := r.scanStashWorktrees(ctx, runner, oci, readers, stashes)
	if err != nil {
		return nil, archiveReport{}, err
	}
	report.opened += wtReport.opened
	report.notices = append(report.notices, wtReport.notices...)
	return append(out, worktree...), report, nil
}

// scanStashWorktrees scans the working-tree changes of each stash entry made
// with --include-untracked or --all. Such a stash commit has three parents,
// and --remerge-diff shows nothing for a commit with more than two, so the
// history patches leave out its unstaged edits. Its diff from the second
// parent, the index commit, is those edits alone; the staged changes and the
// untracked files are in the other parents, which the history scan reads.
func (r *SecretPatternsRule) scanStashWorktrees(ctx context.Context, runner git.Runner, oci *ociProfileSink, readers int, stashes []string) ([]secrets.Finding, archiveReport, error) {
	if len(stashes) == 0 {
		return nil, archiveReport{}, nil
	}
	parents, err := scanCommand(ctx, runner, append([]string{"rev-list", "--no-walk", "--parents"}, stashes...)...)
	if err != nil {
		return nil, archiveReport{}, err
	}
	var out []secrets.Finding
	var report archiveReport
	for line := range strings.SplitSeq(parents, "\n") {
		ids := strings.Fields(line)
		if len(ids) < 4 {
			continue
		}
		stash, index := ids[0], ids[2]
		found, rep, err := r.scanDiff(ctx, runner, oci, readers,
			append([]string{"diff", "-U0", "--no-color", index, stash}, archivePatchExclude...),
			[]string{"diff", "--raw", "-z", "--no-abbrev", "--no-renames", index, stash})
		if err != nil {
			return nil, archiveReport{}, err
		}
		for i := range found {
			if found[i].Commit == "" {
				found[i].Commit = stash
			}
		}
		out = append(out, found...)
		report.opened += rep.opened
		report.notices = append(report.notices, rep.notices...)
	}
	return out, report, nil
}

// stashCommits returns every entry of the stash list. --all reaches only the
// newest one, through refs/stash; the older entries live in its reflog.
func stashCommits(ctx context.Context, runner git.Runner) ([]string, error) {
	_, _, err := runner.Run(ctx, "rev-parse", "--verify", "--quiet", "refs/stash")
	var exitErr *git.ExitError
	if errors.As(err, &exitErr) && exitErr.Code == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("secret_patterns: built-in scan: %w", err)
	}
	out, err := scanCommand(ctx, runner, "reflog", "show", "--format=%H", "refs/stash")
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// archiveLimit bounds the archives the built-in scan opens. An archive over
// a limit is reported as not scanned instead of failing the check, because a
// blob deep in the history cannot be fixed by a new commit.
type archiveLimit struct {
	// bytes is the largest archive read into memory. A Spring Boot jar with
	// its dependencies is often 50 to 200 MB.
	bytes int64
	zip   secrets.ZipLimits
}

var defaultArchiveLimit = archiveLimit{
	bytes: 512 << 20,
	// A jar shaded with its dependencies lists tens of thousands of classes.
	// TotalBytes bounds the work one archive can cause: a zip of many files
	// at the entry limit would otherwise expand without end.
	zip: secrets.ZipLimits{Entries: 1 << 18, EntryBytes: 64 << 20, TotalBytes: 1 << 30},
}

func (r *SecretPatternsRule) limit() archiveLimit {
	if r.archiveLimit != nil {
		return *r.archiveLimit
	}
	return defaultArchiveLimit
}

// archiveWorkers bounds how many archives are scanned at once. Each holds its
// whole blob in memory, because a zip file is read from its end.
const archiveWorkers = 4

// archiveDeltaBaseCache is the delta base cache of the processes that read
// the archives when no git config sets core.deltaBaseCacheLimit.
// The versions of a jar are deltas of each other. On a history of 192 jars
// of 14 GB, one process read them in 29.9s with git's 96 MiB default and in
// 18.0s with 512 MiB, for 380 MB more memory; 1 GiB took 17.0s for 890 MB
// more. Where the jars are not deltas, the cache stays small.
const archiveDeltaBaseCache = "512m"

// archiveBatchArgs returns the cat-file command that reads the archives.
func archiveBatchArgs(ctx context.Context, runner git.Runner) ([]string, error) {
	out, _, err := runner.Run(ctx, "config", "--get", "core.deltaBaseCacheLimit")
	var exitErr *git.ExitError
	switch {
	case err == nil && strings.TrimSpace(string(out)) != "":
		return []string{"cat-file", "--batch"}, nil
	case err == nil, errors.As(err, &exitErr) && exitErr.Code == 1:
		// `git config --get` exits with 1 when the key is not set.
		return []string{"-c", "core.deltaBaseCacheLimit=" + archiveDeltaBaseCache, "cat-file", "--batch"}, nil
	default:
		return nil, fmt.Errorf("secret_patterns: built-in scan: %w", err)
	}
}

// DefaultArchiveReaders is how many cat-file processes read the archive
// blobs. Each one holds the blob it rebuilds. On histories of 132 to 202
// jars where the archives took most of the time, two readers took 16-27%
// less time than one for up to 0.25 GB more memory, and four took 22-39%
// less for up to 0.6 GB more.
const DefaultArchiveReaders = 2

// archiveRef is an archive blob and the path it was committed at. text marks
// a blob that git calls binary and that is read only to scan it as UTF-16
// text with a byte order mark.
type archiveRef struct {
	blob, path string
	text       bool
}

// rawArchives returns the zip archives that a `git diff --raw -z` or
// `git log --raw -z` listing adds or changes.
func rawArchives(raw string) []archiveRef {
	var out []archiveRef
	fields := strings.Split(raw, "\x00")
	for i := 0; i < len(fields); i++ {
		head, ok := strings.CutPrefix(fields[i], ":")
		if !ok {
			continue
		}
		// :old-mode new-mode old-blob new-blob status, then one path, or
		// two for a rename or copy.
		meta := strings.Fields(head)
		if len(meta) != 5 {
			continue
		}
		status := meta[4][0]
		paths := 1
		if status == 'R' || status == 'C' {
			paths = 2
		}
		if i+paths >= len(fields) {
			break
		}
		i += paths
		mode, blob, p := meta[1], meta[3], fields[i]
		// A deleted file has no new blob, and a symlink or submodule has no
		// archive content.
		if status == 'D' || (mode != "100644" && mode != "100755") || strings.Trim(blob, "0") == "" {
			continue
		}
		if secrets.IsArchive(p) {
			out = append(out, archiveRef{blob: blob, path: p})
		}
	}
	return out
}

// archiveResult is what scanning one archive found.
type archiveResult struct {
	findings []secrets.Finding
	opened   bool
	notice   *policy.Violation
}

// archiveReport sums the archives of a scan for the notices.
type archiveReport struct {
	opened  int
	notices []policy.Violation
}

func joinArchives(results []archiveResult) archiveReport {
	var rep archiveReport
	for _, a := range results {
		if a.opened {
			rep.opened++
		}
		if a.notice != nil {
			rep.notices = append(rep.notices, *a.notice)
		}
	}
	return rep
}

// scanArchiveBlobs reads each archive blob once, however many commits carry
// it, and scans the files inside it under each distinct path it was committed
// at: a path allowlist that skips the blob at one path must not hide it at
// another. Findings keep the order of refs. Up to readers `cat-file --batch`
// processes read the blobs. The versions of a jar are stored as deltas of
// each other, and a process per blob rebuilt each delta chain from the start
// (114s of CPU against 29s for 192 jars of 14 GB). So each process reads a
// contiguous run of refs in history order: in hash order, the same jars took
// 102s to read.
func (r *SecretPatternsRule) scanArchiveBlobs(ctx context.Context, runner git.Runner, oci *ociProfileSink, readers int, refs []archiveRef) ([]secrets.Finding, archiveReport, error) {
	// targets are the distinct (blob, path) pairs; blobs lists each blob
	// once with the indexes of its targets.
	type blobTargets struct {
		blob    string
		targets []int
	}
	var targets []archiveRef
	var blobs []blobTargets
	seenTarget := make(map[archiveRef]bool, len(refs))
	blobAt := make(map[string]int, len(refs))
	for _, ref := range refs {
		if seenTarget[ref] {
			continue
		}
		seenTarget[ref] = true
		i, ok := blobAt[ref.blob]
		if !ok {
			i = len(blobs)
			blobAt[ref.blob] = i
			blobs = append(blobs, blobTargets{blob: ref.blob})
		}
		blobs[i].targets = append(blobs[i].targets, len(targets))
		targets = append(targets, ref)
	}
	if len(blobs) == 0 {
		return nil, archiveReport{}, nil
	}
	stream, ok := runner.(git.Streamer)
	if !ok {
		return nil, archiveReport{}, errors.New("secret_patterns: the git runner cannot stream the archive blobs")
	}
	results := make([]archiveResult, len(targets))
	base := oci.grow(len(targets))

	// Sizes first, so an archive over the limit is never inflated.
	var ids strings.Builder
	for _, b := range blobs {
		ids.WriteString(b.blob + "\n")
	}
	var check bytes.Buffer
	if err := stream.Stream(ctx, strings.NewReader(ids.String()), &check, "cat-file", "--batch-check"); err != nil {
		return nil, archiveReport{}, fmt.Errorf("secret_patterns: built-in scan: %w", err)
	}
	var keep []blobTargets
	var sizes []int64
	for _, b := range blobs {
		size, err := batchHeader(&check, b.blob)
		if err != nil {
			return nil, archiveReport{}, err
		}
		var read []int
		for _, t := range b.targets {
			switch {
			// A binary file is read only to look for UTF-16 text, and a
			// larger one is not configuration. No notice: most are images.
			case targets[t].text && size > BlobReaderMax:
			case !targets[t].text && r.limit().bytes < size:
				results[t].notice = r.tooLarge(targets[t].path, size)
			default:
				read = append(read, t)
			}
		}
		if len(read) == 0 {
			continue
		}
		keep = append(keep, blobTargets{blob: b.blob, targets: read})
		sizes = append(sizes, size)
	}

	batch, err := archiveBatchArgs(ctx, runner)
	if err != nil {
		return nil, archiveReport{}, err
	}

	// A failed reader cancels the others, so the scan fails without reading
	// the rest of their runs. The cause is the error to return: the errors of
	// the cancelled readers only echo it.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	// A slot is taken before a blob is read, so at most archiveWorkers
	// blobs are in memory at once, whatever the number of readers.
	slots := make(chan struct{}, archiveWorkers)
	var scans sync.WaitGroup
	read := func(run []blobTargets) error {
		var ids strings.Builder
		for _, b := range run {
			ids.WriteString(b.blob + "\n")
		}
		pr, pw := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := stream.Stream(ctx, strings.NewReader(ids.String()), pw, batch...)
			pw.CloseWithError(err)
			done <- err
		}()
		in := bufio.NewReaderSize(pr, 1<<16)
		var readErr error
	reading:
		for _, b := range run {
			if ctx.Err() != nil {
				readErr = context.Cause(ctx)
				break
			}
			size, err := batchHeader(in, b.blob)
			if err != nil {
				readErr = err
				break
			}
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				readErr = context.Cause(ctx)
				break reading
			}
			// The content is followed by a newline.
			data := make([]byte, size+1)
			if _, err := io.ReadFull(in, data); err != nil {
				<-slots
				readErr = fmt.Errorf("secret_patterns: read %s: %w", targets[b.targets[0]].path, err)
				break
			}
			scans.Go(func() {
				defer func() { <-slots }()
				for _, t := range b.targets {
					if targets[t].text {
						results[t] = r.scanUTF16Blob(targets[t].path, data[:size], oci, base+t)
						continue
					}
					results[t] = r.scanArchiveBlob(targets[t].path, data[:size], oci, base+t)
				}
			})
		}
		// Closing the read end ends a git process that a read error left
		// blocked on a full pipe. Close of a PipeReader always returns nil.
		_ = pr.Close()
		if err := <-done; err != nil && readErr == nil {
			readErr = fmt.Errorf("secret_patterns: built-in scan: %w", err)
		}
		return readErr
	}
	var reads sync.WaitGroup
	lo := 0
	for _, hi := range splitRuns(sizes, min(readers, len(keep))) {
		run := keep[lo:hi]
		lo = hi
		reads.Go(func() {
			if err := read(run); err != nil {
				cancel(err)
			}
		})
	}
	reads.Wait()
	scans.Wait()
	// A context that the caller cancelled ends the scan too, and a scan
	// that stopped early must not pass for a complete one.
	if err := context.Cause(ctx); err != nil {
		return nil, archiveReport{}, err
	}
	var out []secrets.Finding
	for _, a := range results {
		out = append(out, a.findings...)
	}
	return out, joinArchives(results), nil
}

// splitRuns cuts items with these sizes, in order, into at most n runs of
// about the same number of bytes, and returns the end index of each run. No
// run is empty.
func splitRuns(sizes []int64, n int) []int {
	var total int64
	for _, s := range sizes {
		total += s
	}
	var ends []int
	var acc int64
	for i, s := range sizes[:max(len(sizes)-1, 0)] {
		acc += s
		if len(ends) < n-1 && acc*int64(n) >= total*int64(len(ends)+1) {
			ends = append(ends, i+1)
		}
	}
	if len(sizes) > 0 {
		ends = append(ends, len(sizes))
	}
	return ends
}

// batchHeader reads the `<blob> blob <size>` line that `git cat-file
// --batch` and --batch-check print for blob and returns the size.
func batchHeader(r interface{ ReadString(byte) (string, error) }, blob string) (int64, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return 0, fmt.Errorf("secret_patterns: read the header of blob %s: %w", blob, err)
	}
	f := strings.Fields(line)
	if len(f) != 3 || f[0] != blob || f[1] != "blob" {
		return 0, fmt.Errorf("secret_patterns: blob %s: git cat-file printed %q", blob, strings.TrimSpace(line))
	}
	size, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("secret_patterns: size of blob %s: %w", blob, err)
	}
	return size, nil
}

// scanUTF16Blob scans a blob that git calls binary when it is UTF-16 text.
func (r *SecretPatternsRule) scanUTF16Blob(name string, data []byte, oci *ociProfileSink, slot int) archiveResult {
	content, ok := secrets.DecodeUTF16(data)
	if !ok {
		return archiveResult{}
	}
	oci.scan(slot, content)
	return archiveResult{findings: r.scanText(name, content)}
}

// scanArchiveBlob scans a blob committed at an archive path. The patches
// leave out every archive path, so a text file at one that does not open as
// a zip file is scanned as text here. A jar with a launch script in front
// can pass git's text test and still opens as a zip file.
func (r *SecretPatternsRule) scanArchiveBlob(name string, data []byte, oci *ociProfileSink, slot int) archiveResult {
	if !secrets.LooksBinary(data) && !secrets.OpensAsArchive(data) {
		content := string(data)
		oci.scan(slot, content)
		return archiveResult{findings: r.scanText(name, content)}
	}
	return r.scanArchive(name, data, oci, slot)
}

// scanArchive scans each file in one zip archive under the path
// archive!file. An archive that cannot be opened is reported, not failed:
// a corrupt or truncated archive in the history stays there.
func (r *SecretPatternsRule) scanArchive(name string, data []byte, oci *ociProfileSink, slot int) archiveResult {
	if n := r.tooLarge(name, int64(len(data))); n != nil {
		return archiveResult{notice: n}
	}
	// The history holds only the pointer of an archive that Git LFS stores,
	// so there is nothing to open.
	if secrets.IsLFSPointer(data) {
		return archiveResult{}
	}
	var res archiveResult
	limit := r.limit().zip
	unread, err := secrets.WalkArchive(name, data, limit, func(file, content string) {
		res.findings = append(res.findings, r.ScanFile(name+secrets.ArchiveSeparator+file, content)...)
		oci.scan(slot, content)
	})
	if err != nil {
		return archiveResult{notice: r.archiveUnscannedNotice(name, "archive not scanned: "+err.Error(),
			"the files in it were not checked for secrets")}
	}
	res.opened = true
	if unread > 0 {
		res.notice = r.archiveInfoNotice(name, fmt.Sprintf("archive partly scanned: %d file(s) in it could not be read", unread),
			fmt.Sprintf("a file larger than %d MiB once decompressed, a file past the first %d MiB that the archive decompresses to, a file compressed with a method other than store or deflate, a corrupt file, or an archive nested more than %d deep is not checked for secrets", mib(limit.EntryBytes), mib(limit.TotalBytes), secrets.MaxArchiveDepth))
	}
	return res
}

// tooLarge returns the notice for an archive over the size limit, or nil.
func (r *SecretPatternsRule) tooLarge(name string, size int64) *policy.Violation {
	if limit := r.limit().bytes; size > limit {
		return r.archiveUnscannedNotice(name, fmt.Sprintf("archive not scanned: %d MiB, more than the limit of %d MiB", mib(size), mib(limit)),
			"the files in it were not checked for secrets")
	}
	return nil
}

func (r *SecretPatternsRule) archiveUnscannedNotice(name, msg, hint string) *policy.Violation {
	return &policy.Violation{RuleID: r.Name(), Severity: policy.SeverityWarn, File: name, Message: msg, Hint: hint}
}

func (r *SecretPatternsRule) archiveInfoNotice(name, msg, hint string) *policy.Violation {
	return &policy.Violation{RuleID: r.Name(), Severity: policy.SeverityInfo, File: name, Message: msg, Hint: hint}
}

// mib rounds up, so a size over a limit never prints as equal to it.
func mib(n int64) int64 { return (n + 1<<20 - 1) >> 20 }

func (r *SecretPatternsRule) scannerLabel() string {
	if r.ScannerLabel != nil {
		return r.ScannerLabel()
	}
	return fmt.Sprintf("%d built-in patterns", len(secrets.BuiltinPatterns))
}

func (r *SecretPatternsRule) embeddedNotice(in policy.Input) policy.Violation {
	return policy.Violation{
		RuleID:   r.Name(),
		Severity: policy.SeverityInfo,
		Message:  "scanned " + scopeLabel(in) + " with " + r.scannerLabel(),
		Hint:     "gitleaks runs instead when .gitleaks.toml or .gitleaksignore is present",
	}
}

func (r *SecretPatternsRule) builtinNotice(in policy.Input, gitleaksConfigPresent bool) policy.Violation {
	msg := "gitleaks not installed; scanned " + scopeLabel(in) + " with " + r.scannerLabel()
	hint := "brew install gitleaks for the latest rules and .gitleaks.toml support  (gk doctor will confirm)"
	if gitleaksConfigPresent {
		msg = "gitleaks not installed; repo .gitleaks.toml/.gitleaksignore (or GITLEAKS_CONFIG*) were not applied — scanned " + scopeLabel(in) + " with " + r.scannerLabel()
		hint = "install gitleaks so guard honors the repo gitleaks config  (gk doctor will confirm)"
	}
	return policy.Violation{
		RuleID:   r.Name(),
		Severity: policy.SeverityInfo,
		Message:  msg,
		Hint:     hint,
	}
}

// convertFindings maps gitleaks findings into policy.Violations. Exported
// within the package so unit tests can verify the mapping without spawning
// gitleaks. reveal puts each matched value on its violation; gitleaks reports
// the values only when it ran without --redact.
func convertFindings(findings []scan.GitleaksFinding, reveal bool) []policy.Violation {
	out := make([]policy.Violation, 0, len(findings))
	for _, f := range findings {
		msg := f.Description
		if msg == "" {
			msg = "secret matched rule " + f.RuleID
		}
		out = append(out, policy.Violation{
			RuleID:   "secret_patterns",
			Severity: policy.SeverityError,
			File:     f.File,
			Line:     f.StartLine,
			Commit:   f.Commit,
			Message:  fmt.Sprintf("%s (%s)", msg, f.RuleID),
			Hint:     secretFindingHint,
			Secret:   revealed(reveal, f.Secret),
		})
	}
	return out
}

func revealed(reveal bool, v string) secrets.Secret {
	if !reveal {
		return secrets.Secret{}
	}
	return secrets.NewSecret(v)
}
