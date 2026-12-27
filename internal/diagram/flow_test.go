package diagram

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
)

const flowExample = `cli = lavagna CLI
frame = Frame sandbox
Agente -> cli: domande
cli -> Shell: pagina e token
cli -> frame: contenuto
Utente -> Shell: feedback
Shell -> cli: Send +1
Shell -> frame: sandbox ?1
group Browser: Shell, frame`

func flowExamples(t testing.TB) []handExample {
	b, err := os.ReadFile("testdata/flow-examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Examples []handExample }
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	return file.Examples
}

type handExample struct {
	Name  string
	Nodes []struct {
		ID, Label string
		Col, Row  int
	}
	Edges  []struct{ From, To, Label string }
	Groups []struct {
		Label string
		Nodes []string
	}
}

func (ex handExample) source() string {
	var b strings.Builder
	for _, n := range ex.Nodes {
		fmt.Fprintf(&b, "%s = %s\n", n.ID, strings.ReplaceAll(n.Label, "\n", " "))
	}
	for _, e := range ex.Edges {
		fmt.Fprintf(&b, "%s -> %s", e.From, e.To)
		if e.Label != "" {
			fmt.Fprintf(&b, ": %s", e.Label)
		}
		b.WriteString("\n")
	}
	for _, g := range ex.Groups {
		fmt.Fprintf(&b, "group %s: %s\n", g.Label, strings.Join(g.Nodes, ", "))
	}
	return b.String()
}

func (ex handExample) hand(auto geometry) geometry {
	cols, rows := 0, 0
	for _, n := range ex.Nodes {
		cols, rows = max(cols, n.Col+1), max(rows, n.Row+1)
	}
	colW, maxH, gap := make([]float64, cols), 0.0, gapMin
	for i, n := range ex.Nodes {
		colW[n.Col] = max(colW[n.Col], auto.nodes[i].w())
		maxH = max(maxH, auto.nodes[i].h())
	}
	for _, r := range auto.labels {
		gap = max(gap, r.w()+2*labelInset)
	}
	colX := make([]float64, cols)
	x := 0.0
	for c := range colW {
		colX[c] = x + colW[c]/2
		x += colW[c] + gap
	}
	var geo geometry
	index := map[string]int{}
	for i, n := range ex.Nodes {
		index[n.ID] = i
		w, h := auto.nodes[i].w(), auto.nodes[i].h()
		cx, cy := colX[n.Col], float64(n.Row)*(maxH+flowRowGap+20)
		geo.nodes = append(geo.nodes, rect{cx - w/2, cy - h/2, cx + w/2, cy + h/2})
	}
	pairs := map[[2]string]bool{}
	for _, e := range ex.Edges {
		pairs[[2]string{e.From, e.To}] = true
	}
	center := func(r rect) point { return point{(r.x0 + r.x1) / 2, (r.y0 + r.y1) / 2} }
	clip := func(c, t point, hw, hh float64) point {
		dx, dy := t.x-c.x, t.y-c.y
		s := math.Inf(1)
		if dx != 0 {
			s = hw / math.Abs(dx)
		}
		if dy != 0 {
			s = min(s, hh/math.Abs(dy))
		}
		return point{c.x + dx*s, c.y + dy*s}
	}
	for _, e := range ex.Edges {
		ba, bb := geo.nodes[index[e.From]], geo.nodes[index[e.To]]
		a, b := center(ba), center(bb)
		if pairs[[2]string{e.To, e.From}] {
			l := math.Hypot(b.x-a.x, b.y-a.y)
			ox, oy := -(b.y-a.y)/l*pairOff, (b.x-a.x)/l*pairOff
			a, b = point{a.x + ox, a.y + oy}, point{b.x + ox, b.y + oy}
		}
		geo.paths = append(geo.paths, []point{clip(a, b, ba.w()/2+2, ba.h()/2+2), clip(b, a, bb.w()/2+5, bb.h()/2+5)})
	}
	return geo
}

type metrics struct{ through, nonMembers, crossings, labelOverlaps, labelsCrossed int }

func measureFlow(edges [][2]int, members [][]int, geo geometry) (metrics, []string) {
	var m metrics
	var details []string
	for e, p := range geo.paths {
		for v, b := range geo.nodes {
			if v == edges[e][0] || v == edges[e][1] {
				continue
			}
			for i := 0; i+1 < len(p); i++ {
				if segmentHits(p[i], p[i+1], rect{b.x0 + 0.5, b.y0 + 0.5, b.x1 - 0.5, b.y1 - 0.5}) {
					m.through++
					details = append(details, fmt.Sprintf("edge %d passes through node %d", e, v))
					break
				}
			}
		}
	}
	for g, r := range geo.groups {
		for v, b := range geo.nodes {
			if !slices.Contains(members[g], v) && overlaps(r, b) {
				m.nonMembers++
				details = append(details, fmt.Sprintf("group %d holds node %d", g, v))
			}
		}
	}
	for i := range geo.paths {
		for j := i + 1; j < len(geo.paths); j++ {
			for a := 0; a+1 < len(geo.paths[i]); a++ {
				for b := 0; b+1 < len(geo.paths[j]); b++ {
					if properCross(geo.paths[i][a], geo.paths[i][a+1], geo.paths[j][b], geo.paths[j][b+1]) {
						m.crossings++
						details = append(details, fmt.Sprintf("edges %d and %d cross", i, j))
					}
				}
			}
		}
	}
	for e, r := range geo.labels {
		if r == (rect{}) {
			continue
		}
		for _, other := range slices.Concat(geo.nodes, geo.labels[e+1:]) {
			if overlaps(r, other) {
				m.labelOverlaps++
				details = append(details, fmt.Sprintf("label %d overlaps", e))
			}
		}
		for other, p := range geo.paths {
			for i := 0; other != e && i+1 < len(p); i++ {
				if segmentHits(p[i], p[i+1], r) {
					m.labelsCrossed++
					details = append(details, fmt.Sprintf("label %d is crossed by edge %d", e, other))
					break
				}
			}
		}
	}
	return m, details
}

func cross(a, b, c point) float64 {
	v := (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
	if math.Abs(v) < 1e-9 {
		return 0
	}
	return v
}

func properCross(a, b, c, d point) bool {
	return cross(a, b, c)*cross(a, b, d) < 0 && cross(c, d, a)*cross(c, d, b) < 0
}

func laidOut(t testing.TB, f *Font, src string) (*flowView, *Diagram, geometry, [][]int) {
	t.Helper()
	d, errs := Parse("flow", "", 1, body(src))
	if errs != nil {
		t.Fatal(errs)
	}
	v := d.flowView(f)
	members := make([][]int, len(d.groups))
	for n, g := range v.g.group {
		if g >= 0 {
			members[g] = append(members[g], n)
		}
	}
	return v, d, v.geometry(f, d), members
}

func TestFlowExamplesMeetTheLayoutMetrics(t *testing.T) {
	f := testFont(t)
	for _, ex := range flowExamples(t) {
		t.Run(ex.Name, func(t *testing.T) {
			v, d, auto, members := laidOut(t, f, ex.source())
			if len(d.nodes) != len(ex.Nodes) || len(d.edges) != len(ex.Edges) || len(d.groups) != len(ex.Groups) {
				t.Fatalf("parsed %d nodes, %d edges, %d groups", len(d.nodes), len(d.edges), len(d.groups))
			}
			got, details := measureFlow(v.g.edges, members, auto)
			hand, _ := measureFlow(v.g.edges, members, ex.hand(auto))
			t.Logf("automatic %+v, hand %+v", got, hand)

			if want := map[string]int{"wayfinder-map": 1}[ex.Name]; hand.crossings != want {
				t.Errorf("hand layout has %d crossings, #13 measured %d", hand.crossings, want)
			}
			if got.through != 0 || got.nonMembers != 0 || got.crossings > hand.crossings {
				t.Errorf("automatic %+v against hand %+v: %v", got, hand, details)
			}

			if got.labelOverlaps != 0 || got.labelsCrossed != 0 {
				t.Errorf("labels: %+v: %v", got, details)
			}
		})
	}
}

func randomFlow(seed uint32, nodes, edges, size int) string {
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>16) % n
	}
	var b strings.Builder
	seen := map[[2]int]bool{}
	for len(seen) < edges {
		from, to := next(nodes), next(nodes)
		if from == to || seen[[2]int{from, to}] {
			continue
		}
		seen[[2]int{from, to}] = true
		fmt.Fprintf(&b, "Nodo %d -> Nodo %d: passo %d\n", from, to, len(seen))
	}
	for n := range nodes {
		fmt.Fprintf(&b, "Nodo %d\n", n)
	}
	grouped := map[int]bool{}
	for g := range maxGroups {
		var members []string
		for range size {
			if n := next(nodes); !grouped[n] {
				grouped[n] = true
				members = append(members, fmt.Sprintf("Nodo %d", n))
			}
		}
		if members != nil {
			fmt.Fprintf(&b, "group Gruppo %d: %s\n", g, strings.Join(members, ", "))
		}
	}
	return b.String()
}

func TestFlowLayoutKeepsEdgesOutOfNodesAndGroups(t *testing.T) {
	f := testFont(t)
	for seed := range uint32(200) {
		nodes := 4 + int(seed%15)
		edges := min(28, nodes-1+int(seed*7%20), nodes*(nodes-1)/2)
		v, _, geo, members := laidOut(t, f, randomFlow(seed, nodes, edges, 1+int(seed%5)))
		m, details := measureFlow(v.g.edges, members, geo)
		groupOverlaps := 0
		for i := range geo.groups {
			for j := i + 1; j < len(geo.groups); j++ {
				if overlaps(geo.groups[i], geo.groups[j]) {
					groupOverlaps++
					details = append(details, fmt.Sprintf("groups %d and %d overlap", i, j))
				}
			}
		}
		if m.through != 0 || m.nonMembers != 0 || groupOverlaps != 0 {
			t.Errorf("seed %d, %d nodes, %d edges: %+v: %v", seed, nodes, edges, m, details)
		}
	}
}

func BenchmarkFlowAtTheLimit(b *testing.B) {
	f := testFont(b)
	d, errs := Parse("flow", "", 1, body(randomFlow(0, 20, 30, 4)))
	if errs != nil {
		b.Fatal(errs)
	}
	for b.Loop() {
		d.SVG(f)
	}
}

func TestFlowExampleDrawsSVGWithGroupsAndTones(t *testing.T) {
	f := testFont(t)
	d, errs := Parse("flow", "Flusso review", 1, body(flowExample))
	if errs != nil {
		t.Fatal(errs)
	}
	svg := d.SVG(f)
	for _, want := range []string{`lavagna CLI`, `Frame sandbox`, `Browser`, `dg-change`, `dg-risk`} {
		if !strings.Contains(svg, want) {
			t.Fatalf("SVG missing %q:\n%s", want, svg)
		}
	}
}

func TestFlowLimitsAndEmptyError(t *testing.T) {
	if _, errs := Parse("flow", "", 1, body("")); len(errs) == 0 {
		t.Fatal("expected empty flow to return an error")
	}
	var many strings.Builder
	for i := range maxNodes + 2 {
		fmt.Fprintf(&many, "N%d\n", i)
	}
	if _, errs := Parse("flow", "", 1, body(many.String())); len(errs) == 0 {
		t.Fatal("expected >maxNodes flow to return an error")
	}
}
