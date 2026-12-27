package review

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseUnifiedDiffAndHighlight(t *testing.T) {
	raw := strings.Join([]string{
		"diff --git a/internal/auth/gate.go b/internal/auth/gate.go",
		"index 1111111..2222222 100644",
		"--- a/internal/auth/gate.go",
		"+++ b/internal/auth/gate.go",
		"@@ -10,4 +10,5 @@ func check() {",
		" package auth",
		"-func old() bool { return false }",
		"+func allow(token string) bool {",
		"+    return token != \"\"",
		"+}",
		" // end",
	}, "\n")

	files := ParseUnifiedDiff(raw)
	if len(files) != 1 {
		t.Fatalf("got %d files, want 1", len(files))
	}
	f := files[0]
	if f.Path != "internal/auth/gate.go" || f.Status != "M" || f.Adds != 3 || f.Dels != 1 {
		t.Fatalf("unexpected file header: %+v", f)
	}
	if len(f.Hunks) != 1 || len(f.Hunks[0].Lines) != 6 {
		t.Fatalf("unexpected hunks: %+v", f.Hunks)
	}
	addLine := f.Hunks[0].Lines[2]
	if addLine.Kind != "add" || addLine.NewLine != 11 || !strings.Contains(addLine.HTML, `<span class="hl-k">func</span>`) {
		t.Fatalf("expected highlighted add line 11, got %+v", addLine)
	}
	delLine := f.Hunks[0].Lines[1]
	if delLine.Kind != "del" || delLine.OldLine != 11 {
		t.Fatalf("expected del line 11, got %+v", delLine)
	}
}

func TestBuildCompassZeroConfigAndLavagnaJSON(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "CONTEXT.md"), []byte("# Context\n\nKeep the CLI simple and fast.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []DiffFile{
		{Path: "go.mod", Status: "M", Adds: 2, Dels: 0},
		{Path: "internal/live/server.go", Status: "M", Adds: 40, Dels: 10},
		{Path: "internal/auth/token.go", Status: "A", Adds: 25, Dels: 0},
	}

	c := BuildCompass(dir, "Tighten review flow", files, nil)
	if c.Direction != "Keep the CLI simple and fast." || c.Source != "CONTEXT.md" {
		t.Fatalf("zero-config direction: %+v", c)
	}
	if c.Scope != "critical" || c.CriticalFiles != 2 {
		t.Fatalf("expected critical scope with 2 critical files (go.mod + auth/token.go), got %+v", c)
	}
	if !files[0].Critical || !files[2].Critical || files[1].Critical {
		t.Fatalf("unexpected critical classification: %+v", files)
	}

	// Now add .lavagna.json marking internal/live/** as critical path
	cfg := `{"direction":"Zero-dep local workbench","invariants":["Zero external deps"],"critical_paths":["internal/live/**"],"avoid":["No multi-round ledger"]}`
	if err := os.WriteFile(filepath.Join(dir, ".lavagna.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	c2 := BuildCompass(dir, "", files, nil)
	if !c2.ConfigPresent || c2.Direction != "Zero-dep local workbench" || c2.CriticalFiles != 3 {
		t.Fatalf("expected .lavagna.json to override direction and flag internal/live: %+v", c2)
	}
	if !files[1].Critical {
		t.Fatalf("expected internal/live/server.go to match internal/live/**")
	}
	if len(c2.BlastRadius) != 3 {
		t.Fatalf("expected 3 blast-radius areas, got %+v", c2.BlastRadius)
	}
}

func TestLoadFindingsMergesGenericAndCLIACs(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "findings.json")
	data := `{
		"goal": "Ship v2 cleanly",
		"acs": ["Zero external deps", {"id":"AC-2","text":"Fast keyboard nav"}],
		"findings": [{"id":"F-1","severity":"hard","path":"main.go","line":12,"title":"Check error"}],
		"consider": [{"path":"internal/live/run.go","title":"Verify timeout cleanup"}]
	}`
	if err := os.WriteFile(fp, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	acs, findings, goal, err := LoadFindings(fp, []string{"AC-3: Works in Rex"})
	if err != nil {
		t.Fatal(err)
	}
	if goal != "Ship v2 cleanly" {
		t.Fatalf("goal=%q", goal)
	}
	if len(acs) != 3 || acs[2].ID != "AC-3" || acs[2].Text != "Works in Rex" {
		t.Fatalf("unexpected ACs: %+v", acs)
	}
	if len(findings) != 2 || findings[0].ID != "F-1" || findings[1].Severity != "consider" {
		t.Fatalf("unexpected findings: %+v", findings)
	}
}

func TestLoadDiffIncludesWorkingTreeAndUntracked(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "main.go")
	runGit("commit", "-m", "init")

	// Modify tracked file and add a new untracked file
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "helper.go"), []byte("package main\nfunc helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	diff, info, err := LoadDiff(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Branch != "main" || diff.Range != "working tree" {
		t.Fatalf("unexpected git info/range: %+v %q", info, diff.Range)
	}
	if len(diff.Files) != 2 {
		t.Fatalf("expected 2 diff files (modified + untracked), got %d: %+v", len(diff.Files), diff.Files)
	}
	if diff.Files[1].Path != "helper.go" || diff.Files[1].Status != "A" || diff.Files[1].Adds != 2 {
		t.Fatalf("unexpected untracked file: %+v", diff.Files[1])
	}
}

func TestRenderMarkdownGFMDiagramsDecisionsAndSecurity(t *testing.T) {
	md := strings.Join([]string{
		"# Spec v2",
		"",
		"Keep it **simple** and safe <script>alert(1)</script> [bad](javascript:alert(1)) [ok](https://example.com).",
		"",
		"| Col A | Col B |",
		"| --- | ---: |",
		"| one | 42 |",
		"",
		"```go",
		"func run() int { return 0 }",
		"```",
		"",
		"```flow Review pipeline",
		"CLI -> Server: serve",
		"Server -> Browser: render",
		"```",
		"",
		"## Storage {id=\"storage\"}",
		"- [oneshot] Stateless one-shot {recommended} — Zero ledger files",
		"- [ledger] Persistent ledger — Adds state.json",
		"",
		"- [x] Task done",
		"- [ ] Task pending",
	}, "\n")

	doc := RenderMarkdown("doc-1", "docs/spec.md", md)
	if doc.Title != "Spec v2" {
		t.Fatalf("title=%q", doc.Title)
	}
	if len(doc.TOC) != 2 || doc.TOC[1].ID != "storage" {
		t.Fatalf("unexpected TOC: %+v", doc.TOC)
	}
	if strings.Contains(doc.HTML, "<script>") || strings.Contains(doc.HTML, "javascript:") {
		t.Fatalf("unsafe HTML/link leaked into rendered markdown:\n%s", doc.HTML)
	}
	if !strings.Contains(doc.HTML, `&lt;script&gt;`) {
		t.Fatalf("expected escaped script tag")
	}
	if !strings.Contains(doc.HTML, `<a href="https://example.com"`) {
		t.Fatalf("expected safe external link")
	}
	if !strings.Contains(doc.HTML, `<table>`) || !strings.Contains(doc.HTML, `align-right`) {
		t.Fatalf("expected GFM table")
	}
	if !strings.Contains(doc.HTML, `<span class="hl-k">func</span>`) {
		t.Fatalf("expected syntax-highlighted Go fenced code block")
	}
	if !strings.Contains(doc.HTML, `<svg `) {
		t.Fatalf("expected native SVG diagram for ```flow block")
	}
	if len(doc.Decisions) != 1 || doc.Decisions[0].ID != "storage" || len(doc.Decisions[0].Options) != 2 {
		t.Fatalf("expected 1 grilling decision with 2 options, got %+v", doc.Decisions)
	}
	if !doc.Decisions[0].Options[0].Recommended {
		t.Fatalf("expected oneshot option to be recommended")
	}
	if !strings.Contains(doc.HTML, `data-line-start="3"`) {
		t.Fatalf("expected source-line mapping attributes on rendered blocks")
	}
	if !strings.Contains(doc.HTML, `md-chk done`) {
		t.Fatalf("expected GFM task list not to be confused with decision options")
	}
}

