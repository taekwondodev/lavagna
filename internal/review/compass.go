package review

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taekwondodev/lavagna/internal/diagram"
)

var compassDocCandidates = []string{
	"CONTEXT.md",
	"ARCHITECTURE.md",
	"docs/ARCHITECTURE.md",
	"AGENTS.md",
	"CLAUDE.md",
	"README.md",
}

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

// BuildCompass constructs the Direction & Critical-Path guard from repo config,
// standard project docs, and deterministic signals on the touched files.
func BuildCompass(repoRoot, goal string, files []DiffFile, docPaths []string) Compass {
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
		c.CompassDocs = discoverCompassDocs(repoRoot)
		if c.Direction == "" && len(c.CompassDocs) > 0 {
			for _, d := range c.CompassDocs {
				if d.Summary != "" {
					c.Direction = d.Summary
					c.Source = d.Path
					break
				}
			}
		}
	}

	areaMap := map[string]*ModuleChurn{}
	signalSet := map[string]bool{}
	var signals []string
	addSignal := func(s string) {
		if !signalSet[s] {
			signalSet[s] = true
			signals = append(signals, s)
		}
	}

	for i := range files {
		f := &files[i]
		tags, critical := classifyPath(f.Path, cfg.CriticalPaths)
		f.RiskTags = tags
		f.Critical = critical

		c.TotalFiles++
		c.TotalAdds += f.Adds
		c.TotalDels += f.Dels
		if critical {
			c.CriticalFiles++
		}
		for _, tag := range tags {
			switch tag {
			case "critical-path":
				addSignal("Changes files listed as critical in .lavagna.json")
			case "dependency":
				addSignal("Changes dependencies or manifests")
			case "security":
				addSignal("Touches security or authentication code")
			case "persistence":
				addSignal("Touches stored data, schemas, or state")
			case "contract":
				addSignal("Touches entry points or public contracts")
			}
		}

		area := moduleArea(f.Path)
		mc := areaMap[area]
		if mc == nil {
			mc = &ModuleChurn{Area: area}
			areaMap[area] = mc
		}
		mc.Files++
		mc.Adds += f.Adds
		mc.Dels += f.Dels
		if critical {
			mc.CriticalCount++
		}
	}

	for _, dp := range docPaths {
		tags, critical := classifyPath(dp, cfg.CriticalPaths)
		if critical {
			addSignal("Document in a critical area: " + dp)
		}
		for _, tag := range tags {
			if tag == "security" {
				addSignal("Touches security or authentication code")
			}
		}
	}

	blast := make([]ModuleChurn, 0, len(areaMap))
	for _, mc := range areaMap {
		blast = append(blast, *mc)
	}
	slices.SortFunc(blast, func(a, b ModuleChurn) int {
		ca, cb := a.Adds+a.Dels, b.Adds+b.Dels
		if ca != cb {
			return cb - ca
		}
		return strings.Compare(a.Area, b.Area)
	})
	if len(blast) > 8 {
		rest := ModuleChurn{Area: "other"}
		for _, m := range blast[7:] {
			rest.Files += m.Files
			rest.Adds += m.Adds
			rest.Dels += m.Dels
			rest.CriticalCount += m.CriticalCount
		}
		blast = append(blast[:7], rest)
	}
	c.BlastRadius = blast

	if len(areaMap) >= 5 || c.TotalFiles >= 12 {
		addSignal("Wide change: " + itoa(len(areaMap)) + " areas, " + itoa(c.TotalFiles) + " files")
		c.Scope = "wide"
	}
	if c.CriticalFiles > 0 {
		c.Scope = "critical"
	}
	c.Signals = signals
	c.MapSVG = buildCompassMapSVG(c, files)
	return c
}

// buildCompassMapSVG synthesizes a deterministic SVG impact and critical-path map
// directly from local diff modules at zero LLM token cost.
func buildCompassMapSVG(c Compass, files []DiffFile) string {
	if len(c.BlastRadius) < 2 && c.CriticalFiles == 0 {
		return ""
	}
	f := loadDiagramFont()
	if f == nil {
		return ""
	}
	// Track whether every file in an area is newly added.
	allNew := map[string]bool{}
	seenArea := map[string]bool{}
	for _, df := range files {
		area := moduleArea(df.Path)
		if !seenArea[area] {
			seenArea[area] = true
			allNew[area] = df.Status == "A"
		} else if df.Status != "A" {
			allNew[area] = false
		}
	}

	rootLabel := fmt.Sprintf("Changes (%d files)", c.TotalFiles)
	if c.TotalFiles == 1 {
		rootLabel = "Changes (1 file)"
	}
	spec := diagram.FlowSpec{
		Title: "Impact map and critical areas",
		Nodes: []diagram.FlowNode{
			{Label: rootLabel, Tone: diagram.Neutral},
		},
	}
	var criticalMembers []int
	for _, m := range c.BlastRadius {
		tone := diagram.Neutral
		switch {
		case m.CriticalCount > 0:
			tone = diagram.Problem
		case allNew[m.Area]:
			tone = diagram.Change
		case m.Adds+m.Dels >= 150:
			tone = diagram.Risk
		}
		nodeIdx := len(spec.Nodes)
		spec.Nodes = append(spec.Nodes, diagram.FlowNode{
			Label: fmt.Sprintf("%s (%d)", m.Area, m.Files),
			Tone:  tone,
		})
		spec.Edges = append(spec.Edges, diagram.FlowEdge{
			From:  0,
			To:    nodeIdx,
			Label: fmt.Sprintf("+%d/-%d", m.Adds, m.Dels),
			Tone:  tone,
		})
		if m.CriticalCount > 0 {
			criticalMembers = append(criticalMembers, nodeIdx)
		}
	}
	if len(criticalMembers) > 0 {
		spec.Groups = append(spec.Groups, diagram.FlowGroup{
			Label:   "Critical areas",
			Tone:    diagram.Problem,
			Members: criticalMembers,
		})
	}
	return diagram.BuildFlow(spec).SVG(f)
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

func discoverCompassDocs(root string) []CompassDoc {
	var docs []CompassDoc
	for _, rel := range compassDocCandidates {
		p := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Stat(p)
		if err != nil || info.IsDir() || info.Size() > 256<<10 {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		docs = append(docs, CompassDoc{
			Path:    rel,
			Summary: firstProseLine(string(b)),
		})
	}
	return docs
}

func firstProseLine(md string) string {
	inFence := false
	for _, raw := range strings.Split(md, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "|") ||
			strings.HasPrefix(line, "---") || strings.HasPrefix(line, "<!--") || strings.HasPrefix(line, "- ") {
			continue
		}
		if runes := []rune(line); len(runes) > 180 {
			line = string(runes[:177]) + "…"
		}
		return line
	}
	return ""
}

// classifyPath returns semantic risk tags and whether the file sits on a critical path.
func classifyPath(filePath string, configuredGlobs []string) ([]string, bool) {
	clean := path.Clean(filepath.ToSlash(filePath))
	lower := strings.ToLower(clean)
	base := path.Base(lower)
	isTest := strings.HasSuffix(base, "_test.go") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		strings.HasPrefix(lower, "tests/") ||
		strings.HasPrefix(lower, "test/")

	var tags []string
	critical := false

	for _, pat := range configuredGlobs {
		if matchGlob(pat, clean) {
			tags = append(tags, "critical-path")
			critical = true
			break
		}
	}

	if dependencyFiles[base] || strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt") {
		tags = append(tags, "dependency")
		critical = true
	}

	if !isTest {
		if base == "security.md" || containsAny(lower, "auth", "security", "crypto", "token", "perm", "policy", "sandbox", "gate") {
			tags = append(tags, "security")
			critical = true
		}
		if strings.HasSuffix(base, ".sql") || containsAny(lower, "schema", "migrat", "persist", "storage", "store/") {
			tags = append(tags, "persistence")
			critical = true
		}
		if clean == "main.go" || clean == "Makefile" ||
			strings.HasPrefix(lower, "cmd/") || strings.HasPrefix(lower, "api/") ||
			strings.HasPrefix(lower, "proto/") || strings.HasPrefix(lower, ".github/workflows/") ||
			containsAny(base, "openapi", "swagger") {
			tags = append(tags, "contract")
			critical = true
		}
	}

	return tags, critical
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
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

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
