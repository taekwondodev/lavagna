package review

import (
	"fmt"
	"html"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/taekwondodev/lavagna/internal/diagram"
	"github.com/taekwondodev/lavagna/internal/highlight"
	"github.com/taekwondodev/lavagna/internal/page"
)

var (
	diagramFontOnce sync.Once
	diagramFont     *diagram.Font
)

func loadDiagramFont() *diagram.Font {
	diagramFontOnce.Do(func() {
		b, err := fs.ReadFile(page.Assets, page.Font)
		if err != nil {
			return
		}
		f, err := diagram.ParseFont(b)
		if err == nil {
			diagramFont = f
		}
	})
	return diagramFont
}

func loadDocs(cwd, repoRoot string, targets []string, stdin io.Reader) ([]DocView, error) {
	var docs []DocView
	stdinUsed := false
	for i, target := range targets {
		var (
			raw     []byte
			relPath string
			err     error
		)
		if target == "-" {
			if stdinUsed {
				continue
			}
			stdinUsed = true
			raw, err = readStdinBounded(stdin)
			if err != nil {
				return nil, err
			}
			relPath = "stdin.md"
		} else {
			info, statErr := os.Stat(target)
			if statErr != nil {
				return nil, statErr
			}
			if info.Size() > MaxDocBytes {
				return nil, fmt.Errorf("%s exceeds %d bytes", target, MaxDocBytes)
			}
			raw, err = os.ReadFile(target)
			if err != nil {
				return nil, err
			}
			relPath = displayPath(cwd, repoRoot, target)
		}
		doc := RenderMarkdown(fmt.Sprintf("doc-%d", i+1), relPath, string(raw))
		docs = append(docs, doc)
	}
	return docs, nil
}

func displayPath(cwd, repoRoot, abs string) string {
	base := repoRoot
	if base == "" {
		base = cwd
	}
	if base != "" {
		if rel, err := filepath.Rel(base, abs); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(abs)
}

var (
	headingRE       = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	headingIDRE     = regexp.MustCompile(`\s*\{#?id="([a-z0-9][a-z0-9_-]{0,39})"\}\s*$`)
	optionItemRE    = regexp.MustCompile(`^[-*]\s+\[([a-zA-Z0-9][a-zA-Z0-9_-]{0,39})\]\s+(.*)$`)
	orderedItemRE   = regexp.MustCompile(`^(\s*)\d+[.)]\s+(.*)$`)
	unorderedItemRE = regexp.MustCompile(`^(\s*)[-+*]\s+(.*)$`)
	alertRE         = regexp.MustCompile(`^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(.*)$`)
	tableSepCellRE  = regexp.MustCompile(`^:?-{3,}:?$`)
)

func isHR(line string) bool {
	s := strings.TrimSpace(line)
	if len(s) < 3 {
		return false
	}
	ch := s[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	count := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ch {
			count++
		} else if s[i] != ' ' && s[i] != '\t' {
			return false
		}
	}
	return count >= 3
}

// RenderMarkdown converts standard GFM/CommonMark into safe HTML with source-line
// mapping (`data-line-start`, `data-line-end`), TOC entries, native SVG diagrams
// for fenced mermaid/flow/sequence blocks, and optional interactive decision lists.
func RenderMarkdown(id, filePath, src string) DocView {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	lines := strings.Split(src, "\n")

	var (
		out       strings.Builder
		toc       []TOCEntry
		decisions []DocChoice
		slugs     = map[string]int{}
		decIDs    = map[string]int{}
		title     = ""
		lastHead  = struct {
			id    string
			title string
		}{}
	)

	makeSlug := func(text string) string {
		var b strings.Builder
		prevDash := false
		for _, r := range strings.ToLower(text) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
				prevDash = false
			} else if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
		s := strings.Trim(b.String(), "-")
		if s == "" {
			s = "section"
		}
		if n := slugs[s]; n > 0 {
			slugs[s] = n + 1
			return fmt.Sprintf("%s-%d", s, n+1)
		}
		slugs[s] = 1
		return s
	}

	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			i++
			continue
		}

		// Fenced code block or native diagram (``` or ~~~)
		if fenceChar, fenceLen, info, ok := parseFenceOpen(trimmed); ok {
			startLine := i + 1
			i++
			var body []string
			for i < len(lines) {
				if isFenceClose(strings.TrimSpace(lines[i]), fenceChar, fenceLen) {
					i++
					break
				}
				body = append(body, lines[i])
				i++
			}
			endLine := i
			renderFence(&out, info, body, startLine, endLine)
			continue
		}

		// Heading
		if m := headingRE.FindStringSubmatch(line); m != nil {
			level := len(m[1])
			rawText := strings.TrimSpace(strings.TrimRight(m[2], "# \t"))
			explicitID := ""
			if idm := headingIDRE.FindStringSubmatch(rawText); idm != nil {
				explicitID = idm[1]
				rawText = strings.TrimSpace(rawText[:len(rawText)-len(idm[0])])
			}
			slug := ""
			if explicitID != "" {
				if n := slugs[explicitID]; n > 0 {
					slugs[explicitID] = n + 1
					slug = fmt.Sprintf("%s-%d", explicitID, n+1)
				} else {
					slugs[explicitID] = 1
					slug = explicitID
				}
			} else {
				slug = makeSlug(rawText)
			}
			domID := "md-h-" + slug
			if title == "" && level <= 2 {
				title = rawText
			}
			lastHead.id = slug
			lastHead.title = rawText
			lineNo := i + 1
			toc = append(toc, TOCEntry{ID: domID, Level: level, Text: rawText, Line: lineNo})
			fmt.Fprintf(&out, `<h%d id="%s" class="md-block" data-line-start="%d" data-line-end="%d">%s</h%d>`+"\n",
				level, html.EscapeString(domID), lineNo, lineNo, renderInline(rawText), level)
			i++
			continue
		}

		// Horizontal rule
		if isHR(line) {
			out.WriteString("<hr>\n")
			i++
			continue
		}

		// Blockquote (supports GitHub alerts [!NOTE] / [!WARNING] / etc.)
		if strings.HasPrefix(trimmed, ">") {
			startLine := i + 1
			var qLines []string
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if !strings.HasPrefix(t, ">") {
					break
				}
				q := strings.TrimPrefix(t, ">")
				q = strings.TrimPrefix(q, " ")
				qLines = append(qLines, q)
				i++
			}
			endLine := i
			renderBlockquote(&out, qLines, startLine, endLine)
			continue
		}

		// GFM Table
		if i+1 < len(lines) && isTableRow(line) && isTableSeparator(lines[i+1]) {
			startLine := i + 1
			headerCells := splitTableRow(line)
			aligns := parseTableAligns(lines[i+1])
			i += 2
			var rows [][]string
			for i < len(lines) && isTableRow(lines[i]) {
				rows = append(rows, splitTableRow(lines[i]))
				i++
			}
			endLine := i
			renderTable(&out, headerCells, aligns, rows, startLine, endLine)
			continue
		}

		// Interactive grilling decision list: 2..6 consecutive `- [opt-id] Label` items
		if optionItemRE.MatchString(trimmed) {
			startIdx := i
			opts, nextIdx := parseDecisionOptions(lines, i)
			if len(opts) >= 2 && len(opts) <= 6 {
				decID := lastHead.id
				if decID == "" {
					decID = fmt.Sprintf("decision-%d", len(decisions)+1)
				}
				// Ensure unique decision ID in O(1) amortized time
				if n := decIDs[decID]; n > 0 {
					for {
						n++
						cand := fmt.Sprintf("%s-%d", decID, n)
						if decIDs[cand] == 0 {
							decIDs[decID] = n
							decID = cand
							break
						}
					}
				}
				decIDs[decID] = 1
				dec := DocChoice{
					ID:      decID,
					Title:   lastHead.title,
					Line:    startIdx + 1,
					Options: opts,
				}
				decisions = append(decisions, dec)
				renderDecisionBlock(&out, dec, startIdx+1, nextIdx)
				i = nextIdx
				continue
			}
		}

		// Unordered or ordered list (with nesting and task checkboxes)
		if unorderedItemRE.MatchString(line) || orderedItemRE.MatchString(line) {
			nextIdx := renderList(&out, lines, i)
			i = nextIdx
			continue
		}

		// Paragraph
		startLine := i + 1
		var pLines []string
		for i < len(lines) {
			l := lines[i]
			t := strings.TrimSpace(l)
			if t == "" || headingRE.MatchString(l) || isHR(l) || strings.HasPrefix(t, ">") ||
				unorderedItemRE.MatchString(l) || orderedItemRE.MatchString(l) {
				break
			}
			if _, _, _, ok := parseFenceOpen(t); ok {
				break
			}
			if i+1 < len(lines) && isTableRow(l) && isTableSeparator(lines[i+1]) {
				break
			}
			pLines = append(pLines, t)
			i++
		}
		endLine := i
		if len(pLines) > 0 {
			fmt.Fprintf(&out, `<p class="md-block" data-line-start="%d" data-line-end="%d">%s</p>`+"\n",
				startLine, endLine, renderInline(strings.Join(pLines, " ")))
		}
	}

	if title == "" {
		title = filepath.Base(filePath)
	}
	return DocView{
		ID:        id,
		Path:      filePath,
		Title:     title,
		HTML:      out.String(),
		TOC:       toc,
		Decisions: decisions,
		Lines:     len(lines),
	}
}

func parseFenceOpen(trimmed string) (byte, int, string, bool) {
	if len(trimmed) < 3 {
		return 0, 0, "", false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, "", false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	info := strings.TrimSpace(trimmed[n:])
	if ch == '`' && strings.ContainsRune(info, '`') {
		return 0, 0, "", false
	}
	return ch, n, info, true
}

func isFenceClose(trimmed string, ch byte, minLen int) bool {
	if len(trimmed) < minLen || trimmed[0] != ch {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

func renderFence(out *strings.Builder, info string, body []string, startLine, endLine int) {
	lang, rest, _ := strings.Cut(strings.TrimSpace(info), " ")
	langLower := strings.ToLower(lang)

	var diagErr string
	if diagram.Kind(langLower) {
		if f := loadDiagramFont(); f != nil {
			dlines := make([]diagram.Line, 0, len(body))
			for idx, text := range body {
				dlines = append(dlines, diagram.Line{N: startLine + 1 + idx, Text: text})
			}
			d, errs := diagram.Parse(langLower, strings.TrimSpace(rest), startLine, dlines)
			if len(errs) == 0 && d != nil {
				svg := d.SVG(f)
				fmt.Fprintf(out, `<figure class="md-block diagram" data-line-start="%d" data-line-end="%d">`, startLine, endLine)
				if title := d.Title(); title != "" {
					fmt.Fprintf(out, `<figcaption class="diagram-caption">%s</figcaption>`, html.EscapeString(title))
				}
				out.WriteString(`<div class="hscroll-frame diagram-frame"><div class="hscroll-view diagram-scroll">`)
				out.WriteString(svg)
				out.WriteString("</div></div></figure>\n")
				return
			}
			if len(errs) > 0 {
				diagErr = fmt.Sprintf("L%d: %s", errs[0].Line, errs[0].Msg)
			}
		}
	}

	code := strings.Join(body, "\n")
	hlLines := highlight.Lines(highlight.LangToFile(lang), code)
	fmt.Fprintf(out, `<div class="md-block md-code" data-line-start="%d" data-line-end="%d">`, startLine, endLine)
	if diagErr != "" {
		fmt.Fprintf(out, `<div class="diagram-error">Diagram not rendered (%s)</div>`, html.EscapeString(diagErr))
	}
	if lang != "" {
		fmt.Fprintf(out, `<div class="md-code-lang">%s</div>`, html.EscapeString(lang))
	}
	out.WriteString(`<div class="hscroll-frame md-code-frame"><pre class="hscroll-view"><code>`)
	for idx, l := range hlLines {
		if idx > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(l)
	}
	out.WriteString("</code></pre></div></div>\n")
}

func renderBlockquote(out *strings.Builder, qLines []string, startLine, endLine int) {
	if len(qLines) == 0 {
		return
	}
	if m := alertRE.FindStringSubmatch(strings.TrimSpace(qLines[0])); m != nil {
		kind := strings.ToLower(m[1])
		var body []string
		if m[2] != "" {
			body = append(body, m[2])
		}
		body = append(body, qLines[1:]...)
		fmt.Fprintf(out, `<aside class="md-block md-callout callout-%s" data-line-start="%d" data-line-end="%d"><div class="callout-title">%s</div><p>%s</p></aside>`+"\n",
			kind, startLine, endLine, html.EscapeString(m[1]), renderInline(strings.TrimSpace(strings.Join(body, " "))))
		return
	}
	fmt.Fprintf(out, `<blockquote class="md-block" data-line-start="%d" data-line-end="%d"><p>%s</p></blockquote>`+"\n",
		startLine, endLine, renderInline(strings.TrimSpace(strings.Join(qLines, " "))))
}

func isTableRow(line string) bool {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	return strings.IndexByte(t, '|') >= 0
}

func splitTableRow(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	parts := strings.Split(t, "|")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

func isTableSeparator(line string) bool {
	cells := splitTableRow(line)
	if len(cells) < 2 {
		return false
	}
	for _, c := range cells {
		if !tableSepCellRE.MatchString(c) {
			return false
		}
	}
	return true
}

func parseTableAligns(line string) []string {
	cells := splitTableRow(line)
	out := make([]string, len(cells))
	for i, c := range cells {
		left := strings.HasPrefix(c, ":")
		right := strings.HasSuffix(c, ":")
		switch {
		case left && right:
			out[i] = "center"
		case right:
			out[i] = "right"
		default:
			out[i] = "left"
		}
	}
	return out
}

func renderTable(out *strings.Builder, header []string, aligns []string, rows [][]string, startLine, endLine int) {
	fmt.Fprintf(out, `<div class="md-block md-table" data-line-start="%d" data-line-end="%d"><div class="hscroll-frame md-table-frame"><div class="hscroll-view md-table-scroll"><table><thead><tr>`, startLine, endLine)
	for i, h := range header {
		align := ""
		if i < len(aligns) && aligns[i] != "left" {
			align = fmt.Sprintf(` class="align-%s"`, aligns[i])
		}
		fmt.Fprintf(out, `<th%s>%s</th>`, align, renderInline(h))
	}
	out.WriteString("</tr></thead><tbody>")
	for _, row := range rows {
		out.WriteString("<tr>")
		for i := range header {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			align := ""
			if i < len(aligns) && aligns[i] != "left" {
				align = fmt.Sprintf(` class="align-%s"`, aligns[i])
			}
			fmt.Fprintf(out, `<td%s>%s</td>`, align, renderInline(cell))
		}
		out.WriteString("</tr>")
	}
	out.WriteString("</tbody></table></div></div></div>\n")
}

func parseDecisionOptions(lines []string, start int) ([]DocChoiceOption, int) {
	var opts []DocChoiceOption
	seen := map[string]bool{}
	i := start
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		m := optionItemRE.FindStringSubmatch(t)
		if m == nil {
			break
		}
		optID := m[1]
		// Do not mistake GFM task checkboxes `[x]` / `[ ]` for decision options!
		if optID == "x" || optID == "X" || seen[optID] {
			return nil, start
		}
		seen[optID] = true
		rest := strings.TrimSpace(m[2])
		recommended := false
		for _, marker := range []string{"{recommended}", "(Recommended)", "(recommended)"} {
			if strings.Contains(rest, marker) {
				recommended = true
				rest = strings.TrimSpace(strings.ReplaceAll(rest, marker, ""))
			}
		}
		label, detail := rest, ""
		if l, d, ok := strings.Cut(rest, " — "); ok {
			label, detail = strings.TrimSpace(l), strings.TrimSpace(d)
		}
		i++
		var extra []string
		for i < len(lines) && (strings.HasPrefix(lines[i], "  ") || strings.HasPrefix(lines[i], "\t")) && strings.TrimSpace(lines[i]) != "" {
			extra = append(extra, strings.TrimSpace(lines[i]))
			i++
		}
		if len(extra) > 0 {
			joined := strings.Join(extra, " ")
			if detail != "" {
				detail += " " + joined
			} else {
				detail = joined
			}
		}
		opts = append(opts, DocChoiceOption{
			ID:          optID,
			Label:       label,
			Detail:      detail,
			Recommended: recommended,
		})
	}
	return opts, i
}

func renderDecisionBlock(out *strings.Builder, dec DocChoice, startLine, endLine int) {
	fmt.Fprintf(out, `<div class="md-block md-decision" data-decision-id="%s" data-line-start="%d" data-line-end="%d">`,
		html.EscapeString(dec.ID), startLine, endLine)
	out.WriteString(`<div class="md-decision-head">Decision · click an option to choose it</div><div class="md-decision-options">`)
	for _, opt := range dec.Options {
		cls := "md-opt-btn"
		if opt.Recommended {
			cls += " recommended"
		}
		fmt.Fprintf(out, `<button type="button" class="%s" data-decision="%s" data-option="%s">`,
			cls, html.EscapeString(dec.ID), html.EscapeString(opt.ID))
		fmt.Fprintf(out, `<span class="md-opt-id">%s</span><span class="md-opt-content"><span class="md-opt-label">%s`,
			html.EscapeString(opt.ID), renderInline(opt.Label))
		if opt.Recommended {
			out.WriteString(` <span class="md-opt-rec">recommended</span>`)
		}
		out.WriteString("</span>")
		if opt.Detail != "" {
			fmt.Fprintf(out, `<span class="md-opt-detail">%s</span>`, renderInline(opt.Detail))
		}
		out.WriteString("</span></button>")
	}
	out.WriteString("</div></div>\n")
}

func renderList(out *strings.Builder, lines []string, start int) int {
	type listFrame struct {
		tag    string
		indent int
	}
	var stack []listFrame
	closeTo := func(indent int) {
		for len(stack) > 0 && stack[len(stack)-1].indent > indent {
			out.WriteString("</" + stack[len(stack)-1].tag + ">\n")
			stack = stack[:len(stack)-1]
		}
	}

	i := start
	for i < len(lines) {
		line := lines[i]
		var indent int
		var tag, body string
		if m := unorderedItemRE.FindStringSubmatch(line); m != nil {
			indent = len(strings.ReplaceAll(m[1], "\t", "  "))
			tag, body = "ul", m[2]
		} else if m := orderedItemRE.FindStringSubmatch(line); m != nil {
			indent = len(strings.ReplaceAll(m[1], "\t", "  "))
			tag, body = "ol", m[2]
		} else {
			break
		}

		if len(stack) == 0 || indent > stack[len(stack)-1].indent {
			out.WriteString("<" + tag + ">\n")
			stack = append(stack, listFrame{tag: tag, indent: indent})
		} else {
			closeTo(indent)
			if len(stack) == 0 || stack[len(stack)-1].tag != tag {
				if len(stack) > 0 {
					out.WriteString("</" + stack[len(stack)-1].tag + ">\n")
					stack = stack[:len(stack)-1]
				}
				out.WriteString("<" + tag + ">\n")
				stack = append(stack, listFrame{tag: tag, indent: indent})
			}
		}

		lineNo := i + 1
		// Check GFM task list item
		prefix := ""
		if strings.HasPrefix(body, "[ ] ") {
			prefix = `<span class="md-chk" aria-hidden="true">☐</span> `
			body = body[4:]
		} else if strings.HasPrefix(body, "[x] ") || strings.HasPrefix(body, "[X] ") {
			prefix = `<span class="md-chk done" aria-hidden="true">☑</span> `
			body = body[4:]
		}
		fmt.Fprintf(out, `<li class="md-block" data-line-start="%d" data-line-end="%d">%s%s</li>`+"\n",
			lineNo, lineNo, prefix, renderInline(strings.TrimSpace(body)))
		i++
	}
	for len(stack) > 0 {
		out.WriteString("</" + stack[len(stack)-1].tag + ">\n")
		stack = stack[:len(stack)-1]
	}
	return i
}

// renderInline safely converts inline Markdown (code, bold, italic, strike, links) into escaped HTML
// in linear O(N) time by batching plain-text spans and memoizing unclosed delimiters.
func renderInline(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	plain := 0
	flush := func(i int) {
		if plain < i {
			b.WriteString(html.EscapeString(s[plain:i]))
		}
	}

	noBacktick := false
	noDblStar := false
	noTilde := false
	noStar := false
	noParen := false
	nextCloseBracket := -1 // cached index of next ']' > i; -2 means none left

	for i := 0; i < len(s); {
		switch s[i] {
		case '`':
			if !noBacktick {
				if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
					flush(i)
					b.WriteString("<code>")
					b.WriteString(html.EscapeString(s[i+1 : i+1+end]))
					b.WriteString("</code>")
					i += end + 2
					plain = i
					continue
				}
				noBacktick = true
			}
		case '[':
			if !noParen && nextCloseBracket != -2 {
				if nextCloseBracket <= i {
					if rel := strings.IndexByte(s[i+1:], ']'); rel >= 0 {
						nextCloseBracket = i + 1 + rel
					} else {
						nextCloseBracket = -2
					}
				}
				if nextCloseBracket > i {
					after := nextCloseBracket + 1
					if after < len(s) && s[after] == '(' {
						if closeParen := strings.IndexByte(s[after+1:], ')'); closeParen >= 0 {
							flush(i)
							label := s[i+1 : nextCloseBracket]
							href := strings.TrimSpace(s[after+1 : after+1+closeParen])
							if isSafeHref(href) {
								fmt.Fprintf(&b, `<a href="%s" target="_blank" rel="noopener noreferrer">%s</a>`,
									html.EscapeString(href), renderInline(label))
							} else {
								b.WriteString(renderInline(label))
							}
							i = after + 1 + closeParen + 1
							plain = i
							continue
						}
						noParen = true
					}
				}
			}
		case '*':
			if i+1 < len(s) && s[i+1] == '*' {
				if !noDblStar {
					if end := strings.Index(s[i+2:], "**"); end > 0 {
						flush(i)
						b.WriteString("<strong>")
						b.WriteString(renderInline(s[i+2 : i+2+end]))
						b.WriteString("</strong>")
						i += end + 4
						plain = i
						continue
					} else if end < 0 {
						noDblStar = true
					}
				}
			} else if !noStar && i+1 < len(s) && s[i+1] != ' ' {
				if end := strings.IndexByte(s[i+1:], '*'); end > 0 {
					flush(i)
					b.WriteString("<em>")
					b.WriteString(renderInline(s[i+1 : i+1+end]))
					b.WriteString("</em>")
					i += end + 2
					plain = i
					continue
				} else if end < 0 {
					noStar = true
				}
			}
		case '~':
			if !noTilde && i+1 < len(s) && s[i+1] == '~' {
				if end := strings.Index(s[i+2:], "~~"); end > 0 {
					flush(i)
					b.WriteString("<del>")
					b.WriteString(renderInline(s[i+2 : i+2+end]))
					b.WriteString("</del>")
					i += end + 4
					plain = i
					continue
				} else if end < 0 {
					noTilde = true
				}
			}
		}
		i++
	}
	flush(len(s))
	return b.String()
}

func isSafeHref(href string) bool {
	l := strings.ToLower(strings.TrimSpace(href))
	if l == "" {
		return false
	}
	if strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "/") {
		return true
	}
	// Relative link without a dangerous scheme
	if !strings.Contains(l, ":") {
		return true
	}
	return false
}
