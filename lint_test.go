package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/taekwondodev/lavagna/internal/review"
)

// Approved E2E suites and mechanical-rule guardrails. Internal package unit
// tests are disallowed; see AGENTS.md and docs/DEVELOPMENT.md#verification.
var allowedTestFiles = map[string]bool{
	"cli_test.go":                   true,
	"docs_test.go":                  true,
	"lint_test.go":                  true,
	"internal/live/review_test.go":  true,
	"internal/live/ui_test.go":      true,
	"internal/page/tokens_test.go":  true,
}

func TestLintZeroExternalDependencies(t *testing.T) {
	b, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for idx, raw := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "require ") || line == "require (" || line == "require(" {
			t.Errorf("go.mod:%d declares external dependency (%q); lavagna must remain stdlib-only", idx+1, line)
		}
	}
}

func TestLintOnlyE2EAndGuardrailTests(t *testing.T) {
	var unexpected []string
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel := filepath.ToSlash(p)
		if !allowedTestFiles[rel] {
			unexpected = append(unexpected, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(unexpected) > 0 {
		t.Fatalf("unexpected non-E2E/non-guardrail test files found (see AGENTS.md and docs/DEVELOPMENT.md#verification):\n%s", strings.Join(unexpected, "\n"))
	}
}

func TestLintBrowserShellNoExternalNetwork(t *testing.T) {
	files := []string{
		"internal/page/workbench.html",
		"internal/page/assets/workbench.css",
		"internal/page/assets/workbench.js",
	}
	forbidden := regexp.MustCompile(`(?:https?|wss?)://|\b(?:WebSocket|EventSource)\b|navigator\.sendBeacon`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if loc := forbidden.FindIndex(b); loc != nil {
			line := strings.Count(string(b[:loc[0]]), "\n") + 1
			t.Errorf("%s:%d contains external network reference %q; browser shell must stay loopback-only", f, line, string(b[loc[0]:loc[1]]))
		}
	}
}

func TestLintDiagramTextIsReadableAndEnglish(t *testing.T) {
	md := strings.Join([]string{
		"# Diagrams",
		"",
		"```mermaid",
		"flowchart LR",
		"  A[Start +] -->|go| B(Risk ?2)",
		"  subgraph G [Group !1]",
		"    B --> C[Done]",
		"  end",
		"```",
		"",
		"```mermaid",
		"sequenceDiagram",
		"  participant U as User",
		"  participant S as Server !",
		"  U->>S: POST /submit ?1",
		"  Note over S: Validate +1",
		"  S-->>U: 200 OK",
		"```",
	}, "\n")
	doc := review.RenderMarkdown("lint-doc", "lint.md", md)
	svgRE := regexp.MustCompile(`(?s)<svg\b.*?</svg>`)
	svgs := svgRE.FindAllString(doc.HTML, -1)
	if len(svgs) != 2 {
		t.Fatalf("expected 2 rendered diagram SVGs, got %d", len(svgs))
	}
	sizeRE := regexp.MustCompile(`font-size="([0-9.]+)"`)
	for i, svg := range svgs {
		matches := sizeRE.FindAllStringSubmatch(svg, -1)
		if len(matches) == 0 {
			t.Fatalf("diagram %d contains no text elements", i)
		}
		for _, m := range matches {
			if v, _ := strconv.ParseFloat(m[1], 64); v < 12 {
				t.Errorf("diagram %d font-size %s is below 12px", i, m[1])
			}
		}
		for _, word := range []string{"novità", "rischio", "critico"} {
			if strings.Contains(svg, word) {
				t.Errorf("diagram %d legend still contains Italian word %q", i, word)
			}
		}
		if !strings.Contains(svg, ">critical</text>") {
			t.Errorf("diagram %d legend missing English label 'critical'", i)
		}
	}
}
