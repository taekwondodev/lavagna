package review

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var dependencyFiles = map[string]bool{
	"go.mod":            true,
	"go.sum":            true,
	"package.json":      true,
	"package-lock.json": true,
	"pnpm-lock.yaml":    true,
	"yarn.lock":         true,
	"cargo.toml":        true,
	"cargo.lock":        true,
	"pyproject.toml":    true,
	"uv.lock":           true,
	"poetry.lock":       true,
	"gemfile":           true,
	"gemfile.lock":      true,
	"requirements.txt":  true,
}

// AnnotateCriticalPaths marks each touched file with deterministic risk reasons
// from optional docs/agents/review-rules.json critical_paths and built-in heuristics.
func AnnotateCriticalPaths(repoRoot string, files []DiffFile) {
	if len(files) == 0 {
		return
	}
	var configured []compiledGlob
	if repoRoot != "" {
		configured = compileCriticalGlobs(loadCriticalPathGlobs(filepath.Join(repoRoot, "docs", "agents", "review-rules.json")))
	}
	for i := range files {
		f := &files[i]
		f.Risks = classifyPath(f.Path, configured)
		f.Critical = len(f.Risks) > 0
	}
}

func loadCriticalPathGlobs(p string) []string {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (128<<10)+1))
	if err != nil || len(b) > 128<<10 {
		return nil
	}
	var rules struct {
		CriticalPaths []string `json:"critical_paths"`
	}
	if err := json.Unmarshal(b, &rules); err != nil {
		return nil
	}
	return rules.CriticalPaths
}

// classifyPath returns why a file sits on a critical path; none means it does not.
// Built-in heuristics other than dependency manifests skip test files, and so
// do configured globs unless the glob itself names tests.
func classifyPath(filePath string, configured []compiledGlob) []Risk {
	clean := normalizeRelPath(filePath)
	lower := strings.ToLower(clean)
	base := path.Base(lower)
	isTest := strings.HasSuffix(base, "_test.go") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		strings.HasPrefix(lower, "tests/") ||
		strings.HasPrefix(lower, "test/")

	var risks []Risk
	for i := range configured {
		g := &configured[i]
		if isTest && !g.namesTests {
			continue
		}
		if g.match(clean) {
			risks = append(risks, Risk{Tag: "critical-path", Why: g.why})
			break
		}
	}

	if dependencyFiles[base] || strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt") {
		risks = append(risks, Risk{Tag: "dependency", Why: "manifest"})
	}

	if isTest {
		return risks
	}
	if base == "security.md" {
		risks = append(risks, Risk{Tag: "security", Why: "security policy"})
	} else if sub := firstContained(lower, "auth", "security", "crypto", "token", "perm", "policy", "sandbox", "gate"); sub != "" {
		risks = append(risks, Risk{Tag: "security", Why: inPath(sub)})
	}
	if strings.HasSuffix(base, ".sql") {
		risks = append(risks, Risk{Tag: "persistence", Why: "SQL file"})
	} else if sub := firstContained(lower, "schema", "migrat", "persist", "storage", "store/"); sub != "" {
		risks = append(risks, Risk{Tag: "persistence", Why: inPath(sub)})
	}
	if why := contractReason(clean, lower, base); why != "" {
		risks = append(risks, Risk{Tag: "contract", Why: why})
	}
	return risks
}

func normalizeRelPath(p string) string {
	clean := path.Clean(filepath.ToSlash(strings.TrimSpace(p)))
	for strings.HasPrefix(clean, "./") {
		clean = clean[2:]
	}
	return clean
}

func contractReason(clean, lower, base string) string {
	switch {
	case clean == "main.go" || clean == "Makefile":
		return "entry point"
	case strings.HasPrefix(lower, ".github/workflows/"):
		return "CI workflow"
	case strings.Contains(base, "openapi") || strings.Contains(base, "swagger"):
		return "API spec"
	}
	for _, dir := range []string{"cmd/", "api/", "proto/"} {
		if strings.HasPrefix(lower, dir) {
			return "under " + dir
		}
	}
	return ""
}

// globNamesTests reports whether a configured glob deliberately targets test files.
func globNamesTests(pattern string) bool {
	lower := strings.ToLower(filepath.ToSlash(pattern))
	if strings.Contains(lower, "_test") || strings.Contains(lower, ".test.") || strings.Contains(lower, ".spec.") {
		return true
	}
	for _, seg := range strings.Split(lower, "/") {
		if seg == "test" || seg == "tests" || seg == "__tests__" {
			return true
		}
	}
	return false
}

func inPath(sub string) string {
	return "path has \"" + strings.TrimSuffix(sub, "/") + "\""
}

func firstContained(s string, subs ...string) string {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return sub
		}
	}
	return ""
}

type compiledGlob struct {
	why          string
	pattern      string
	prefix       string
	suffix       string
	namesTests   bool
	isDir        bool
	isTree       bool
	isDoubleStar bool
	hasSlash     bool
}

func compileCriticalGlobs(raw []string) []compiledGlob {
	if len(raw) == 0 {
		return nil
	}
	out := make([]compiledGlob, 0, len(raw))
	for _, pat := range raw {
		why := strings.TrimSpace(pat)
		p := strings.TrimSpace(filepath.ToSlash(pat))
		for strings.HasPrefix(p, "./") {
			p = p[2:]
		}
		if p == "" {
			continue
		}
		g := compiledGlob{
			why:        why,
			pattern:    p,
			namesTests: globNamesTests(pat),
			hasSlash:   strings.Contains(p, "/"),
		}
		switch {
		case strings.HasSuffix(p, "/"):
			g.isDir = true
		case strings.HasSuffix(p, "/**"):
			g.isTree = true
			g.prefix = strings.TrimSuffix(p, "/**")
		case strings.Contains(p, "**"):
			parts := strings.Split(p, "**")
			if len(parts) == 2 {
				g.isDoubleStar = true
				g.prefix = parts[0]
				g.suffix = strings.TrimPrefix(parts[1], "/")
			}
		}
		out = append(out, g)
	}
	return out
}

// match matches repo-relative slash paths against a pre-normalized glob.
func (g *compiledGlob) match(target string) bool {
	if g.isDir {
		return strings.HasPrefix(target, g.pattern)
	}
	if g.isTree {
		return target == g.prefix || strings.HasPrefix(target, g.prefix+"/")
	}
	if g.isDoubleStar {
		if !strings.HasPrefix(target, g.prefix) {
			return false
		}
		rem := target[len(g.prefix):]
		if g.suffix == "" {
			return true
		}
		if ok, _ := path.Match(g.suffix, rem); ok {
			return true
		}
		if ok, _ := path.Match(g.suffix, path.Base(rem)); ok {
			return true
		}
		return strings.HasSuffix(rem, "/"+g.suffix) || rem == g.suffix
	}
	if ok, _ := path.Match(g.pattern, target); ok {
		return true
	}
	if !g.hasSlash {
		if ok, _ := path.Match(g.pattern, path.Base(target)); ok {
			return true
		}
	}
	return false
}
