package review

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

	// Project docs no longer stand in for the session goal.
	c := BuildCompass(dir, "Tighten review flow", files)
	if c.Direction != "" || c.Source != "" || c.Goal != "Tighten review flow" {
		t.Fatalf("zero-config goal: %+v", c)
	}
	if c.Scope != "critical" || c.CriticalFiles != 2 || c.Areas != 3 {
		t.Fatalf("expected critical scope with 2 critical files (go.mod + auth/token.go) in 3 areas, got %+v", c)
	}
	if !files[0].Critical || !files[2].Critical || files[1].Critical {
		t.Fatalf("unexpected critical classification: %+v", files)
	}
	wantRisks := [][]Risk{
		{{Tag: "dependency", Why: "manifest"}},
		nil,
		{{Tag: "security", Why: `path has "auth"`}},
	}
	for i, want := range wantRisks {
		if !slices.Equal(files[i].Risks, want) {
			t.Errorf("%s: risks = %+v, want %+v", files[i].Path, files[i].Risks, want)
		}
	}

	// Now add .lavagna.json marking internal/live/** as critical path
	cfg := `{"direction":"Zero-dep local workbench","invariants":["Zero external deps"],"critical_paths":["internal/live/**"],"avoid":["No multi-round ledger"]}`
	if err := os.WriteFile(filepath.Join(dir, ".lavagna.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	c2 := BuildCompass(dir, "", files)
	if !c2.ConfigPresent || c2.Direction != "Zero-dep local workbench" || c2.Source != ".lavagna.json" || c2.CriticalFiles != 3 {
		t.Fatalf("expected .lavagna.json to set direction and flag internal/live: %+v", c2)
	}
	if want := []Risk{{Tag: "critical-path", Why: "internal/live/**"}}; !slices.Equal(files[1].Risks, want) {
		t.Fatalf("internal/live/server.go: risks = %+v, want %+v", files[1].Risks, want)
	}
}

func TestRiskReasonsNameTheRuleThatFired(t *testing.T) {
	for _, c := range []struct {
		path string
		want []Risk
	}{
		{"main.go", []Risk{{"contract", "entry point"}}},
		{"cmd/tool/run.go", []Risk{{"contract", "under cmd/"}}},
		{".github/workflows/ci.yml", []Risk{{"contract", "CI workflow"}}},
		{"SECURITY.md", []Risk{{"security", "security policy"}}},
		{"db/001_init.sql", []Risk{{"persistence", "SQL file"}}},
		{"internal/store/x.go", []Risk{{"persistence", `path has "store"`}}},
		{"requirements-dev.txt", []Risk{{"dependency", "manifest"}}},
		// Dependency manifests count even under a test directory.
		{"tests/requirements.txt", []Risk{{"dependency", "manifest"}}},
		{"internal/auth/token_test.go", nil},
		{"README.md", nil},
	} {
		if got := classifyPath(c.path, nil); !slices.Equal(got, c.want) {
			t.Errorf("%s: risks = %+v, want %+v", c.path, got, c.want)
		}
	}
}
func TestConfiguredGlobsSkipTestsUnlessTheyNameTests(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"critical_paths":["internal/live/**","internal/rex/*_test.go","web/**/*.spec.ts","src/**/*.test.js","tests/**"]}`
	if err := os.WriteFile(filepath.Join(dir, ".lavagna.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []DiffFile{
		{Path: "internal/live/server.go"},
		{Path: "internal/live/ui_test.go"},
		{Path: "internal/rex/rex_test.go"},
		{Path: "web/app/form.spec.ts"},
		{Path: "src/ui/menu.test.js"},
		{Path: "tests/e2e/run.py"},
	}
	BuildCompass(dir, "", files)
	for i, want := range []bool{true, false, true, true, true, true} {
		if files[i].Critical != want {
			t.Errorf("%s: critical = %v, want %v", files[i].Path, files[i].Critical, want)
		}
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
		"```mermaid Review pipeline",
		"flowchart TD",
		"  CLI[lavagna spec] -->|render| UI[Browser +]",
		"```",
		"",
		"```mermaid",
		"pie title Unsupported",
		"  \"A\" : 1",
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
	if len(doc.TOC) != 2 || doc.TOC[1].ID != "md-h-storage" {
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
	if !strings.Contains(doc.HTML, `<figcaption class="diagram-caption">Review pipeline</figcaption>`) {
		t.Fatalf("expected visible diagram caption:\n%s", doc.HTML)
	}
	if !strings.Contains(doc.HTML, `<svg `) {
		t.Fatalf("expected native SVG diagram for ```mermaid flowchart TD block")
	}
	if !strings.Contains(doc.HTML, `class="diagram-error"`) {
		t.Fatalf("expected explicit diagnostic banner on unsupported mermaid fallback:\n%s", doc.HTML)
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

func TestLoadVisualsValidatesImagesSVGHTMLAndRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	// Minimal valid 1x1 PNG
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xde, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d,
		0xb0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e,
		0x44, 0xae, 0x42, 0x60, 0x82,
	}
	imgPath := filepath.Join(dir, "a.png")
	svgPath := filepath.Join(dir, "b.svg")
	_ = os.WriteFile(imgPath, pngBytes, 0o644)
	_ = os.WriteFile(svgPath, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`), 0o644)

	bundleDir := filepath.Join(dir, "proto")
	_ = os.MkdirAll(bundleDir, 0o755)
	_ = os.WriteFile(filepath.Join(bundleDir, "index.html"), []byte("<h1>Hi</h1>"), 0o644)

	items, frames, assets, err := loadVisuals(dir, []string{imgPath, svgPath, bundleDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || len(assets) != 2 || len(frames) != 1 {
		t.Fatalf("unexpected visuals: items=%d assets=%d frames=%d", len(items), len(assets), len(frames))
	}
	if items[2].Kind != "html" || !strings.HasPrefix(items[2].FrameURL, "/f/") {
		t.Fatalf("unexpected html visual item: %+v", items[2])
	}

	// Spoofed PNG must fail
	spoof := filepath.Join(dir, "fake.png")
	_ = os.WriteFile(spoof, []byte("not a png"), 0o644)
	if _, _, _, err := loadVisuals(dir, []string{spoof}); err == nil {
		t.Fatal("expected spoofed PNG to be rejected")
	}

	// Symlink inside HTML bundle must fail
	symDir := filepath.Join(dir, "symproto")
	_ = os.MkdirAll(symDir, 0o755)
	_ = os.WriteFile(filepath.Join(symDir, "index.html"), []byte("<h1>Hi</h1>"), 0o644)
	if err := os.Symlink("/etc/hosts", filepath.Join(symDir, "leak.txt")); err == nil {
		if _, _, _, err := loadVisuals(dir, []string{symDir}); err == nil {
			t.Fatal("expected symlink inside HTML bundle to be rejected")
		}
	}

	// Standalone HTML file must serve only itself (no sibling .json exposure, no failure on sibling symlinks)
	soloDir := filepath.Join(dir, "solo")
	_ = os.MkdirAll(soloDir, 0o755)
	soloHTML := filepath.Join(soloDir, "page.html")
	_ = os.WriteFile(soloHTML, []byte("<h1>Solo</h1>"), 0o644)
	_ = os.WriteFile(filepath.Join(soloDir, "secrets.json"), []byte(`{"secret":"nope"}`), 0o644)
	_ = os.Symlink("/etc/hosts", filepath.Join(soloDir, "unrelated.link"))
	soloItems, soloFrames, _, err := loadVisuals(soloDir, []string{soloHTML})
	if err != nil {
		t.Fatalf("standalone HTML failed: %v", err)
	}
	if len(soloItems) != 1 || len(soloFrames) != 1 {
		t.Fatalf("expected 1 standalone html item")
	}
	fb := soloFrames[soloItems[0].ID]
	if len(fb.Files) != 1 || fb.Files["page.html"].Path != soloHTML {
		t.Fatalf("standalone HTML over-exposed sibling files: %+v", fb.Files)
	}

	// Symlink directory target must be rejected
	imgDir := filepath.Join(dir, "imgs")
	_ = os.MkdirAll(imgDir, 0o755)
	_ = os.WriteFile(filepath.Join(imgDir, "a.png"), pngBytes, 0o644)
	symImgDir := filepath.Join(dir, "imgs-link")
	if err := os.Symlink(imgDir, symImgDir); err == nil {
		if _, _, _, err := loadVisuals(dir, []string{symImgDir}); err == nil {
			t.Fatal("expected symlink directory visual target to be rejected")
		}
	}
}

func TestSecurityRegressionsGitOptionInjectionAndPipedReviewDefault(t *testing.T) {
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
	_ = os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644)
	runGit("add", "a.go")
	runGit("commit", "-m", "init")
	_ = os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nvar x = 1\n"), 0o644)

	// Git option injection via --base must be rejected without creating files
	victim := filepath.Join(dir, "pwned")
	if _, _, err := LoadDiff(dir, "--output="+victim); err == nil {
		t.Fatal("expected --output= base to be rejected")
	}
	if _, err := os.Stat(victim); err == nil {
		t.Fatal("git option injection wrote file on disk")
	}
	if _, _, err := LoadDiff(dir, "--ext-diff"); err == nil {
		t.Fatal("expected --ext-diff base to be rejected")
	}
	if _, err := Load(Request{Mode: ModeAuto, Targets: []string{"--output=" + victim}, Cwd: dir}); err == nil {
		t.Fatal("expected positional --output= target to be rejected")
	}

	// ModeAuto (lavagna review) with empty piped stdin must default to Git diff, not fail on empty stdin
	bundle, err := Load(Request{
		Mode:       ModeAuto,
		Cwd:        dir,
		Stdin:      strings.NewReader(""),
		StdinPiped: true,
	})
	if err != nil {
		t.Fatalf("piped lavagna review should default to git diff, got error: %v", err)
	}
	if bundle.Payload.Diff == nil || len(bundle.Payload.Diff.Files) != 1 {
		t.Fatalf("expected git diff payload, got %+v", bundle.Payload)
	}

	// Markdown headings matching shell IDs must be prefixed so they cannot clobber shell DOM elements
	doc := RenderMarkdown("doc-1", "spec.md", "## Footer\n\n## Overall Note\n")
	if strings.Contains(doc.HTML, `id="footer"`) || strings.Contains(doc.HTML, `id="overall-note"`) {
		t.Fatalf("heading IDs collide with shell DOM IDs:\n%s", doc.HTML)
	}
	if !strings.Contains(doc.HTML, `id="md-h-footer"`) || !strings.Contains(doc.HTML, `id="md-h-overall-note"`) {
		t.Fatalf("expected prefixed heading IDs:\n%s", doc.HTML)
	}
}
