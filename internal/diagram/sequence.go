package diagram

import (
	"regexp"
	"slices"
	"strings"
)

const (
	maxParticipants  = 12
	maxSequenceLines = 60

	boxPadX, boxPadY = 12.0, 8.0
	boxMinWidth      = 80.0
	nameWidth        = 140.0
	columnGap        = 32.0
	messageWidth     = 200.0
	labelPad         = 16.0
	notePadX         = 10.0
	notePadY         = 5.0
	noteWidth        = 180.0
	loopWidth        = 24.0
	loopHeight       = 14.0
	arrowHead        = 8.0
	stepGap          = 14.0
)

type step struct {
	element
	note     bool
	from, to int
	dashed   bool
}

var (
	seqParticipantRE = regexp.MustCompile(`(?i)^(?:participant|actor)\s+([^\s]+)(?:\s+as\s+(.+))?$`)
	seqMessageRE     = regexp.MustCompile(`^(.+?)\s*(-->>|->>|-->|->|--x|-x|--\)|-\))\s*([^:]+?)(?:\s*:\s*(.*))?$`)
	seqNoteRE        = regexp.MustCompile(`(?i)^note\s+(?:(?:over|right\s+of|left\s+of)\s+)?([^:]+?)\s*:\s*(.*)$`)
)

func (p *parser) sequence(n int, lines []Line) {
	if len(lines) > maxSequenceLines {
		p.fail(lines[maxSequenceLines].N, "a sequence diagram has at most %d lines", maxSequenceLines)
		return
	}

	aliases := map[string]int{} // participant id/name -> index in p.d.participants

	addParticipant := func(line int, id, display string, elem element) int {
		id = strings.TrimSpace(id)
		label := cleanLabel(display)
		if label == "" {
			label = cleanLabel(id)
		}
		if idx, ok := aliases[id]; ok {
			return idx
		}
		if idx := slices.IndexFunc(p.d.participants, func(e element) bool { return e.label == label }); idx >= 0 {
			aliases[id] = idx
			return idx
		}
		if len(p.d.participants) >= maxParticipants {
			if len(p.d.participants) == maxParticipants {
				p.fail(line, "a sequence diagram has at most %d participants", maxParticipants)
			}
			return -1
		}
		elem.line = line
		elem.label = label
		idx := len(p.d.participants)
		p.d.participants = append(p.d.participants, elem)
		aliases[id] = idx
		aliases[label] = idx
		return idx
	}

	// Optional pipe-separated header line in short syntax (`A | B | C`)
	if !p.mermaidMode && len(lines) > 0 && strings.Contains(lines[0].Text, "|") &&
		!seqNoteRE.MatchString(lines[0].Text) && !seqMessageRE.MatchString(lines[0].Text) {
		for _, segment := range strings.Split(lines[0].Text, "|") {
			elem, name := p.extractMarker(lines[0].N, strings.TrimSpace(segment))
			if name != "" {
				addParticipant(lines[0].N, name, name, elem)
			}
		}
		lines = lines[1:]
	}

	for _, l := range lines {
		raw := strings.TrimSpace(strings.TrimSuffix(l.Text, ";"))
		lower := strings.ToLower(raw)
		if raw == "" || lower == "autonumber" || lower == "end" || lower == "else" ||
			strings.HasPrefix(lower, "activate ") || strings.HasPrefix(lower, "deactivate ") ||
			strings.HasPrefix(lower, "loop ") || strings.HasPrefix(lower, "alt ") ||
			strings.HasPrefix(lower, "opt ") || strings.HasPrefix(lower, "par ") ||
			strings.HasPrefix(lower, "and ") || strings.HasPrefix(lower, "else ") ||
			strings.HasPrefix(lower, "rect ") || strings.HasPrefix(lower, "critical ") {
			continue
		}

		elem, rest := p.extractMarker(l.N, raw)
		if m := seqParticipantRE.FindStringSubmatch(rest); m != nil {
			dispElem, disp := p.extractMarker(l.N, strings.TrimSpace(m[2]))
			if elem.tone == neutral && dispElem.tone != neutral {
				elem.tone = dispElem.tone
			}
			if elem.badge == 0 && dispElem.badge > 0 {
				elem.badge = dispElem.badge
			}
			addParticipant(l.N, m[1], disp, elem)
			continue
		}
		if m := seqNoteRE.FindStringSubmatch(rest); m != nil {
			target := strings.TrimSpace(strings.Split(m[1], ",")[0])
			from := addParticipant(l.N, target, target, element{})
			if from < 0 {
				continue
			}
			elem.label = cleanLabel(m[2])
			if elem.label == "" {
				continue
			}
			p.d.steps = append(p.d.steps, step{element: elem, note: true, from: from})
			continue
		}

		if m := seqMessageRE.FindStringSubmatch(rest); m != nil {
			fromName := strings.TrimSpace(m[1])
			arrow := m[2]
			toName := strings.TrimSpace(strings.TrimLeft(m[3], "+-"))
			from := addParticipant(l.N, fromName, fromName, element{})
			to := addParticipant(l.N, toName, toName, element{})
			if from < 0 || to < 0 {
				continue
			}
			elem.label = cleanLabel(m[4])
			p.d.steps = append(p.d.steps, step{
				element: elem,
				from:    from,
				to:      to,
				dashed:  strings.HasPrefix(arrow, "--"),
			})
			continue
		}

		p.fail(l.N, "unrecognized sequence line %q", raw)
	}

	if len(p.d.steps) == 0 && len(p.errs) == 0 {
		p.fail(n, "sequence diagram needs at least one message or note")
	}
}

type wrapped struct {
	lines []string
	width float64
}

func (f *Font) measure(e element, width float64, s style) wrapped {
	if e.label == "" {
		return wrapped{}
	}
	lines := f.wrap(e.label, width, s)
	w := f.widest(lines, s)
	if e.badge > 0 {
		last := f.Width(lines[len(lines)-1], s.size, s.weight)
		w = max(w, last+2*badgeSpace)
	}
	return wrapped{lines, w}
}

func (d *Diagram) drawSequence(f *Font) string {
	cols := len(d.participants)
	names := make([]wrapped, cols)
	boxW := make([]float64, cols)
	boxH := 0.0
	for c, e := range d.participants {
		names[c] = f.measure(e, nameWidth, nameStyle)
		boxW[c] = max(boxMinWidth, names[c].width+2*boxPadX)
		boxH = max(boxH, float64(len(names[c].lines))*nameStyle.leading+2*boxPadY)
	}
	labels := make([]wrapped, len(d.steps))
	for k, s := range d.steps {
		if s.note {
			labels[k] = f.measure(s.element, noteWidth, noteStyle)
		} else {
			labels[k] = f.measure(s.element, messageWidth, textStyle)
		}
	}

	x := make([]float64, cols)
	right := 0.0
	for c := range cols {
		x[c] = margin + boxW[c]/2
		if c > 0 {
			x[c] = max(x[c], x[c-1]+boxW[c-1]/2+columnGap+boxW[c]/2)
		}
		for k, s := range d.steps {
			from, to := s.from, s.to
			switch {
			case s.note && from == c:
				x[c] = max(x[c], margin+labels[k].width/2+notePadX)
			case !s.note && from == to && from == c-1:
				x[c] = max(x[c], x[c-1]+loopWidth+8+labels[k].width+labelPad)
			case !s.note && from != to && max(from, to) == c:
				x[c] = max(x[c], x[min(from, to)]+labels[k].width+2*labelPad)
			}
		}
	}
	for c := range cols {
		right = max(right, x[c]+boxW[c]/2)
	}
	for k, s := range d.steps {
		c := s.from
		switch {
		case s.note:
			right = max(right, x[c]+labels[k].width/2+notePadX)
		case s.from == s.to:
			right = max(right, x[c]+loopWidth+8+labels[k].width)
		}
	}
	width := right + margin

	var used [4]bool
	cv := &canvas{}
	top := margin
	bottom := top + boxH
	y := bottom + 18
	var body canvas
	for k, s := range d.steps {
		t := s.tone
		used[t] = true
		l := labels[k]
		lines := float64(len(l.lines))
		body.printf(`<g class="%s">`, toneClass[t])
		from := x[s.from]
		switch {
		case s.note:
			h := lines*noteStyle.leading + 2*notePadY
			w := l.width + 2*notePadX
			rx := 8.0
			if len(l.lines) == 1 {
				rx = h / 2
			}
			body.printf(`<rect class="dg-note" x="%s" y="%s" width="%s" height="%s" rx="%s"/>`, num(from-w/2), num(y), num(w), num(h), num(rx))
			body.label(f, s.element, l, from, y+notePadY+noteStyle.size, noteStyle)
			y += h + stepGap
		case s.from == s.to:
			ya := y + 4
			body.printf(`<path class="dg-line" d="M%s %sh%sv%sH%s" fill="none"%s/>`, num(from), num(ya), num(loopWidth), num(loopHeight), num(from+arrowHead), dash(s.dashed))
			body.head(from, ya+loopHeight, -1)
			if l.lines != nil {
				body.text(from+loopWidth+8, y+textStyle.size, l.lines, textStyle, "start", "dg-text")
				if s.badge > 0 {
					last := f.Width(l.lines[len(l.lines)-1], textStyle.size, textStyle.weight)
					body.badge(from+loopWidth+8+last+badgeSpace-badgeRadius, y+textStyle.size+(lines-1)*textStyle.leading-4, s.badge)
				}
			}
			y = max(ya+loopHeight, y+lines*textStyle.leading) + stepGap
		default:
			to := x[s.to]
			dir := 1.0
			if to < from {
				dir = -1
			}
			ya := y + lines*textStyle.leading + 6
			if l.lines != nil {
				body.label(f, s.element, l, (from+to)/2, y+textStyle.size, textStyle)
			} else {
				ya = y + 4
			}
			body.printf(`<line class="dg-line" x1="%s" y1="%s" x2="%s" y2="%s"%s/>`, num(from), num(ya), num(to-dir*arrowHead), num(ya), dash(s.dashed))
			body.head(to, ya, dir)
			y = ya + stepGap + 4
		}
		body.b.WriteString(`</g>`)
	}
	end := y - stepGap + 8
	for c, e := range d.participants {
		t := e.tone
		used[t] = true
		cv.printf(`<g class="%s"><line class="dg-life" x1="%s" y1="%s" x2="%s" y2="%s"/>`, toneClass[t], num(x[c]), num(bottom), num(x[c]), num(end))
		cv.printf(`<rect class="dg-box" x="%s" y="%s" width="%s" height="%s" rx="6"/>`, num(x[c]-boxW[c]/2), num(top), num(boxW[c]), num(boxH))
		first := top + (boxH-float64(len(names[c].lines))*nameStyle.leading)/2 + nameStyle.size
		cv.text(x[c], first, names[c].lines, nameStyle, "middle", "dg-name")
		if e.badge > 0 {
			cv.badge(x[c]+boxW[c]/2-2, top+2, e.badge)
		}
		cv.b.WriteString(`</g>`)
	}
	cv.b.WriteString(body.b.String())
	height := cv.legend(f, used, end+6, width) + margin
	return cv.svg(d.title, width, height)
}

func (c *canvas) label(f *Font, e element, l wrapped, x, y float64, s style) {
	c.text(x, y, l.lines, s, "middle", "dg-text")
	if e.badge > 0 {
		last := f.Width(l.lines[len(l.lines)-1], s.size, s.weight)
		c.badge(x+last/2+badgeSpace-badgeRadius, y+float64(len(l.lines)-1)*s.leading-4, e.badge)
	}
}

func (c *canvas) head(x, y, dir float64) {
	c.printf(`<path class="dg-head" d="M%s %sL%s %sL%s %sZ"/>`, num(x), num(y), num(x-dir*arrowHead), num(y-4), num(x-dir*arrowHead), num(y+4))
}

func dash(dashed bool) string {
	if dashed {
		return ` stroke-dasharray="5 4"`
	}
	return ""
}
