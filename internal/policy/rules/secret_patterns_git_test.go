package rules

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/policy"
	"github.com/x-mesh/gk/internal/scan"
	"github.com/x-mesh/gk/internal/secrets"
	"github.com/x-mesh/gk/internal/secrets/gitleaksrules"
	"github.com/x-mesh/gk/internal/testutil"
)

// Each patch the scan reads leaves out the archives, in any case and
// directory, and keeps a text file in a directory with an archive's name.
// Git runs in a subdirectory, where a pathspec is relative to it unless it
// names the top.
func TestSecretPatternsRule_PatchesLeaveOutArchives(t *testing.T) {
	repo := testutil.NewRepo(t)
	writeArchives := func(n string) {
		for _, p := range []string{"lib/app.jar", "UPPER.JAR", "web/site.war", "a.ear", "dist/b.zip"} {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(repo.Dir, p)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo.Dir, p), []byte("PK\x00"+n), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeArchives("1")
	repo.WriteFile("conf.jar/app.yml", "kept: 1\n")
	repo.Commit("first")
	writeArchives("2")
	repo.WriteFile("conf.jar/app.yml", "kept: 2\n")
	repo.RunGit("add", "-A")

	for name, in := range map[string]policy.Input{
		"history": {History: true},
		"staged":  {Staged: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := builtinRule()
			var patches []string
			r.ScanDiff = func(d string) []secrets.Finding {
				patches = append(patches, d)
				return nil
			}
			in.Runner = &git.ExecRunner{Dir: filepath.Join(repo.Dir, "lib")}
			in.WorkDir = repo.Dir
			if _, err := r.Evaluate(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			all := strings.Join(patches, "\n")
			if !strings.Contains(all, "+++ b/conf.jar/app.yml") {
				t.Errorf("the text file is missing from the patches:\n%s", all)
			}
			for _, p := range []string{"app.jar", "UPPER.JAR", "site.war", "a.ear", "b.zip"} {
				if strings.Contains(all, p) {
					t.Errorf("the patches show %s:\n%s", p, all)
				}
			}
		})
	}
}

// A history patch is scanned a batch of whole files at a time. The findings
// and their order do not depend on the batch size, also with a line longer
// than the read buffer.
func TestSecretPatternsRule_PatchBatchesGiveTheSameFindings(t *testing.T) {
	repo := testutil.NewRepo(t)
	pw := "Zk" + "8q" + "Lm2x"
	for i := range 4 {
		repo.WriteFile(fmt.Sprintf("svc%d/.env", i), fmt.Sprintf("DB_PASS=%s%d\n", pw, i))
		repo.WriteFile(fmt.Sprintf("svc%d/notes.txt", i), "no secret here\n")
		repo.Commit(fmt.Sprintf("c%d", i))
	}
	repo.WriteFile("dist/app.js.map", strings.Repeat("x", 3<<19)+" REDIS_PASSWORD="+pw+"\n")
	repo.Commit("bundle")

	scan := func(batch int) []policy.Violation {
		r := NewSecretPatternsRule()
		r.runGitleaks = gitleaksMissing
		r.ScanDiff = gitleaksrules.ScanDiff
		r.ScanFile = gitleaksrules.ScanFile
		r.patchBatch = batch
		v, err := r.Evaluate(context.Background(), policy.Input{Runner: &git.ExecRunner{Dir: repo.Dir}, History: true})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	whole, batched := scan(1<<30), scan(1)
	if !slices.EqualFunc(whole, batched, func(a, b policy.Violation) bool {
		return a.File == b.File && a.Line == b.Line && a.Commit == b.Commit && a.Message == b.Message
	}) {
		t.Errorf("batched findings differ:\nwhole   %v\nbatched %v", whole, batched)
	}
	if n := len(whole) - 1; n != 5 {
		t.Errorf("%d findings, want 5: %v", n, whole)
	}
}

func TestSecretPatternsRule_HistoryFindingsCarryCommitSHA(t *testing.T) {
	repo := testutil.NewRepo(t)
	pat := "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	repo.WriteFile("seed.txt", "seed\n")
	repo.Commit("seed")
	repo.WriteFile("leak.env", "token = \""+pat+"\"\n")
	leakSHA := repo.Commit("add secret")
	repo.WriteFile("seed.txt", "seed\nmore\n")
	repo.Commit("fix: edit seed")
	repo.RunGit("rm", "leak.env")
	repo.Commit("fix: remove secret")
	repo.RunGit("tag", "v1", leakSHA)

	// The user's git config shapes the commit header of `git log`: a
	// decoration follows the SHA, and another pretty format drops the header.
	for name, cfg := range map[string][2]string{
		"default":  {},
		"decorate": {"log.decorate", "short"},
		"pretty":   {"format.pretty", "oneline"},
	} {
		t.Run(name, func(t *testing.T) {
			if cfg[0] != "" {
				repo.RunGit("config", cfg[0], cfg[1])
				t.Cleanup(func() { repo.RunGit("config", "--unset", cfg[0]) })
			}
			r := NewSecretPatternsRule()
			r.runGitleaks = gitleaksMissing
			r.ScanDiff = gitleaksrules.ScanDiff
			r.ScanFile = gitleaksrules.ScanFile
			v, err := r.Evaluate(context.Background(), policy.Input{Runner: &git.ExecRunner{Dir: repo.Dir}, History: true})
			if err != nil {
				t.Fatal(err)
			}
			var violations []policy.Violation
			for _, x := range v {
				if x.Severity == policy.SeverityError {
					violations = append(violations, x)
				}
			}
			if len(violations) != 1 {
				t.Fatalf("want 1 error finding, got %d: %+v", len(violations), violations)
			}
			if violations[0].File != "leak.env" {
				t.Fatalf("file = %q, want leak.env", violations[0].File)
			}
			if violations[0].Commit != leakSHA {
				t.Fatalf("Commit = %q, want %q", violations[0].Commit, leakSHA)
			}
		})
	}
}

// failAfterRunner prints part of a patch and then fails, as git does when
// it dies in the middle of a history.
type failAfterRunner struct{}

func (failAfterRunner) Run(context.Context, ...string) ([]byte, []byte, error) {
	return nil, nil, errors.New("unexpected Run")
}

func (failAfterRunner) Stream(_ context.Context, _ io.Reader, w io.Writer, _ ...string) error {
	_, _ = io.WriteString(w, "diff --git a/x b/x\n+++ b/x\n@@ -0,0 +1 @@\n+line\n")
	return errors.New("exit 128")
}

func TestSecretPatternsRule_PatchStreamFailureFailsTheScan(t *testing.T) {
	r := builtinRule(secrets.Finding{Kind: "k", File: "x", FileLine: 1})
	res, err := r.scanPatch(context.Background(), failAfterRunner{}, nil, 0, 1, []string{"log", "-p"})
	if found := res.findings; err == nil || !strings.Contains(err.Error(), "exit 128") || found != nil {
		t.Errorf("scanPatch = %v, %v; want no findings and the git error", found, err)
	}
}

// Merge commits hide their patches from a plain `git log -p`. The history
// scan must still see secrets that appear only in conflict resolution.
func TestSecretPatternsRule_HistoryMergeConflictResolutionSecret(t *testing.T) {
	repo := testutil.NewRepo(t)
	const secret = "DB_PASS=Zk8qLm2xMergeOnly"
	repo.WriteFile("config/app.env", "token: safe\n")
	repo.Commit("base")
	repo.RunGit("branch", "side")
	repo.RunGit("checkout", "side")
	repo.WriteFile("config/app.env", "token: side\n")
	repo.Commit("side change")
	repo.RunGit("checkout", "main")
	repo.WriteFile("config/app.env", "token: main\n")
	repo.Commit("main change")
	if out, err := repo.TryGit("merge", "side", "--no-edit"); err == nil {
		t.Fatalf("merge unexpectedly clean: %s", out)
	}
	repo.WriteFile("config/app.env", "token: merged\n"+secret+"\n")
	repo.RunGit("add", "config/app.env")
	repo.Commit("merge resolution")

	mergeSha := strings.TrimSpace(repo.RunGit("rev-parse", "HEAD"))
	plain := repo.RunGit("log", "-p", "-U0", "-1", mergeSha)
	if strings.Contains(plain, secret) {
		t.Fatalf("git already shows the secret without merge flags; cannot test the gap:\n%s", plain)
	}

	r := NewSecretPatternsRule()
	r.runGitleaks = gitleaksMissing
	r.ScanDiff = gitleaksrules.ScanDiff
	r.ScanFile = gitleaksrules.ScanFile
	v, err := r.Evaluate(context.Background(), policy.Input{Runner: &git.ExecRunner{Dir: repo.Dir}, History: true})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, x := range v {
		if x.Severity == policy.SeverityError && strings.Contains(x.Message, "gk-service-password") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("want password from merge resolution; violations=%v", v)
	}
}

// embeddedRule is the rule as `gk guard check` builds it, with the gitleaks
// binary replaced by run.
func embeddedRule(run func(context.Context, scan.GitleaksOptions) ([]scan.GitleaksFinding, error)) *SecretPatternsRule {
	r := NewSecretPatternsRule()
	r.runGitleaks = run
	r.ScanDiff, r.ScanFile = gitleaksrules.ScanDiff, gitleaksrules.ScanFile
	r.ScanDiffGK, r.ScanFileGK = gitleaksrules.ScanDiffGK, gitleaksrules.ScanFileGK
	r.ScanDiffBlobs, r.ScanDiffGKBlobs = gitleaksrules.ScanDiffWithBlobs, gitleaksrules.ScanDiffGKWithBlobs
	r.SkipPath = gitleaksrules.PathSkipped
	r.ScannerLabel = func() string { return "the embedded ruleset" }
	return r
}

func errorFiles(v []policy.Violation) []string {
	var out []string
	for _, x := range v {
		if x.Severity == policy.SeverityError {
			out = append(out, x.File)
		}
	}
	slices.Sort(out)
	return out
}

// A .gitleaksignore makes gitleaks run, and gitleaks has no gk rule and does
// not open archives. The findings of both must still be reported, in every
// scope, and a fingerprint in .gitleaksignore must drop a gk finding as it
// drops a gitleaks one.
func TestSecretPatternsRule_GitleaksConfigKeepsTheGKFindings(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("README.md", "seed\n")
	repo.Commit("seed")
	pat := "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	repo.WriteFile("app.env", "DB_PASS="+"Summer"+"2026aa\n")
	repo.WriteFile("control.txt", "token: "+pat+"\n")
	repo.WriteFile("app.jar", makeZip(t, "application.properties", "gh="+pat+"\n"))
	repo.WriteFile(".gitleaksignore", "# empty\n")
	repo.RunGit("add", "-A")

	gitleaks := func(context.Context, scan.GitleaksOptions) ([]scan.GitleaksFinding, error) {
		return []scan.GitleaksFinding{{RuleID: "github-pat", File: "control.txt", StartLine: 1}}, nil
	}
	scopes := map[string]policy.Input{"staged": {Staged: true}, "tracked": {}, "history": {History: true}}
	evaluate := func(t *testing.T, in policy.Input) []policy.Violation {
		t.Helper()
		in.Runner, in.WorkDir = &git.ExecRunner{Dir: repo.Dir}, repo.Dir
		v, err := embeddedRule(gitleaks).Evaluate(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	want := []string{"app.env", "app.jar!application.properties", "control.txt"}
	for _, name := range []string{"staged", "tracked", "history"} {
		if name == "tracked" {
			repo.Commit("add files")
		}
		t.Run(name, func(t *testing.T) {
			v := evaluate(t, scopes[name])
			if got := errorFiles(v); !slices.Equal(got, want) {
				t.Errorf("findings in %v, want %v", got, want)
			}
			notice := false
			for _, x := range v {
				notice = notice || x.Severity == policy.SeverityInfo && strings.Contains(x.Message, "gitleaks ran because of the repo gitleaks config")
			}
			if !notice {
				t.Errorf("no notice of the scan beside gitleaks: %+v", v)
			}
		})
	}

	head := strings.TrimSpace(repo.RunGit("rev-parse", "HEAD"))
	// A file in an archive is read from its blob, so in the history it has no
	// commit and only the file:rule:line form matches it.
	repo.WriteFile(".gitleaksignore", head+":app.env:gk-service-password:1\n"+
		"app.jar!application.properties:github-pat:1\n")
	repo.Commit("ignore")
	t.Run("fingerprints", func(t *testing.T) {
		if got := errorFiles(evaluate(t, policy.Input{})); !slices.Equal(got, []string{"app.env", "control.txt"}) {
			t.Errorf("tracked: findings in %v, want app.env and control.txt (a commit fingerprint does not match a file)", got)
		}
		if got := errorFiles(evaluate(t, policy.Input{History: true})); !slices.Equal(got, []string{"control.txt"}) {
			t.Errorf("history: findings in %v, want only control.txt", got)
		}
	})
}

// failCatFile runs git, except that a cat-file process fails.
type failCatFile struct{ *git.ExecRunner }

func (f failCatFile) Stream(ctx context.Context, stdin io.Reader, w io.Writer, args ...string) error {
	if len(args) > 0 && args[0] == "cat-file" {
		return errors.New("exit 128")
	}
	return f.ExecRunner.Stream(ctx, stdin, w, args...)
}

// failCatFileBlob runs git, except that the read of a blob's content fails:
// cat-file --batch-check still finds the blob.
type failCatFileBlob struct{ *git.ExecRunner }

func (f failCatFileBlob) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	if len(args) > 1 && args[0] == "cat-file" && args[1] == "blob" {
		return nil, nil, errors.New("exit 128")
	}
	return f.ExecRunner.Run(ctx, args...)
}

// A password added under an existing spring.datasource block names its
// service only in the parent keys above the hunk. The staged and history
// scans read the post-image to find them, as the scan of the tracked files
// does.
func TestSecretPatternsRule_YAMLParentsAboveTheHunk(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("application.yml", "spring:\n  datasource:\n    url: jdbc:mysql://db:3306/app\n    username: app\n")
	repo.Commit("seed")
	repo.WriteFile("application.yml", "spring:\n  datasource:\n    url: jdbc:mysql://db:3306/app\n    username: app\n    password: "+"Zk8q"+"Lm2xR7\n")
	repo.RunGit("add", "-A")

	evaluate := func(t *testing.T, runner git.Runner, in policy.Input) ([]policy.Violation, error) {
		t.Helper()
		in.Runner, in.WorkDir = runner, repo.Dir
		return embeddedRule(gitleaksMissing).Evaluate(context.Background(), in)
	}
	exec := &git.ExecRunner{Dir: repo.Dir}
	t.Run("staged", func(t *testing.T) {
		v, err := evaluate(t, exec, policy.Input{Staged: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := errorFiles(v); !slices.Equal(got, []string{"application.yml"}) {
			t.Errorf("findings in %v, want application.yml", got)
		}
	})
	t.Run("cat-file fails", func(t *testing.T) {
		if _, err := evaluate(t, failCatFile{exec}, policy.Input{Staged: true}); err == nil || !strings.Contains(err.Error(), "exit 128") {
			t.Errorf("err = %v, want the cat-file error", err)
		}
	})
	t.Run("the read of the blob fails", func(t *testing.T) {
		if _, err := evaluate(t, failCatFileBlob{exec}, policy.Input{Staged: true}); err == nil || !strings.Contains(err.Error(), "read blob") {
			t.Errorf("err = %v, want the error of the blob read", err)
		}
	})
	repo.Commit("add password")
	t.Run("history", func(t *testing.T) {
		v, err := evaluate(t, exec, policy.Input{History: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := errorFiles(v); !slices.Equal(got, []string{"application.yml"}) {
			t.Errorf("findings in %v, want application.yml", got)
		}
	})

	// A YAML file larger than BlobReaderMax is scanned by its hunk alone, and
	// a notice says so. The bare password key is still reported, by the rule
	// that needs no service name.
	var big strings.Builder
	big.WriteString("spring:\n  datasource:\n")
	for i := 0; big.Len() <= BlobReaderMax; i++ {
		fmt.Fprintf(&big, "    key%07d: value\n", i)
	}
	repo.WriteFile("big.yml", big.String())
	repo.Commit("big")
	repo.WriteFile("big.yml", big.String()+"    password: "+"Zk8q"+"Lm2xR7\n")
	repo.RunGit("add", "-A")
	t.Run("too large", func(t *testing.T) {
		v, err := evaluate(t, exec, policy.Input{Staged: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range v {
			if strings.Contains(x.Message, "gk-service-password") {
				t.Errorf("a finding needs the parent keys that were not read: %+v", x)
			}
		}
		notice := false
		for _, x := range v {
			notice = notice || strings.HasPrefix(x.Message, "1 YAML file(s) scanned without the keys above")
		}
		if !notice {
			t.Errorf("no notice of the file read by its hunk alone: %+v", v)
		}
	})
}

// --all reaches only the newest stash entry. The history scan also reads
// the older ones from the stash reflog: a staged file, an untracked file
// kept with stash -u, and an unstaged edit of a tracked file, whose stash
// commit has three parents.
func TestSecretPatternsRule_HistoryScansEveryStashEntry(t *testing.T) {
	token := func(tail string) string { return "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0p" + tail }
	cases := map[string]struct {
		stash func(r *testutil.Repo)
		want  []string
	}{
		"no stash": {func(*testutil.Repo) {}, nil},
		"one stash": {func(r *testutil.Repo) {
			r.WriteFile("staged.txt", "token: "+token("aB1c")+"\n")
			r.RunGit("add", "staged.txt")
			r.RunGit("stash", "-q")
		}, []string{"staged.txt"}},
		"older of two": {func(r *testutil.Repo) {
			r.WriteFile("older.txt", "token: "+token("aB1c")+"\n")
			r.RunGit("add", "older.txt")
			r.RunGit("stash", "-q")
			r.WriteFile("newer.txt", "clean\n")
			r.RunGit("add", "newer.txt")
			r.RunGit("stash", "-q")
		}, []string{"older.txt"}},
		"older untracked of two": {func(r *testutil.Repo) {
			r.WriteFile("untracked.txt", "token: "+token("dE2f")+"\n")
			r.RunGit("stash", "-q", "-u")
			r.WriteFile("newer.txt", "clean\n")
			r.RunGit("add", "newer.txt")
			r.RunGit("stash", "-q")
		}, []string{"untracked.txt"}},
		"older unstaged edit": {func(r *testutil.Repo) {
			r.WriteFile("README.md", "seed\ntoken: "+token("jK4l")+"\n")
			r.RunGit("stash", "-q")
			r.WriteFile("newer.txt", "clean\n")
			r.RunGit("add", "newer.txt")
			r.RunGit("stash", "-q")
		}, []string{"README.md"}},
		"older unstaged edit with -u": {func(r *testutil.Repo) {
			r.WriteFile("README.md", "seed\ntoken: "+token("gH3i")+"\n")
			r.WriteFile("extra.txt", "x\n")
			r.RunGit("stash", "-q", "-u")
			r.WriteFile("newer.txt", "clean\n")
			r.RunGit("add", "newer.txt")
			r.RunGit("stash", "-q")
		}, []string{"README.md"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			repo := testutil.NewRepo(t)
			repo.WriteFile("README.md", "seed\n")
			repo.Commit("seed")
			c.stash(repo)
			v, err := embeddedRule(gitleaksMissing).Evaluate(context.Background(), policy.Input{Runner: &git.ExecRunner{Dir: repo.Dir}, WorkDir: repo.Dir, History: true})
			if err != nil {
				t.Fatal(err)
			}
			if got := errorFiles(v); !slices.Equal(got, c.want) {
				t.Errorf("findings in %v, want %v", got, c.want)
			}
		})
	}
}

// The default scan reads the untracked files that are not ignored: a new
// file is the one most often committed by mistake. Ignored files, a nested
// repository, and the scan's working directory do not change that.
func TestSecretPatternsRule_DefaultScansUntrackedFiles(t *testing.T) {
	repo := testutil.NewRepo(t)
	pat := "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	repo.WriteFile(".gitignore", "ignored.txt\n")
	repo.WriteFile("README.md", "seed\n")
	repo.Commit("seed")
	repo.WriteFile("new.txt", "token: "+pat+"\n")
	repo.WriteFile("dir/sub/new.env", "token: "+pat+"\n")
	repo.WriteFile("ignored.txt", "token: "+pat+"\n")
	repo.WriteFile("excluded.txt", "token: "+pat+"\n")
	repo.WriteFile(".git/info/exclude", "excluded.txt\n")
	nested := filepath.Join(repo.Dir, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	repo.WriteFile("nested/inner.txt", "token: "+pat+"\n")
	gitInit := git.ExecRunner{Dir: nested}
	if _, _, err := gitInit.Run(context.Background(), "init", "-q"); err != nil {
		t.Fatal(err)
	}

	for _, dir := range []string{repo.Dir, filepath.Join(repo.Dir, "dir")} {
		v, err := embeddedRule(gitleaksMissing).Evaluate(context.Background(), policy.Input{Runner: &git.ExecRunner{Dir: dir}, WorkDir: repo.Dir})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := errorFiles(v), []string{"dir/sub/new.env", "new.txt"}; !slices.Equal(got, want) {
			t.Errorf("from %s: findings in %v, want %v", dir, got, want)
		}
	}
}

// utf16LE encodes s as UTF-16LE with a byte order mark, as PowerShell and
// Windows editors save text.
func utf16LE(s string) string {
	out := []byte{0xFF, 0xFE}
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return string(out)
}

// Git calls a UTF-16 file binary, so the patch holds none of its text. Each
// scope reads it, at the top level and inside an archive. A binary file that
// is not UTF-16, and an image the ruleset skips by path, report nothing.
func TestSecretPatternsRule_UTF16TextIsScanned(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("README.md", "seed\n")
	repo.Commit("seed")
	pat := "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	repo.WriteFile("deploy.ps1", utf16LE("$token = '"+pat+"'\r\n"))
	repo.WriteFile("blob.bin", "\x00\x01token: "+pat+"\n")
	repo.WriteFile("logo.png", utf16LE("token: "+pat))
	repo.WriteFile("app.jar", makeZip(t, "conf/run.ps1", utf16LE("$t = '"+pat+"'\r\n")))
	repo.RunGit("add", "-A")

	want := []string{"app.jar!conf/run.ps1", "deploy.ps1"}
	evaluate := func(t *testing.T, in policy.Input) {
		t.Helper()
		in.Runner, in.WorkDir = &git.ExecRunner{Dir: repo.Dir}, repo.Dir
		v, err := embeddedRule(gitleaksMissing).Evaluate(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		if got := errorFiles(v); !slices.Equal(got, want) {
			t.Errorf("findings in %v, want %v", got, want)
		}
	}
	t.Run("staged", func(t *testing.T) { evaluate(t, policy.Input{Staged: true}) })
	repo.Commit("add files")
	t.Run("tracked", func(t *testing.T) { evaluate(t, policy.Input{}) })
	t.Run("history", func(t *testing.T) { evaluate(t, policy.Input{History: true}) })
}

func makeTarGz(t *testing.T, name, content string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// Each scope opens a gzip tar file, an Android package, and a war inside an
// ear, which the scan used to leave closed.
func TestSecretPatternsRule_MoreArchiveFormats(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("README.md", "seed\n")
	repo.Commit("seed")
	pat := "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	repo.WriteFile("dist/bundle.tar.gz", makeTarGz(t, "config/app.properties", "gh="+pat+"\n"))
	repo.WriteFile("app.apk", makeZip(t, "assets/app.properties", "gh="+pat+"\n"))
	repo.WriteFile("app.ear", makeZip(t, "web.war", makeZip(t, "WEB-INF/classes/app.properties", "gh="+pat+"\n")))
	repo.RunGit("add", "-A")

	want := []string{"app.apk!assets/app.properties", "app.ear!web.war!WEB-INF/classes/app.properties", "dist/bundle.tar.gz!config/app.properties"}
	evaluate := func(t *testing.T, in policy.Input) {
		t.Helper()
		in.Runner, in.WorkDir = &git.ExecRunner{Dir: repo.Dir}, repo.Dir
		v, err := embeddedRule(gitleaksMissing).Evaluate(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		if got := errorFiles(v); !slices.Equal(got, want) {
			t.Errorf("findings in %v, want %v", got, want)
		}
	}
	t.Run("staged", func(t *testing.T) { evaluate(t, policy.Input{Staged: true}) })
	repo.Commit("add archives")
	t.Run("tracked", func(t *testing.T) { evaluate(t, policy.Input{}) })
	t.Run("history", func(t *testing.T) { evaluate(t, policy.Input{History: true}) })
}

// secrets.disable_rules drops the findings of a rule in every path a scan
// takes, and a notice counts them. secrets.scan_beside_gitleaks: false
// leaves gitleaks alone.
func TestSecretPatternsRule_ConfigTurnsRulesOff(t *testing.T) {
	repo := testutil.NewRepo(t)
	pat := "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	repo.WriteFile("app.env", "DB_PASS="+"Summer"+"2026aa\n")
	repo.WriteFile("control.txt", "token: "+pat+"\n")
	repo.Commit("add")
	off := func(id string) bool { return id == "gk-service-password" || id == "github-pat" }
	count := func(v []policy.Violation) (files []string, notices int) {
		for _, x := range v {
			if strings.Contains(x.Message, "secrets.disable_rules") {
				notices++
			}
		}
		return errorFiles(v), notices
	}
	in := policy.Input{Runner: &git.ExecRunner{Dir: repo.Dir}, WorkDir: repo.Dir}

	t.Run("embedded scan", func(t *testing.T) {
		r := embeddedRule(gitleaksMissing)
		r.DisabledRule = off
		v, err := r.Evaluate(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		if files, notices := count(v); len(files) != 0 || notices != 1 {
			t.Errorf("findings in %v with %d notice(s), want none and one notice", files, notices)
		}
	})

	repo.WriteFile(".gitleaksignore", "# empty\n")
	repo.Commit("gitleaks config")
	gitleaks := func(context.Context, scan.GitleaksOptions) ([]scan.GitleaksFinding, error) {
		return []scan.GitleaksFinding{{RuleID: "github-pat", File: "control.txt", StartLine: 1}}, nil
	}
	t.Run("gitleaks and the scan beside it", func(t *testing.T) {
		r := embeddedRule(gitleaks)
		r.DisabledRule = off
		v, err := r.Evaluate(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		if files, notices := count(v); len(files) != 0 || notices != 2 {
			t.Errorf("findings in %v with %d notice(s), want none and one notice for each scan", files, notices)
		}
	})
	t.Run("no scan beside gitleaks", func(t *testing.T) {
		r := embeddedRule(gitleaks)
		r.NoScanBesideGitleaks = true
		v, err := r.Evaluate(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		if files := errorFiles(v); !slices.Equal(files, []string{"control.txt"}) {
			t.Errorf("findings in %v, want only the gitleaks one", files)
		}
		for _, x := range v {
			if strings.Contains(x.Message, "gk also scanned") {
				t.Errorf("notice of a scan that did not run: %q", x.Message)
			}
		}
	})
}

// secrets.skip_paths drops the findings in matching files, archives
// included, and the notice counts them with the rules turned off.
func TestSecretPatternsRule_ConfigSkipsPaths(t *testing.T) {
	repo := testutil.NewRepo(t)
	pat := "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	repo.WriteFile("vendor/lib.js", "token: "+pat+"\n")
	repo.WriteFile("vendor/app.jar", makeZip(t, "a.properties", "gh="+pat+"\n"))
	repo.WriteFile("app.env", "token: "+pat+"\n")
	repo.Commit("add")
	r := embeddedRule(gitleaksMissing)
	r.SkippedPath = func(p string) bool { return strings.HasPrefix(p, "vendor/") }
	v, err := r.Evaluate(context.Background(), policy.Input{Runner: &git.ExecRunner{Dir: repo.Dir}, WorkDir: repo.Dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := errorFiles(v); !slices.Equal(got, []string{"app.env"}) {
		t.Errorf("findings in %v, want only app.env", got)
	}
	notice := false
	for _, x := range v {
		notice = notice || strings.HasPrefix(x.Message, "2 finding(s) that secrets.disable_rules or secrets.skip_paths leave out")
	}
	if !notice {
		t.Errorf("no notice that counts the 2 skipped findings: %+v", v)
	}
}
