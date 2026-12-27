package diagram

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func body(s string) []Line {
	var out []Line
	for i, text := range strings.Split(s, "\n") {
		out = append(out, Line{i + 1, text})
	}
	return out
}

func TestMermaidFlowchartLRAndTDAndSubgraph(t *testing.T) {
	f := testFont(t)
	src := `
%% Mermaid comment ignored
flowchart TD
  CLI["lavagna review"] -->|diff| Server(Loopback HTTP)
  subgraph Security [Trust Boundary !]
    Server -.->|frame key| Frame([Sandboxed iframe ?1])
  end
  style CLI fill:#fff
`
	d, errs := Parse("mermaid", "Review pipeline", 1, body(src))
	if errs != nil {
		t.Fatalf("unexpected parse errors: %v", errs)
	}
	if !d.topDown {
		t.Fatal("expected topDown=true for flowchart TD")
	}
	if len(d.nodes) != 3 || len(d.edges) != 2 || len(d.groups) != 1 {
		t.Fatalf("unexpected graph: nodes=%d edges=%d groups=%d", len(d.nodes), len(d.edges), len(d.groups))
	}
	svg := d.SVG(f)
	for _, want := range []string{`<svg `, `lavagna review`, `Loopback HTTP`, `Sandboxed iframe`, `Trust Boundary`, `dg-problem`, `dg-risk`, `dg-legend`} {
		if !strings.Contains(svg, want) {
			t.Fatalf("SVG missing %q:\n%s", want, svg)
		}
	}

	// Verify TD geometry: symmetric left/right padding and zero overlap between group title and incoming edge labels
	v := d.flowView(f)
	geo := v.geometry(f, d)
	if len(geo.groups) != 1 {
		t.Fatalf("expected 1 group rect, got %d", len(geo.groups))
	}
	gRect := geo.groups[0]
	for _, ni := range d.groups[0].members {
		nRect := geo.nodes[ni]
		if nRect.x0-gRect.x0 < groupPadX-0.5 || gRect.x1-nRect.x1 < groupPadX-0.5 {
			t.Fatalf("TD group lacks symmetric horizontal padding: group=%+v node=%+v", gRect, nRect)
		}
	}
	titleH := float64(len(v.titles[0].lines))*groupStyle.leading + 2*groupTitlePad
	titleRect := rect{gRect.x0, gRect.y0, gRect.x1, gRect.y0 + titleH}
	for i, lRect := range geo.labels {
		if lRect != (rect{}) && overlaps(titleRect, lRect) {
			t.Fatalf("TD group title %+v overlaps edge %d label %+v", titleRect, i, lRect)
		}
	}
}

func TestMermaidColonsClassShorthandAndTitleColon(t *testing.T) {
	f := testFont(t)
	src := `
title: Loopback Architecture
flowchart LR
  CLI[lavagna] --> Server["http://127.0.0.1:8080"]:::critical
  Server --> UI[Workbench]
`
	d, errs := Parse("mermaid", "", 1, body(src))
	if errs != nil {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if d.Title() != "Loopback Architecture" {
		t.Fatalf("title=%q", d.Title())
	}
	if len(d.nodes) != 3 || d.nodes[1].label != "http://127.0.0.1:8080" {
		t.Fatalf("expected URL node intact without colon/class split, got %+v", d.nodes)
	}
	if len(d.edges) != 2 || d.edges[0].label != "" {
		t.Fatalf("expected empty edge label on basic mermaid arrow, got %+v", d.edges)
	}
	if !strings.Contains(d.SVG(f), `http://127.0.0.1:8080`) {
		t.Fatal("missing URL label in SVG")
	}
}

func TestSequenceParticipantMarkerWithoutAlias(t *testing.T) {
	f := testFont(t)
	src := "sequenceDiagram\n  participant S !\n  U->>S: ping\n"
	d, errs := Parse("mermaid", "", 1, body(src))
	if errs != nil {
		t.Fatalf("unexpected error: %v", errs)
	}
	if !strings.Contains(d.SVG(f), `dg-problem`) {
		t.Fatal("expected dg-problem tone on participant S !")
	}
}

func TestMermaidSequenceDiagram(t *testing.T) {
	f := testFont(t)
	src := `
sequenceDiagram
  autonumber
  participant U as User
  participant S as Server !
  U->>S: POST /submit
  Note over S: Validate Origin & token +1
  S-->>U: 200 OK
  S->>S: Shutdown
`
	d, errs := Parse("mermaid", "", 1, body(src))
	if errs != nil {
		t.Fatalf("unexpected parse errors: %v", errs)
	}
	if len(d.participants) != 2 || len(d.steps) != 4 {
		t.Fatalf("unexpected sequence: participants=%d steps=%d", len(d.participants), len(d.steps))
	}
	svg := d.SVG(f)
	for _, want := range []string{`User`, `Server`, `POST /submit`, `Validate Origin`, `200 OK`, `Shutdown`, `dg-problem`, `dg-change`} {
		if !strings.Contains(svg, want) {
			t.Fatalf("sequence SVG missing %q:\n%s", want, svg)
		}
	}
}

func TestForgivingLabelsAndUnsupportedMermaidKind(t *testing.T) {
	f := testFont(t)
	longLabel := strings.Repeat("word ", 30)
	d, errs := Parse("flow", "", 1, body("A["+longLabel+"] --> B[Done]\nA --> A\n"))
	if errs != nil {
		t.Fatalf("long label and self-edge should degrade gracefully, got: %v", errs)
	}
	if len(d.edges) != 1 {
		t.Fatalf("expected self-edge to be skipped (1 edge), got %d", len(d.edges))
	}
	if !strings.Contains(d.SVG(f), "…") {
		t.Fatal("expected long label to be softly truncated with ellipsis")
	}

	if _, errs := Parse("mermaid", "", 1, body("pie title Pets\n  \"Dogs\" : 386")); len(errs) == 0 {
		t.Fatal("expected unsupported mermaid diagram type to return error")
	}
}

func TestLabelsWrapToMeasuredWidth(t *testing.T) {
	f := testFont(t)
	lines := f.wrap("Una descrizione lunga che deve andare a capo senza uscire dal box", 120, nameStyle)
	if len(lines) < 2 {
		t.Fatalf("expected wrapping into multiple lines, got %q", lines)
	}
	for _, l := range lines {
		if w := f.Width(l, nameStyle.size, nameStyle.weight); w > 125 {
			t.Fatalf("line %q width %.1f exceeds target 120", l, w)
		}
	}
}

// The workbench keeps every label at 12px or larger, including diagram text,
// legends, group titles, and badges, and the legend is English.
func TestDiagramTextIsReadableAndEnglish(t *testing.T) {
	f := testFont(t)
	sources := []string{
		"flowchart LR\n  A[Start +] -->|go| B(Risk ?2)\n  subgraph G [Group !1]\n    B --> C[Done]\n  end\n",
		"sequenceDiagram\n  participant U as User\n  participant S as Server !\n  U->>S: POST /submit ?1\n  Note over S: Validate +1\n  S-->>U: 200 OK\n",
	}
	size := regexp.MustCompile(`font-size="([0-9.]+)"`)
	for _, src := range sources {
		d, errs := Parse("mermaid", "", 1, body(src))
		if errs != nil {
			t.Fatalf("parse %q: %v", src, errs)
		}
		svg := d.SVG(f)
		matches := size.FindAllStringSubmatch(svg, -1)
		if len(matches) == 0 {
			t.Fatalf("no text in SVG:\n%s", svg)
		}
		for _, m := range matches {
			if v, _ := strconv.ParseFloat(m[1], 64); v < 12 {
				t.Errorf("font-size %s below 12px in %q", m[1], src)
			}
		}
		for _, word := range []string{"novità", "rischio", "critico"} {
			if strings.Contains(svg, word) {
				t.Errorf("legend still contains %q", word)
			}
		}
		if !strings.Contains(svg, ">critical</text>") {
			t.Errorf("legend missing English label 'critical':\n%s", svg)
		}
	}
}
