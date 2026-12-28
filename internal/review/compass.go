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

// BuildCompass constructs the Direction & Critical-Path guard from the goal,
// repo-root .lavagna.json, and deterministic risk reasons on the touched files.
func BuildCompass(repoRoot, goal string, files []DiffFile) Compass {
	c := Compass{
		Goal:  strings.TrimSpace(goal),
		Scope: "focused",
	}

	var cfg ProjectConfig
	if repoRoot != "" {
		if loaded, ok := loadProjectConfig(filepath.Join(repoRoot, ".lavagna.json")); ok {
			cfg = loaded
			c.ConfigPresent = true
			c.Direction = strings.TrimSpace(cfg.Direction)
			c.Invariants = cfg.Invariants
			c.Avoid = cfg.Avoid
			c.CriticalPaths = cfg.CriticalPaths
			c.Source = ".lavagna.json"
		}
	}

	areas := map[string]bool{}
	for i := range files {
		f := &files[i]
		f.Risks = classifyPath(f.Path, cfg.CriticalPaths)
		f.Critical = len(f.Risks) > 0

		c.TotalFiles++
		c.TotalAdds += f.Adds
		c.TotalDels += f.Dels
		if f.Critical {
			c.CriticalFiles++
		}
		areas[moduleArea(f.Path)] = true
	}
	c.Areas = len(areas)

	if c.Areas >= 5 || c.TotalFiles >= 12 {
		c.Scope = "wide"
	}
	if c.CriticalFiles > 0 {
		c.Scope = "critical"
	}
	return c
}

func loadProjectConfig(p string) (ProjectConfig, bool) {
	f, err := os.Open(p)
	if err != nil {
		return ProjectConfig{}, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (128<<10)+1))
	if err != nil || len(b) > 128<<10 {
		return ProjectConfig{}, false
	}
	var cfg ProjectConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return ProjectConfig{}, false
	}
	return cfg, true
}

// classifyPath returns why a file sits on a critical path; none means it does not.
// Built-in heuristics other than dependency manifests skip test files, and so
// do configured globs unless the glob itself names tests.
func classifyPath(filePath string, configuredGlobs []string) []Risk {
	clean := path.Clean(filepath.ToSlash(filePath))
	lower := strings.ToLower(clean)
	base := path.Base(lower)
	isTest := strings.HasSuffix(base, "_test.go") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		strings.HasPrefix(lower, "tests/") ||
		strings.HasPrefix(lower, "test/")

	var risks []Risk
	for _, pat := range configuredGlobs {
		if isTest && !globNamesTests(pat) {
			continue
		}
		if matchGlob(pat, clean) {
			risks = append(risks, Risk{Tag: "critical-path", Why: strings.TrimSpace(pat)})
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

// matchGlob matches repo-relative slash paths against simple globs including ** and trailing /.
func matchGlob(pattern, target string) bool {
	pattern = strings.TrimSpace(filepath.ToSlash(pattern))
	if pattern == "" {
		return false
	}
	if strings.HasSuffix(pattern, "/") {
		return strings.HasPrefix(target, pattern)
	}
	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "/**")
		return target == prefix || strings.HasPrefix(target, prefix+"/")
	}
	if strings.Contains(pattern, "**") {
		parts := strings.Split(pattern, "**")
		if len(parts) == 2 {
			pre, suf := parts[0], parts[1]
			if strings.HasPrefix(target, pre) {
				rem := target[len(pre):]
				if suf == "" {
					return true
				}
				suf = strings.TrimPrefix(suf, "/")
				if suf == "" {
					return true
				}
				// Match suffix against target tail or basename
				if ok, _ := path.Match(suf, rem); ok {
					return true
				}
				if ok, _ := path.Match(suf, path.Base(rem)); ok {
					return true
				}
				return strings.HasSuffix(rem, "/"+suf) || rem == suf
			}
			return false
		}
	}
	if ok, _ := path.Match(pattern, target); ok {
		return true
	}
	if !strings.Contains(pattern, "/") {
		if ok, _ := path.Match(pattern, path.Base(target)); ok {
			return true
		}
	}
	return false
}

func moduleArea(p string) string {
	clean := path.Clean(filepath.ToSlash(p))
	parts := strings.Split(clean, "/")
	if len(parts) == 1 {
		return "(root)"
	}
	if len(parts) >= 2 && (parts[0] == "internal" || parts[0] == "pkg" || parts[0] == "cmd" || parts[0] == "src" || parts[0] == "packages" || parts[0] == "apps" || parts[0] == "docs") {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}
