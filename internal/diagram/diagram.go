package diagram

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const maxLabel = 120

type Line struct {
	N    int
	Text string
}

type Error struct {
	Line int
	Msg  string
}

func Kind(name string) bool {
	return name == "mermaid" || name == "flow" || name == "sequence"
}

// Tone controls semantic diagram styling (adapted to Light/Dark CSS tokens).
type Tone uint8

const (
	Neutral Tone = iota
	Change
	Risk
	Problem
)

type tone = Tone

const (
	neutral = Neutral
	change  = Change
	risk    = Risk
	problem = Problem
)

var toneClass = [...]string{"dg-neutral", "dg-change", "dg-risk", "dg-problem"}

// FlowSpec allows Go callers to build flow diagrams directly from structured data
// without round-tripping through text DSL parsing.
type FlowSpec struct {
	Title   string
	TopDown bool
	Nodes   []FlowNode
	Edges   []FlowEdge
	Groups  []FlowGroup
}

type FlowNode struct {
	Label string
	Tone  Tone
	Badge int
}

type FlowEdge struct {
	From   int
	To     int
	Label  string
	Tone   Tone
	Badge  int
	Dashed bool
}

type FlowGroup struct {
	Label   string
	Tone    Tone
	Badge   int
	Members []int
}

// BuildFlow creates a Diagram directly from structured nodes, edges, and groups.
func BuildFlow(spec FlowSpec) *Diagram {
	d := &Diagram{
		kind:    "flow",
		title:   cleanLabel(spec.Title),
		topDown: spec.TopDown,
	}
	for _, n := range spec.Nodes {
		d.nodes = append(d.nodes, element{
			label: cleanLabel(n.Label),
			tone:  n.Tone,
			badge: n.Badge,
		})
	}
	for _, e := range spec.Edges {
		if e.From < 0 || e.From >= len(d.nodes) || e.To < 0 || e.To >= len(d.nodes) || e.From == e.To {
			continue
		}
		d.edges = append(d.edges, edge{
			element: element{label: cleanLabel(e.Label), tone: e.Tone, badge: e.Badge},
			from:    e.From,
			to:      e.To,
			dashed:  e.Dashed,
		})
	}
	for _, g := range spec.Groups {
		var members []int
		for _, m := range g.Members {
			if m >= 0 && m < len(d.nodes) {
				members = append(members, m)
			}
		}
		if len(members) > 0 {
			d.groups = append(d.groups, group{
				element: element{label: cleanLabel(g.Label), tone: g.Tone, badge: g.Badge},
				members: members,
			})
		}
	}
	return d
}

type element struct {
	line  int
	label string
	tone  tone
	badge int
}

type Diagram struct {
	kind    string
	title   string
	topDown bool

	participants []element
	steps        []step

	nodes  []element
	edges  []edge
	groups []group
}

func (d *Diagram) Title() string { return d.title }

func (d *Diagram) SVG(f *Font) string {
	switch d.kind {
	case "flow":
		return d.drawFlow(f)
	default:
		return d.drawSequence(f)
	}
}

var markerRE = regexp.MustCompile(`(?:^|\s+)([!?+])([1-9][0-9]?)?$`)

type parser struct {
	d           *Diagram
	mermaidMode bool
	errs        []Error
}

func (p *parser) fail(n int, format string, args ...any) {
	p.errs = append(p.errs, Error{n, fmt.Sprintf(format, args...)})
}

func Parse(kind, title string, n int, body []Line) (*Diagram, []Error) {
	p := &parser{d: &Diagram{kind: kind, title: cleanLabel(title)}}
	var lines []Line
	for _, l := range body {
		t := strings.TrimSpace(l.Text)
		if t == "" || strings.HasPrefix(t, "%%") {
			continue
		}
		// Extract optional Mermaid `title: ...` or `title ...` line (skipping edges like `title -> body`)
		lower := strings.ToLower(t)
		if p.d.title == "" && !strings.Contains(t, "->") {
			if strings.HasPrefix(lower, "title:") {
				p.d.title = cleanLabel(strings.TrimSpace(t[6:]))
				continue
			}
			if strings.HasPrefix(lower, "title ") {
				p.d.title = cleanLabel(strings.TrimSpace(t[6:]))
				continue
			}
		}
		lines = append(lines, Line{l.N, t})
	}

	if kind == "mermaid" {
		p.mermaidMode = true
		if len(lines) == 0 {
			p.fail(n, "mermaid block is empty")
			return nil, p.errs
		}
		head := lines[0].Text
		lower := strings.ToLower(head)
		switch {
		case strings.HasPrefix(lower, "flowchart ") || lower == "flowchart" ||
			strings.HasPrefix(lower, "graph ") || lower == "graph":
			p.d.kind = "flow"
			fields := strings.Fields(lower)
			if len(fields) >= 2 && (fields[1] == "td" || fields[1] == "tb") {
				p.d.topDown = true
			}
			lines = lines[1:]
		case lower == "sequencediagram" || strings.HasPrefix(lower, "sequencediagram "):
			p.d.kind = "sequence"
			lines = lines[1:]
		default:
			p.fail(lines[0].N, "unsupported mermaid diagram %q (supported: flowchart, graph, sequenceDiagram)", head)
			return nil, p.errs
		}
	}

	switch p.d.kind {
	case "sequence":
		p.sequence(n, lines)
	case "flow":
		p.flow(n, lines)
	default:
		p.fail(n, "unknown diagram kind %q", kind)
	}
	if len(p.errs) > 0 {
		return nil, p.errs
	}
	return p.d, nil
}

func (p *parser) extractMarker(n int, text string) (element, string) {
	e := element{line: n}
	if m := markerRE.FindStringSubmatchIndex(text); m != nil {
		e.tone = map[string]tone{"!": problem, "?": risk, "+": change}[text[m[2]:m[3]]]
		if m[4] >= 0 {
			e.badge, _ = strconv.Atoi(text[m[4]:m[5]])
		}
		text = text[:m[0]]
	}
	return e, strings.TrimSpace(text)
}

// cleanLabel normalizes line breaks and control characters and softly truncates long labels
// instead of failing the whole diagram.
func cleanLabel(text string) string {
	text = strings.NewReplacer("<br/>", " ", "<br>", " ", "<br />", " ", `\n`, " ").Replace(text)
	var b strings.Builder
	for _, r := range text {
		if unicode.IsControl(r) {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(s)
	if len(runes) > maxLabel {
		s = string(runes[:maxLabel-1]) + "…"
	}
	return s
}

func (p *parser) label(n int, what, text string) string {
	s := cleanLabel(text)
	if s == "" {
		p.fail(n, "%s is empty", what)
	}
	return s
}
