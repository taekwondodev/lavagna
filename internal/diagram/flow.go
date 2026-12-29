package diagram

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

const (
	maxNodes  = 32
	maxEdges  = 64
	maxGroups = 8
)

type edge struct {
	element
	from, to int
	dashed   bool
}

type group struct {
	element
	members []int
}

var (
	groupRE        = regexp.MustCompile(`^group\s+([^:]+?)\s*:\s*(.*)$`)
	aliasRE        = regexp.MustCompile(`^([^\s=]+)\s*=\s*(.+)$`)
	subgraphRE     = regexp.MustCompile(`^subgraph\s+(.+)$`)
	flowArrowPipe  = regexp.MustCompile(`^(.+?)\s*(-{2,}>|-\.+->|={2,}>|-{3,}|->)\s*\|([^|]*)\|\s*(.+)$`)
	flowArrowLabel = regexp.MustCompile(`^(.+?)\s*(?:--\s+(.+?)\s+-->|-\.\s+(.+?)\s+\.->|==\s+(.+?)\s+==>)\s*(.+)$`)
	flowArrowBasic        = regexp.MustCompile(`^(.+?)\s*(-{2,}>|-\.+->|={2,}>|->)\s*([^:]+?)(?:\s*:\s*(.*))?$`)
	flowArrowBasicMermaid = regexp.MustCompile(`^(.+?)\s*(-{2,}>|-\.+->|={2,}>|->)\s*(.+)$`)
)

func (p *parser) flow(n int, lines []Line) {
	aliases := map[string]string{}     // id -> display label
	nodeTone := map[string]element{}   // canonical label -> tone/badge from declaration
	nodeIdx := map[string]int{}        // canonical label -> index in p.d.nodes
	inGroup := map[int]int{}           // node index -> group index
	var explicitGroups []struct {
		line    int
		elem    element
		label   string
		members []string
	}
	var subgraphStack []int // stack of group indices; nested subgraphs fold into outermost group

	addRawNode := func(line int, canon string, elem element) int {
		canon = cleanLabel(canon)
		if canon == "" {
			return -1
		}
		if elem.tone != neutral || elem.badge > 0 {
			nodeTone[canon] = elem
		}
		idx, exists := nodeIdx[canon]
		if !exists {
			if len(p.d.nodes) >= maxNodes {
				if len(p.d.nodes) == maxNodes {
					p.fail(line, "a flow diagram has at most %d nodes", maxNodes)
				}
				return -1
			}
			e := element{line: line, label: canon}
			if prev, ok := nodeTone[canon]; ok {
				e.tone, e.badge = prev.tone, prev.badge
			}
			idx = len(p.d.nodes)
			p.d.nodes = append(p.d.nodes, e)
			nodeIdx[canon] = idx
		} else if elem.tone != neutral || elem.badge > 0 {
			p.d.nodes[idx].tone = elem.tone
			if elem.badge > 0 {
				p.d.nodes[idx].badge = elem.badge
			}
		}

		if len(subgraphStack) > 0 {
			outerGroup := subgraphStack[0]
			if _, assigned := inGroup[idx]; !assigned && outerGroup >= 0 && outerGroup < len(p.d.groups) {
				inGroup[idx] = outerGroup
				p.d.groups[outerGroup].members = append(p.d.groups[outerGroup].members, idx)
			}
		}
		return idx
	}

	ensureNode := func(line int, raw string) int {
		id, label, elem := parseFlowNodeToken(p, line, raw)
		if id != "" && label != "" {
			aliases[id] = label
		}
		canon := label
		if canon == "" {
			if mapped, ok := aliases[id]; ok {
				canon = mapped
			} else {
				canon = id
			}
		}
		return addRawNode(line, canon, elem)
	}

	for _, l := range lines {
		raw := strings.TrimSuffix(l.Text, ";")
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		lower := strings.ToLower(raw)

		// Skip Mermaid styling/directive lines so GitHub Mermaid blocks render cleanly
		if strings.HasPrefix(lower, "classdef ") || strings.HasPrefix(lower, "class ") ||
			strings.HasPrefix(lower, "style ") || strings.HasPrefix(lower, "linkstyle ") ||
			strings.HasPrefix(lower, "click ") {
			continue
		}
		if strings.HasPrefix(lower, "flowchart ") || strings.HasPrefix(lower, "graph ") ||
			strings.HasPrefix(lower, "direction ") {
			fields := strings.Fields(lower)
			if len(fields) >= 2 && (fields[1] == "td" || fields[1] == "tb") {
				p.d.topDown = true
			} else if len(fields) >= 2 && fields[1] == "lr" {
				p.d.topDown = false
			}
			continue
		}

		// Mermaid `subgraph` / `end`
		if lower == "end" {
			if len(subgraphStack) > 0 {
				subgraphStack = subgraphStack[:len(subgraphStack)-1]
			}
			continue
		}
		if m := subgraphRE.FindStringSubmatch(raw); m != nil {
			if len(subgraphStack) > 0 {
				// Fold nested subgraph into outermost group cleanly
				subgraphStack = append(subgraphStack, subgraphStack[0])
				continue
			}
			outerElem, rest := p.extractMarker(l.N, strings.TrimSpace(m[1]))
			title := parseSubgraphTitle(rest)
			innerElem, cleanTitle := p.extractMarker(l.N, title)
			elem := outerElem
			if elem.tone == neutral && innerElem.tone != neutral {
				elem.tone = innerElem.tone
			}
			if elem.badge == 0 && innerElem.badge > 0 {
				elem.badge = innerElem.badge
			}
			if len(p.d.groups) < maxGroups {
				elem.label = cleanLabel(cleanTitle)
				if elem.label == "" {
					elem.label = "Group"
				}
				gi := len(p.d.groups)
				p.d.groups = append(p.d.groups, group{element: elem})
				subgraphStack = append(subgraphStack, gi)
			} else {
				subgraphStack = append(subgraphStack, -1)
			}
			continue
		}

		// Short `group Name: A, B` (supports marker on group name or line end)
		if m := groupRE.FindStringSubmatch(raw); m != nil {
			elem, rest := p.extractMarker(l.N, raw)
			if gm := groupRE.FindStringSubmatch(rest); gm != nil {
				nameElem, cleanName := p.extractMarker(l.N, strings.TrimSpace(gm[1]))
				if elem.tone == neutral && nameElem.tone != neutral {
					elem.tone = nameElem.tone
				}
				if elem.badge == 0 && nameElem.badge > 0 {
					elem.badge = nameElem.badge
				}
				var members []string
				for _, part := range strings.Split(gm[2], ",") {
					if part = strings.TrimSpace(part); part != "" {
						members = append(members, part)
					}
				}
				explicitGroups = append(explicitGroups, struct {
					line    int
					elem    element
					label   string
					members []string
				}{line: l.N, elem: elem, label: cleanLabel(cleanName), members: members})
				continue
			}
		}

		// Edges: Mermaid pipe (`A -->|lbl| B`), inline (`A -- lbl --> B`), or basic (`A -> B: lbl`)
		if fromRaw, toRaw, labelRaw, dashed, ok := parseFlowEdge(raw, p.mermaidMode); ok {
			elem, cleanEdgeLabel := p.extractMarker(l.N, labelRaw)
			if cleanEdgeLabel == "" {
				// Also check marker after target node (e.g. `A -> B !1`)
				te, trimmedTo := p.extractMarker(l.N, toRaw)
				if te.tone != neutral || te.badge > 0 {
					elem.tone, elem.badge = te.tone, te.badge
					toRaw = trimmedTo
				}
			}
			fromIdx := ensureNode(l.N, fromRaw)
			toIdx := ensureNode(l.N, toRaw)
			if fromIdx < 0 || toIdx < 0 || fromIdx == toIdx {
				continue
			}
			if len(p.d.edges) >= maxEdges {
				if len(p.d.edges) == maxEdges {
					p.fail(l.N, "a flow diagram has at most %d edges", maxEdges)
				}
				continue
			}
			elem.label = cleanLabel(cleanEdgeLabel)
			p.d.edges = append(p.d.edges, edge{element: elem, from: fromIdx, to: toIdx, dashed: dashed})
			continue
		}

		// Short alias `id = Label` (insert directly without re-parsing Label as Mermaid node shape)
		if m := aliasRE.FindStringSubmatch(raw); m != nil && !strings.ContainsAny(m[1], "[](){}") {
			elem, rest := p.extractMarker(l.N, strings.TrimSpace(m[2]))
			lbl := cleanLabel(rest)
			if lbl != "" {
				aliases[strings.TrimSpace(m[1])] = lbl
				addRawNode(l.N, lbl, elem)
			}
			continue
		}

		// Standalone node declaration (`A[Label]`, `Node !1`, etc.)
		ensureNode(l.N, raw)
	}

	// Resolve short `group Name: A, B` declarations
	for _, eg := range explicitGroups {
		if len(p.d.groups) >= maxGroups {
			break
		}
		g := group{element: eg.elem}
		g.label = eg.label
		gi := len(p.d.groups)
		for _, name := range eg.members {
			canon := name
			if mapped, ok := aliases[name]; ok {
				canon = mapped
			}
			canon = cleanLabel(canon)
			if idx, ok := nodeIdx[canon]; ok {
				if _, already := inGroup[idx]; !already {
					inGroup[idx] = gi
					g.members = append(g.members, idx)
				}
			}
		}
		if len(g.members) > 0 {
			p.d.groups = append(p.d.groups, g)
		}
	}

	// Remove empty groups (e.g. subgraphs with no nodes)
	var nonEmpty []group
	for _, g := range p.d.groups {
		if len(g.members) > 0 {
			nonEmpty = append(nonEmpty, g)
		}
	}
	p.d.groups = nonEmpty

	if len(p.d.nodes) == 0 && len(p.errs) == 0 {
		p.fail(n, "flow diagram needs at least one node")
	}
}

func parseFlowEdge(raw string, mermaidMode bool) (from, to, label string, dashed, ok bool) {
	if m := flowArrowPipe.FindStringSubmatch(raw); m != nil {
		arrow := m[2]
		dashed = strings.HasPrefix(arrow, "-.") || (!mermaidMode && arrow == "-->")
		return strings.TrimSpace(m[1]), strings.TrimSpace(m[4]), strings.TrimSpace(m[3]), dashed, true
	}
	if m := flowArrowLabel.FindStringSubmatch(raw); m != nil {
		lbl := m[2]
		if m[3] != "" {
			lbl = m[3]
			dashed = true
		} else if m[4] != "" {
			lbl = m[4]
		}
		return strings.TrimSpace(m[1]), strings.TrimSpace(m[5]), strings.TrimSpace(lbl), dashed, true
	}
	if mermaidMode {
		if m := flowArrowBasicMermaid.FindStringSubmatch(raw); m != nil {
			arrow := m[2]
			dashed = strings.HasPrefix(arrow, "-.")
			return strings.TrimSpace(m[1]), strings.TrimSpace(m[3]), "", dashed, true
		}
		return "", "", "", false, false
	}
	if m := flowArrowBasic.FindStringSubmatch(raw); m != nil {
		arrow := m[2]
		dashed = strings.HasPrefix(arrow, "-.") || arrow == "-->"
		return strings.TrimSpace(m[1]), strings.TrimSpace(m[3]), strings.TrimSpace(m[4]), dashed, true
	}
	return "", "", "", false, false
}

// parseFlowNodeToken handles `A["Label"]`, `A[Label]`, `A(Label)`, `A{Label}`, `A((Label))`,
// `A([Label])`, `A[(Label)]`, optional `:::className`, and trailing `!`/`?`/`+` tone markers.
func parseFlowNodeToken(p *parser, line int, raw string) (id, label string, elem element) {
	s := strings.TrimSpace(raw)
	// Strip Mermaid class shorthand `:::cls`
	if idx := strings.Index(s, ":::"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	elem, s = p.extractMarker(line, s)

	// Match Mermaid shape wrappers on an identifier prefix
	wrappers := [][2]string{
		{"([", "])"},
		{"[(", ")]"},
		{"((", "))"},
		{"[[", "]]"},
		{"[", "]"},
		{"(", ")"},
		{"{", "}"},
	}
	for _, w := range wrappers {
		if open := strings.Index(s, w[0]); open > 0 && strings.HasSuffix(s, w[1]) {
			candID := strings.TrimSpace(s[:open])
			if !strings.ContainsAny(candID, " \t") {
				inner := s[open+len(w[0]) : len(s)-len(w[1])]
				inner = strings.TrimSpace(inner)
				if len(inner) >= 2 && ((inner[0] == '"' && inner[len(inner)-1] == '"') || (inner[0] == '\'' && inner[len(inner)-1] == '\'')) {
					inner = inner[1 : len(inner)-1]
				}
				innerElem, trimmed := p.extractMarker(line, inner)
				if elem.tone == neutral && innerElem.tone != neutral {
					elem.tone = innerElem.tone
				}
				if elem.badge == 0 && innerElem.badge > 0 {
					elem.badge = innerElem.badge
				}
				return candID, cleanLabel(trimmed), elem
			}
		}
	}
	return s, "", elem
}

func parseSubgraphTitle(rest string) string {
	rest = strings.TrimSpace(rest)
	// `id [Display Title]`
	if open := strings.IndexByte(rest, '['); open >= 0 && strings.HasSuffix(rest, "]") {
		rest = strings.TrimSpace(rest[open+1 : len(rest)-1])
	}
	if len(rest) >= 2 && ((rest[0] == '"' && rest[len(rest)-1] == '"') || (rest[0] == '\'' && rest[len(rest)-1] == '\'')) {
		rest = rest[1 : len(rest)-1]
	}
	return rest
}

const (
	nodeMinWidth  = 80.0
	nodeMinHeight = 36.0
	nodeWidth     = 150.0
	edgeWidth     = 130.0
	flowRowGap    = 26.0
	groupTitlePad = 6.0
)

var groupStyle = style{12, 650, 15}

type flowView struct {
	g            graph
	names, texts []wrapped
	titles       []wrapped
}

func (d *Diagram) flowView(f *Font) *flowView {
	v := &flowView{}
	for _, e := range d.nodes {
		name := f.measure(e, nodeWidth, nameStyle)
		v.names = append(v.names, name)
		w := max(nodeMinWidth, name.width+2*boxPadX)
		h := max(nodeMinHeight, float64(len(name.lines))*nameStyle.leading+2*boxPadY)
		if d.topDown {
			v.g.nodes = append(v.g.nodes, point{h, w})
		} else {
			v.g.nodes = append(v.g.nodes, point{w, h})
		}
		v.g.group = append(v.g.group, -1)
	}
	for _, e := range d.edges {
		v.g.edges = append(v.g.edges, [2]int{e.from, e.to})
		text := f.measure(e.element, edgeWidth, textStyle)
		v.texts = append(v.texts, text)
		size := point{text.width, float64(len(text.lines)) * textStyle.leading}
		if text.lines == nil && e.badge > 0 {
			size = point{2 * badgeRadius, 2 * badgeRadius}
		}
		if d.topDown {
			size = point{size.y, size.x}
		}
		v.g.labels = append(v.g.labels, size)
	}
	for gi, gr := range d.groups {
		for _, m := range gr.members {
			v.g.group[m] = gi
		}
	}
	v.g.groups = len(d.groups)
	return v
}

func (v *flowView) geometry(f *Font, d *Diagram) geometry {
	if len(d.nodes) == 0 {
		return geometry{}
	}
	l := layout(&v.g)
	geo := l.fit(flowRowGap, nil, d.topDown)
	if len(d.groups) > 0 {
		v.titles = make([]wrapped, len(d.groups))
		titles := make([]float64, len(d.groups))
		for i, gr := range d.groups {
			groupW := geo.groups[i].w()
			if d.topDown {
				groupW = geo.groups[i].h()
			}
			v.titles[i] = f.measure(gr.element, max(80, groupW-2*groupTitlePad), groupStyle)
			titles[i] = float64(len(v.titles[i].lines))*groupStyle.leading + 2*groupTitlePad
		}
		rowGap := flowRowGap
		if !d.topDown {
			rowGap = max(flowRowGap, slices.Max(titles)+groupPadY+8)
		}
		geo = l.fit(rowGap, titles, d.topDown)
	}
	if d.topDown {
		geo = transposeGeometry(geo)
	}
	return geo
}

func transposeGeometry(g geometry) geometry {
	swapR := func(r rect) rect {
		if r == (rect{}) {
			return r
		}
		return rect{r.y0, r.x0, r.y1, r.x1}
	}
	out := geometry{
		nodes:  make([]rect, len(g.nodes)),
		labels: make([]rect, len(g.labels)),
		groups: make([]rect, len(g.groups)),
		paths:  make([][]point, len(g.paths)),
	}
	for i, r := range g.nodes {
		out.nodes[i] = swapR(r)
	}
	for i, r := range g.labels {
		out.labels[i] = swapR(r)
	}
	for i, r := range g.groups {
		out.groups[i] = swapR(r)
	}
	for i, p := range g.paths {
		out.paths[i] = make([]point, len(p))
		for k, pt := range p {
			out.paths[i][k] = point{pt.y, pt.x}
		}
	}
	return out
}

func (d *Diagram) drawFlow(f *Font) string {
	v := d.flowView(f)
	geo := v.geometry(f, d)

	lo, hi := point{math.Inf(1), math.Inf(1)}, point{math.Inf(-1), math.Inf(-1)}
	grow := func(r rect) {
		lo = point{min(lo.x, r.x0), min(lo.y, r.y0)}
		hi = point{max(hi.x, r.x1), max(hi.y, r.y1)}
	}
	growAll := func(rs []rect) {
		for _, r := range rs {
			if r != (rect{}) {
				grow(r)
			}
		}
	}
	growAll(geo.nodes)
	growAll(geo.groups)
	growAll(geo.labels)
	for _, p := range geo.paths {
		for _, q := range p {
			grow(rect{q.x, q.y, q.x, q.y})
		}
	}
	if len(d.nodes) == 0 {
		lo, hi = point{}, point{}
	}
	dx, dy := margin-lo.x, margin-lo.y
	at := func(r rect) rect { return rect{r.x0 + dx, r.y0 + dy, r.x1 + dx, r.y1 + dy} }
	width := hi.x - lo.x + 2*margin

	var used [4]bool
	cv := &canvas{}
	for i, gr := range d.groups {
		r := at(geo.groups[i])
		t := gr.tone
		used[t] = true
		cv.printf(`<g class="%s"><rect class="dg-group" x="%s" y="%s" width="%s" height="%s" rx="10"/>`, toneClass[t], num(r.x0), num(r.y0), num(r.w()), num(r.h()))
		title := v.titles[i]
		y := r.y0 + groupTitlePad + groupStyle.size
		cv.text(r.x0+groupTitlePad, y, title.lines, groupStyle, "start", "dg-group-name")
		if gr.badge > 0 {
			last := f.Width(title.lines[len(title.lines)-1], groupStyle.size, groupStyle.weight)
			cv.badge(r.x0+groupTitlePad+last+badgeSpace-badgeRadius, y+float64(len(title.lines)-1)*groupStyle.leading-4, gr.badge)
		}
		cv.b.WriteString(`</g>`)
	}
	for i, e := range d.edges {
		t := e.tone
		used[t] = true
		p := slices.Clone(geo.paths[i])
		for k := range p {
			p[k] = point{p[k].x + dx, p[k].y + dy}
		}
		cv.printf(`<g class="%s">`, toneClass[t])
		cv.arrow(p, e.dashed)
		if r := geo.labels[i]; r != (rect{}) {
			r = at(r)
			if text := v.texts[i]; text.lines != nil {
				cv.label(f, e.element, text, (r.x0+r.x1)/2, r.y0+textStyle.size, textStyle)
			} else {
				cv.badge((r.x0+r.x1)/2, (r.y0+r.y1)/2, e.badge)
			}
		}
		cv.b.WriteString(`</g>`)
	}
	for i, e := range d.nodes {
		r, name := at(geo.nodes[i]), v.names[i]
		t := e.tone
		used[t] = true
		cv.printf(`<g class="%s"><rect class="dg-box" x="%s" y="%s" width="%s" height="%s" rx="6"/>`, toneClass[t], num(r.x0), num(r.y0), num(r.w()), num(r.h()))
		first := r.y0 + (r.h()-float64(len(name.lines))*nameStyle.leading)/2 + nameStyle.size
		cv.text((r.x0+r.x1)/2, first, name.lines, nameStyle, "middle", "dg-name")
		if e.badge > 0 {
			cv.badge(r.x1-2, r.y0+2, e.badge)
		}
		cv.b.WriteString(`</g>`)
	}
	height := cv.legend(f, used, hi.y+dy+6, width) + margin
	return cv.svg(d.title, width, height)
}

func (c *canvas) arrow(p []point, dashed bool) {
	if len(p) < 2 {
		return
	}
	if n := len(p); n > 2 && math.Hypot(p[n-1].x-p[n-2].x, p[n-1].y-p[n-2].y) < arrowHead+2 {
		p = append(p[:n-2], p[n-1])
	}
	tip, from := p[len(p)-1], p[len(p)-2]
	length := math.Hypot(tip.x-from.x, tip.y-from.y)
	if length == 0 {
		return
	}
	ux, uy := (tip.x-from.x)/length, (tip.y-from.y)/length
	base := point{tip.x - ux*arrowHead, tip.y - uy*arrowHead}
	var d strings.Builder
	for i, q := range p[:len(p)-1] {
		cmd := "L"
		if i == 0 {
			cmd = "M"
		}
		fmt.Fprintf(&d, "%s%s %s", cmd, num(q.x), num(q.y))
	}
	fmt.Fprintf(&d, "L%s %s", num(base.x), num(base.y))
	c.printf(`<path class="dg-line" d="%s" fill="none"%s/>`, d.String(), dash(dashed))
	c.printf(`<path class="dg-head" d="M%s %sL%s %sL%s %sZ"/>`, num(tip.x), num(tip.y),
		num(base.x-uy*4), num(base.y+ux*4), num(base.x+uy*4), num(base.y-ux*4))
}
