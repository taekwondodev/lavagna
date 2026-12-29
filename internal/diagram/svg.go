package diagram

import (
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
)

const (
	margin      = 12.0
	badgeRadius = 8.5
	badgeSpace  = 4 + 2*badgeRadius
)

type style struct{ size, weight, leading float64 }

var (
	// The workbench never renders text below 12px; diagrams keep their natural
	// size and scroll horizontally instead of shrinking.
	nameStyle   = style{13, 700, 16}
	textStyle   = style{12, 400, 15}
	noteStyle   = style{12, 650, 15}
	legendStyle = style{12, 400, 15}
)

func num(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}

func (f *Font) wrapMeasured(label string, width float64, s style) (lines []string, maxW, lastW float64) {
	norm := f.normalize(s.weight)
	scale := s.size / f.unitsPerEm
	var line strings.Builder
	units, prev, kerned := 0.0, uint16(0), false

	flushLine := func() {
		lines = append(lines, line.String())
		w := units * scale
		maxW = max(maxW, w)
		lastW = w
		line.Reset()
		units, prev, kerned = 0, 0, false
	}

	for _, word := range strings.Fields(label) {
		if line.Len() > 0 {
			u, p, k := f.measureRune(' ', norm, units, prev, kerned)
			u, p, k = f.measureRun(word, norm, u, p, k)
			if u*scale <= width {
				line.WriteByte(' ')
				line.WriteString(word)
				units, prev, kerned = u, p, k
				continue
			}
			flushLine()
		}
		wu, wp, wk := f.measureRun(word, norm, 0, 0, false)
		if wu*scale <= width {
			line.WriteString(word)
			units, prev, kerned = wu, wp, wk
			continue
		}
		for _, r := range word {
			nu, np, nk := f.measureRune(r, norm, units, prev, kerned)
			if line.Len() > 0 && nu*scale > width {
				flushLine()
				nu, np, nk = f.measureRune(r, norm, 0, 0, false)
			}
			line.WriteRune(r)
			units, prev, kerned = nu, np, nk
		}
	}
	if line.Len() > 0 || len(lines) == 0 {
		flushLine()
	}
	return lines, maxW, lastW
}

type canvas struct {
	b strings.Builder
}

func (c *canvas) printf(format string, args ...any) { fmt.Fprintf(&c.b, format, args...) }

func (c *canvas) text(x, y float64, lines []string, s style, anchor, class string) {
	c.printf(`<text class="%s" x="%s" y="%s" font-size="%s" font-weight="%s" text-anchor="%s">`, class, num(x), num(y), num(s.size), num(s.weight), anchor)
	for i, l := range lines {
		if len(lines) == 1 {
			c.b.WriteString(html.EscapeString(l))
			break
		}
		c.printf(`<tspan x="%s" y="%s">%s</tspan>`, num(x), num(y+float64(i)*s.leading), html.EscapeString(l))
	}
	c.b.WriteString(`</text>`)
}

func (c *canvas) badge(x, y float64, n int) {
	c.printf(`<circle class="dg-badge" cx="%s" cy="%s" r="%s"/><text class="dg-badge-text" x="%s" y="%s" font-size="12" font-weight="800" text-anchor="middle">%d</text>`,
		num(x), num(y), num(badgeRadius), num(x), num(y+4.2), n)
}

func (c *canvas) legend(f *Font, used [4]bool, y, width float64) float64 {
	if !used[change] && !used[risk] && !used[problem] {
		return y
	}
	labels := [4]string{"standard", "new", "risk", "critical"}
	x := margin
	y += legendStyle.leading
	for _, t := range []tone{problem, risk, change, neutral} {
		if !used[t] {
			continue
		}
		w := 18 + 6 + f.Width(labels[t], legendStyle.size, legendStyle.weight)
		if x > margin && x+w > width-margin {
			x, y = margin, y+legendStyle.leading+4
		}
		c.printf(`<g class="%s"><line class="dg-swatch" x1="%s" y1="%s" x2="%s" y2="%s"/></g>`, toneClass[t], num(x), num(y-4), num(x+18), num(y-4))
		c.text(x+24, y, []string{labels[t]}, legendStyle, "start", "dg-legend")
		x += w + 16
	}
	return y + 4
}

func (c *canvas) svg(title string, width, height float64) string {
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" class="diagram-svg" viewBox="0 0 %[1]s %[2]s" width="%[1]s" height="%[2]s" role="img" aria-label="%[3]s">%[4]s</svg>`,
		num(math.Ceil(width)), num(math.Ceil(height)), html.EscapeString(title), c.b.String())
}
