package gitleaksrules

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/x-mesh/gk/internal/secrets"
)

// oldServicePassword is gk-service-password as v0.169.0 shipped it, before
// it named more services and skipped more placeholders. The bench reports
// the hits that only the new rule gives, and the hits it no longer gives.
const oldServicePassword = "(?i)\\b(?:[a-z0-9]{1,24}[_.-]){0,3}(?:db\\d{0,2}|database|datasource|postgres(?:ql)?|mysql|mariadb|mongo(?:db)?|oracle|mssql|jdbc|rabbitmq|amqp|mq|redis|ldap|smtp|e?mail|imap|s?ftp)[_.-]?(?:[a-z0-9]{1,24}[_.-]){0,2}(?:pass(?:word|wd)?|pwd)[\"']?[ \\t]{0,8}[=:][ \\t]{0,8}[\"']?([^\\s\"'`$<>{}()\\[\\];,%#][^\\s\"'`<>{}()\\[\\];,]{5,63})(?:[\"'`\\s;,]|$)"

// benchHit is one hit of a rule in the corpus, with its value masked.
type benchHit struct{ repo, file, line string }

// TestRuleBench measures the gk rules on real repositories: how often each
// rule reports, and a random sample of 50 hits per rule with the value
// masked, for a person to judge how many are credentials. It is a
// measurement, not a check: it runs only when GK_RULE_CORPUS lists
// directories (separated by the OS path list separator) that hold
// repositories up to three levels down, and it writes Markdown to
// GK_RULE_REPORT.
func TestRuleBench(t *testing.T) {
	corpus := os.Getenv("GK_RULE_CORPUS")
	if corpus == "" {
		t.Skip("set GK_RULE_CORPUS to measure the gk rules")
	}
	var repos []string
	for _, root := range filepath.SplitList(corpus) {
		repos = append(repos, findRepos(t, root)...)
	}
	rs := embeddedRuleset(t)
	type ruleEngine struct {
		id string
		e  *engine
	}
	var engines []ruleEngine
	for _, r := range gkRules {
		engines = append(engines, ruleEngine{r.ID, benchEngine(rs, r)})
	}
	old := jsonRule{
		ID: gkRules[0].ID, Regex: oldServicePassword, Keywords: []string{"pass", "pwd"}, SecretGroup: 1,
		Allowlists: []jsonRuleAllow{{Regexes: []string{
			"(?i)^(?:password|passwd|changeme|change_?me|example|secret|sample|dummy|test|null|none|true|false|required|placeholder|x{3,}|\\*{3,})$",
			"^/",
		}}},
	}
	oldEngine := benchEngine(rs, old)

	hits := map[string][]benchHit{}
	files := 0
	for _, repo := range repos {
		out, err := exec.Command("git", "-C", repo, "ls-files", "-z").Output()
		if err != nil {
			continue
		}
		for _, rel := range strings.Split(string(out), "\x00") {
			data, err := os.ReadFile(filepath.Join(repo, rel))
			if rel == "" || err != nil || len(data) > 256<<10 || secrets.LooksBinary(data) || get().pathSkipped(rel) {
				continue
			}
			files++
			content := string(data)
			lines := strings.Split(content, "\n")
			oldLines := map[int]secrets.Finding{}
			for _, f := range oldEngine.scanFiles([]fileDiff{wholeFile(rel, content)}) {
				oldLines[f.FileLine] = f
			}
			for _, re := range engines {
				found := re.e.scanFiles([]fileDiff{wholeFile(rel, content)})
				if re.id == old.ID {
					newLines := map[int]bool{}
					for _, f := range found {
						newLines[f.FileLine] = true
					}
					for line, f := range oldLines {
						if !newLines[line] {
							hits[old.ID+" (no longer reported)"] = append(hits[old.ID+" (no longer reported)"], benchHit{filepath.Base(repo), rel, maskedBenchLine(lines, f)})
						}
					}
				}
				for _, f := range found {
					id := re.id
					if _, ok := oldLines[f.FileLine]; id == old.ID && ok {
						continue
					}
					if id == old.ID {
						id += " (new services)"
					}
					hits[id] = append(hits[id], benchHit{filepath.Base(repo), rel, maskedBenchLine(lines, f)})
				}
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# gk rule bench\n\n%d repositories, %d text files.\n", len(repos), files)
	ids := make([]string, 0, len(hits))
	for id := range hits {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	rng := rand.New(rand.NewPCG(1, 2))
	for _, id := range ids {
		hs := hits[id]
		perRepo := map[string]int{}
		for _, h := range hs {
			perRepo[h.repo]++
		}
		fmt.Fprintf(&b, "\n## %s\n\n%d hits in %d repositories.\n\n", id, len(hs), len(perRepo))
		sample := slices.Clone(hs)
		rng.Shuffle(len(sample), func(i, j int) { sample[i], sample[j] = sample[j], sample[i] })
		sample = sample[:min(50, len(sample))]
		slices.SortFunc(sample, func(x, y benchHit) int { return cmp.Or(cmp.Compare(x.repo, y.repo), cmp.Compare(x.file, y.file)) })
		for i, h := range sample {
			fmt.Fprintf(&b, "%d. %s/%s: `%s`\n", i+1, h.repo, h.file, h.line)
		}
	}
	t.Logf("%d repositories, %d files", len(repos), files)
	if path := os.Getenv("GK_RULE_REPORT"); path != "" {
		// The samples keep the first characters of the secrets they found.
		if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func embeddedRuleset(t *testing.T) ruleset {
	t.Helper()
	var rs ruleset
	if err := json.Unmarshal(rulesJSON, &rs); err != nil {
		t.Fatal(err)
	}
	return rs
}

// benchEngine is an engine of the one rule r with the gitleaks global
// allowlist, which flattens YAML key paths as the gk rules do.
func benchEngine(rs ruleset, r jsonRule) *engine {
	rs.Rules = []jsonRule{r}
	e := compile(rs)
	e.gkRules = 1
	return e
}

func findRepos(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		depth := strings.Count(strings.TrimPrefix(p, root), string(filepath.Separator))
		if d.IsDir() && d.Name() == ".git" {
			out = append(out, filepath.Dir(p))
			return filepath.SkipDir
		}
		if d.IsDir() && (depth > 3 || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		return nil
	})
	return out
}

// maskedBenchLine is the line of f, cut to 160 characters around the value,
// with the value replaced by its first two characters, its length, and the
// kinds of characters it holds.
func maskedBenchLine(lines []string, f secrets.Finding) string {
	if f.FileLine < 1 || f.FileLine > len(lines) {
		return "?"
	}
	line := strings.TrimSpace(lines[f.FileLine-1])
	v := f.Secret.Reveal()
	var kinds bytes.Buffer
	for _, k := range []struct {
		name string
		is   func(rune) bool
	}{{"a", unicode.IsLower}, {"A", unicode.IsUpper}, {"1", unicode.IsDigit}, {"!", func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }}} {
		if strings.ContainsFunc(v, k.is) {
			kinds.WriteString(k.name)
		}
	}
	shown := v
	if len(shown) > 2 {
		shown = shown[:2]
	}
	mask := fmt.Sprintf("«%s…%d %s»", shown, len(v), kinds.String())
	if i := strings.Index(line, v); i >= 0 && v != "" {
		start := max(0, i-80)
		end := min(len(line), i+len(v)+60)
		line = line[start:i] + mask + line[i+len(v):end]
	} else {
		line = mask
	}
	return strings.ReplaceAll(line, "`", "'")
}
