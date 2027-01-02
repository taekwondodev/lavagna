package live

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/taekwondodev/lavagna/internal/cdptest"
	"github.com/taekwondodev/lavagna/internal/review"
)

const longTitle = "Keep lavagna lean, zero-dependency, and readable in narrow Rex splits"

// bigDiffBundle has 18 files, two of them in critical areas, each with a
// hunk taller than its card header, so squashed cards are easy to detect.
func bigDiffBundle() *review.Bundle {
	var b strings.Builder
	paths := []string{"main.go", "internal/auth/token.go"}
	for i := 0; i < 16; i++ {
		paths = append(paths, fmt.Sprintf("internal/mod%d/file%d.go", i%5, i))
	}
	for _, p := range paths {
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,20 +1,20 @@\n", p, p, p, p)
		for i := 1; i <= 10; i++ {
			fmt.Fprintf(&b, " ctx line %d\n", i)
		}
		for i := 1; i <= 10; i++ {
			fmt.Fprintf(&b, "-old value %d\n", i)
		}
		for i := 1; i <= 10; i++ {
			if i == 1 {
				fmt.Fprintf(&b, "+%s\n", strings.Repeat("wide ", 70))
				continue
			}
			fmt.Fprintf(&b, "+new value %d\n", i)
		}
	}
	files := review.ParseUnifiedDiff(b.String())
	review.AnnotateCriticalPaths("", files)
	// A second reason, as docs/agents/review-rules.json listing main.go would add,
	// so card headers carry two risk pills.
	files[0].Risks = append(files[0].Risks, review.Risk{Tag: "critical-path", Why: "main.go"})
	findings := []review.Finding{
		{ID: "F-1", Severity: "hard", Path: "main.go", Line: 3, Title: "Avoid println in production"},
		// Lines outside every hunk and files outside the diff: only the Checklist can show them.
		{ID: "F-2", Severity: "consider", Path: "main.go", Line: 400, Title: "Unchanged helper still logs"},
		{ID: "F-3", Severity: "consider", Path: "internal/auth/token.go", Line: 999, Title: "Token TTL is unchecked"},
		{ID: "F-4", Severity: "consider", Path: "internal/other/x.go", Line: 12, Title: "Caller not updated"},
	}
	diff := &review.DiffView{Range: "main..feature", Files: files}
	review.AttachFindingCounts(diff, findings)
	return &review.Bundle{
		Payload: review.Payload{
			Title:         longTitle,
			TitleExplicit: true,
			Repo:          "demo",
			Branch:        "feat/ui",
			Range:         "main..feature",
			ACs:           []review.ACItem{{ID: "AC-1", Text: "Zero deps"}},
			Findings:      findings,
			Diff:          diff,
		},
		Frames: map[string]*review.FrameBundle{},
		Assets: map[string]review.VisualAsset{},
	}
}

func specBundle() *review.Bundle {
	md := strings.Join([]string{
		"# Lavagna Spec",
		"",
		"Every call persists state to disk forever.",
		"",
		"## Storage {id=\"model\"}",
		"- [oneshot] One-shot stateless {recommended} — No ledger",
		"- [stateful] Multi-round ledger — More moving parts",
		"",
		"## Notes",
		"",
		"A second paragraph to comment on.",
		"",
		"```mermaid",
		"flowchart LR",
		"  CLI[lavagna spec] -->|open| UI[Browser !]",
		"```",
	}, "\n")
	doc := review.RenderMarkdown("doc-1", "docs/spec.md", md)
	return &review.Bundle{
		Payload: review.Payload{
			Title: doc.Title,
			Docs:  []review.DocView{doc},
		},
		Frames: map[string]*review.FrameBundle{},
		Assets: map[string]review.VisualAsset{},
	}
}

// mixedBundle has both the Changes and Document tabs.
func mixedBundle() *review.Bundle {
	b := bigDiffBundle()
	b.Payload.Docs = specBundle().Payload.Docs
	return b
}

func visualBundle(t *testing.T, w, h int) *review.Bundle {
	t.Helper()
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "before.png"), makeTestPNG(t, w, h, color.RGBA{30, 90, 160, 255}), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "after.png"), makeTestPNG(t, w, h, color.RGBA{20, 140, 120, 255}), 0o644)
	bundle, err := review.Load(review.Request{
		Mode:    review.ModeView,
		Targets: []string{filepath.Join(dir, "before.png"), filepath.Join(dir, "after.png")},
		Cwd:     dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

func benchBundle() *review.Bundle {
	target16 := 16.7
	target90 := 90.0
	return &review.Bundle{
		Payload: review.Payload{
			Title:         "Bloom Grid Benchmark",
			TitleExplicit: true,
			Bench: &review.BenchView{
				Title:    "Bloom grid",
				Summary:  "Lower frame time across all runs; v4 hits the 60 fps target.",
				Baseline: "v1",
				Compare:  "v4",
				Winner:   "v4",
				Runs: []review.BenchRun{
					{ID: "v1", Label: "v1"},
					{ID: "v2", Label: "v2"},
					{ID: "v3", Label: "v3"},
					{ID: "v4", Label: "v4"},
					{ID: "v5", Label: "v5"},
				},
				Metrics: []review.BenchMetric{
					{
						ID:          "scroll",
						Label:       "Scroll the grid",
						Unit:        "ms",
						Better:      "lower",
						Target:      &target16,
						TargetLabel: "60 fps, 16.7 ms",
						Values:      map[string]float64{"v1": 24.5, "v2": 21.2, "v3": 18.4, "v4": 14.1, "v5": 15.0},
					},
					{
						ID:     "pass",
						Label:  "Pass rate",
						Unit:   "%",
						Better: "higher",
						Target: &target90,
						Values: map[string]float64{"v1": 75, "v2": 80, "v3": 85, "v4": 95, "v5": 90},
					},
					{
						ID:     "memory",
						Label:  "Peak memory",
						Unit:   "MB",
						Better: "lower",
						Values: map[string]float64{"v1": 120, "v2": 126, "v3": 130, "v4": 142, "v5": 138},
					},
					{
						ID:     "score",
						Label:  "Score",
						Values: map[string]float64{"v1": 42, "v2": 44, "v3": 45, "v4": 48, "v5": 47},
					},
					{
						ID:     "cold",
						Label:  "Cold start",
						Unit:   "ms",
						Better: "lower",
						Values: map[string]float64{"v1": 310, "v2": 295, "v3": 280, "v4": 250, "v5": 255},
					},
				},
				Cases: []review.BenchCase{
					{
						ID:     "c1",
						Label:  "Sticky header scroll",
						Status: map[string]string{"v1": "fail", "v4": "pass", "v5": "pass"},
						Note:   map[string]string{"v4": "No jitter at 60 fps"},
					},
					{
						ID:     "c2",
						Label:  "Pinned column resize",
						Status: map[string]string{"v1": "pass", "v4": "fail", "v5": "pass"},
						Note:   map[string]string{"v4": "1px border shift on dark theme"},
					},
					{
						ID:     "c3",
						Label:  "Keyboard row navigation",
						Status: map[string]string{"v1": "pass", "v4": "pass", "v5": "pass"},
					},
					{
						ID:     "c4",
						Label:  "Empty state rendering",
						Status: map[string]string{"v1": "pass", "v4": "pass", "v5": "pass"},
					},
				},
			},
		},
		Frames: map[string]*review.FrameBundle{},
		Assets: map[string]review.VisualAsset{},
	}
}

type uiRun struct {
	t   *testing.T
	srv *reviewServer
	p   *cdptest.Page
}

type uiOptions struct {
	width, height int
	theme         string // light | dark
	reducedMotion bool
	onResponse    func(*http.Request)
}

func openUI(t *testing.T, bundle *review.Bundle, o uiOptions) *uiRun {
	t.Helper()
	var srv *reviewServer
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.handler().ServeHTTP(w, r)
		if o.onResponse != nil {
			o.onResponse(r)
		}
	}))
	t.Cleanup(httpSrv.Close)
	srv = newReviewServer(strings.TrimPrefix(httpSrv.URL, "http://"), bundle)

	if o.width == 0 {
		o.width, o.height = 1280, 820
	}
	if o.theme == "" {
		o.theme = "light"
	}
	motion := "no-preference"
	if o.reducedMotion {
		motion = "reduce"
	}
	b := cdptest.Start(t)
	p := b.Open("about:blank", o.width, o.height)
	p.EmulateMedia(map[string]string{"prefers-color-scheme": o.theme, "prefers-reduced-motion": motion})
	p.Navigate(srv.pageURL())
	p.WaitFor(`document.querySelector('#app')?.dataset.state === 'ready'`)
	// fonts.status can read "loaded" before the face starts loading.
	p.WaitFor(`[...document.fonts].some((f) => f.family.replace(/"/g, '') === 'Atkinson Hyperlegible Next' && f.status === 'loaded')`)
	return &uiRun{t: t, srv: srv, p: p}
}

func (u *uiRun) text(selector string) string {
	u.t.Helper()
	var s string
	u.p.MustEval(fmt.Sprintf("(document.querySelector(%q)?.textContent || '').trim()", selector), &s)
	return s
}

func (u *uiRun) wantText(selector, want string) {
	u.t.Helper()
	u.p.WaitFor(fmt.Sprintf("(document.querySelector(%q)?.textContent || '').trim() === %q", selector, want))
}

func (u *uiRun) click(selector string) { u.t.Helper(); u.p.ClickSelector(selector, 0) }

func (u *uiRun) result() outcome {
	u.t.Helper()
	select {
	case out := <-u.srv.resultCh:
		return out
	case <-time.After(5 * time.Second):
		u.t.Fatal("timed out waiting for the workbench result")
		return outcome{}
	}
}

func (u *uiRun) shot(name string) {
	dir := os.Getenv("LAVAGNA_UI_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		u.t.Fatal(err)
	}
	u.p.WaitFor(`document.getAnimations().every((a) => a.playState !== 'running' || a.effect?.getTiming().iterations === Infinity)`)
	u.p.Screenshot(filepath.Join(dir, name+".png"))
}

// layoutProblems reports visible layout defects: horizontal page overflow,
// primary controls or an open note draft off-screen or covered, clipped button labels, more than one
// primary button, a wrapped topbar title, squashed diff cards, and text
// below the minimum size.
const layoutProblems = `(() => {
	const out = [];
	const vw = innerWidth, vh = innerHeight;
	const root = document.documentElement;
	if (root.scrollWidth > vw) out.push('document scrolls horizontally: ' + root.scrollWidth + ' > ' + vw);
	const visible = (el) => {
		const r = el.getBoundingClientRect();
		const cs = getComputedStyle(el);
		return r.width > 0 && r.height > 0 && cs.visibility !== 'hidden' && cs.display !== 'none';
	};
	const controls = ['#send-btn', '.verdict-group > button', '#cancel-btn', '#tabs > button', '#checklist-toggle', '#theme-toggle', '#help-toggle', '#note-toggle'];
	for (const sel of controls) for (const el of document.querySelectorAll(sel)) {
		if (!visible(el)) continue;
		const r = el.getBoundingClientRect();
		const name = sel + ' "' + el.textContent.trim().slice(0, 30) + '"';
		if (r.left < -0.5 || r.top < -0.5 || r.right > vw + 0.5 || r.bottom > vh + 0.5) { out.push(name + ' is outside the viewport'); continue; }
		const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
		if (!hit || (hit !== el && !el.contains(hit))) out.push(name + ' is covered by ' + (hit ? (hit.className || hit.tagName) : 'nothing'));
	}
	for (const b of document.querySelectorAll('button')) {
		if (!visible(b) || getComputedStyle(b).textOverflow === 'ellipsis') continue;
		if (b.scrollWidth > b.clientWidth + 1) out.push('button label clipped: "' + b.textContent.trim().slice(0, 40) + '"');
	}
	const prim = [...document.querySelectorAll('.primary-btn')].filter(visible);
	if (prim.length !== 1 || prim[0].id !== 'send-btn') out.push('primary buttons: ' + prim.map((p) => p.id || p.textContent.trim()).join(', '));
	const draft = document.querySelector('.composer-box textarea');
	if (draft && visible(draft)) {
		const r = draft.getBoundingClientRect();
		const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
		if (hit !== draft) out.push('note draft is off-screen or covered by ' + (hit ? (hit.className || hit.tagName) : 'nothing'));
	}
	const brandTitle = document.querySelector('#brand-title');
	if (brandTitle && visible(brandTitle)) {
		const lh = parseFloat(getComputedStyle(brandTitle).lineHeight);
		if (brandTitle.getBoundingClientRect().height > lh + 2) out.push('topbar title wrapped past one line');
	}
	for (const head of document.querySelectorAll('.diff-card-head')) {
		if (!visible(head)) continue;
		const file = head.closest('.diff-card').dataset.file;
		const path = head.querySelector('.diff-card-path');
		if (path.getBoundingClientRect().width < Math.min(path.scrollWidth, 80) - 0.5) out.push('file name squeezed: ' + file);
		const s = head.querySelector('.diff-stats').getBoundingClientRect();
		for (const pill of head.querySelectorAll('.risk-pill')) {
			const r = pill.getBoundingClientRect();
			if (r.right > s.left + 0.5 && r.bottom > s.top && r.top < s.bottom) out.push('risk pill overlaps the file stats: ' + file);
		}
	}
	for (const card of document.querySelectorAll('.diff-card')) {
		const head = card.querySelector('.diff-card-head');
		const row = card.querySelector('tr, .empty-state');
		if (!row) continue;
		if (card.getBoundingClientRect().height + 0.5 < head.getBoundingClientRect().height + row.getBoundingClientRect().height) out.push('diff card squashed: ' + card.dataset.file);
	}
	for (const box of document.querySelectorAll('.inline-row td > *')) {
		const card = box.closest('.diff-card').getBoundingClientRect();
		const r = box.getBoundingClientRect();
		if (r.right > card.right + 0.5 || r.left < card.left - 0.5) out.push('inline ' + box.className + ' overflows its diff card');
	}
	const scroller = document.querySelector('.diff-scroll');
	if (scroller && scroller.scrollTop > 0) {
		const top = scroller.getBoundingClientRect().top;
		const pinned = [...scroller.querySelectorAll('.diff-card-head')].find((h) => h.closest('.diff-card').getBoundingClientRect().top < top - 1 && h.closest('.diff-card').getBoundingClientRect().bottom > top + 60);
		if (pinned && pinned.getBoundingClientRect().top - top > 0.5) out.push('content shows above the pinned file header');
	}
	for (const tx of document.querySelectorAll('svg text')) {
		const svg = tx.ownerSVGElement;
		const vb = svg && svg.viewBox && svg.viewBox.baseVal;
		if (!vb || !vb.width || !visible(tx)) continue;
		const size = parseFloat(getComputedStyle(tx).fontSize) * svg.getBoundingClientRect().width / vb.width;
		if (size < 11.99) out.push('diagram text below 12px (' + size.toFixed(1) + 'px): "' + tx.textContent.slice(0, 30) + '"');
	}
	const benchTexts = [...document.querySelectorAll('.bench-hero-svg text')].filter(visible).map((el) => ({
		text: el.textContent.trim(),
		r: el.getBoundingClientRect(),
	}));
	for (let i = 0; i < benchTexts.length; i++) {
		for (let j = i + 1; j < benchTexts.length; j++) {
			const a = benchTexts[i].r, b = benchTexts[j].r;
			const overlapX = Math.min(a.right, b.right) - Math.max(a.left, b.left);
			const overlapY = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
			if (overlapX > 2 && overlapY > 2) {
				out.push('bench hero text overlap: "' + benchTexts[i].text + '" and "' + benchTexts[j].text + '"');
			}
		}
	}
	const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
	const seen = new Set();
	while (walker.nextNode()) {
		const n = walker.currentNode;
		if (!n.textContent.trim()) continue;
		const el = n.parentElement;
		if (!el || seen.has(el) || el.closest('svg') || !visible(el)) continue;
		seen.add(el);
		const cs = getComputedStyle(el);
		const size = parseFloat(cs.fontSize);
		const code = Boolean(el.closest('.diff-table, .md-code')) && !el.closest('.inline-row') && /monospace/.test(cs.fontFamily);
		const min = code ? 12.5 : 12;
		if (size < min - 0.01) out.push('text below ' + min + 'px (' + size + 'px): "' + n.textContent.trim().slice(0, 30) + '"');
		if (code) {
			const ratio = parseFloat(cs.lineHeight) / size;
			if (ratio < 1.44) out.push('code line-height ' + ratio.toFixed(2) + ' below 1.45');
		}
	}
	return [...new Set(out)];
})()`

func (u *uiRun) assertLayout(context string) {
	u.t.Helper()
	var problems []string
	u.p.MustEval(layoutProblems, &problems)
	for _, p := range problems {
		u.t.Errorf("%s: %s", context, p)
	}
}

// assertDone checks the closing screen after send or cancel.
func (u *uiRun) assertDone(context string) {
	u.t.Helper()
	u.p.WaitFor(`document.querySelector('.done-card') !== null`)
	var problems []string
	u.p.MustEval(`(() => {
		const out = [];
		const r = document.querySelector('.done-card').getBoundingClientRect();
		if (r.left < 0 || r.top < 0 || r.right > innerWidth || r.bottom > innerHeight) out.push('done card is outside the viewport');
		if (document.documentElement.scrollWidth > innerWidth) out.push('document scrolls horizontally');
		for (const id of ['send-btn', 'cancel-btn']) {
			const b = document.getElementById(id);
			if (b && b.offsetParent !== null) out.push('#' + id + ' is still shown');
		}
		return out;
	})()`, &problems)
	for _, p := range problems {
		u.t.Errorf("%s: %s", context, p)
	}
}

// TestWorkbenchLayoutAcrossThemesAndWidths covers every core view in both
// themes at Rex-split and full-window widths, with and without the
// Checklist open, and writes screenshots when LAVAGNA_UI_SHOTS is set.
func TestWorkbenchLayoutAcrossThemesAndWidths(t *testing.T) {
	flows := []struct {
		name   string
		bundle func(*testing.T) *review.Bundle
		ready  string
		active string // element to open so a composer is on screen
	}{
		{"changes", func(*testing.T) *review.Bundle { return bigDiffBundle() }, `document.querySelectorAll('.diff-card').length === 18`, ".dline.add td.code-cell"},
		{"document", func(*testing.T) *review.Bundle { return specBundle() }, `document.querySelector('.md-body') !== null`, ""},
		{"visuals", func(t *testing.T) *review.Bundle { return visualBundle(t, 900, 1400) }, `[...document.querySelectorAll('.vis-card img')].every((i) => i.complete && i.naturalWidth > 0)`, ".vis-card img"},
		{"bench", func(*testing.T) *review.Bundle { return benchBundle() }, `document.querySelector('.bench-hero-svg') !== null`, ".bench-metric-row .bench-note-btn"},
	}
	viewports := [][2]int{{480, 800}, {720, 900}, {1440, 900}}
	for _, theme := range []string{"light", "dark"} {
		for _, vp := range viewports {
			for _, f := range flows {
				name := fmt.Sprintf("%s-%s-%d", f.name, theme, vp[0])
				t.Run(name, func(t *testing.T) {
					u := openUI(t, f.bundle(t), uiOptions{width: vp[0], height: vp[1], theme: theme})
					u.p.WaitFor(f.ready)
					var got string
					u.p.MustEval("document.documentElement.dataset.theme", &got)
					if got != theme {
						t.Fatalf("theme = %q, want %q from prefers-color-scheme", got, theme)
					}
					u.assertLayout(name)
					u.shot(name)

					var drawer bool
					u.p.MustEval(`!document.querySelector('#checklist-toggle').hidden`, &drawer)
					if drawer {
						u.click("#checklist-toggle")
						u.p.WaitFor(`!document.querySelector('#checklist-drawer').hidden`)
						u.assertLayout(name + " with the checklist")
						u.shot(name + "-checklist")
						u.click("#checklist-toggle")
					}
					if f.active != "" {
						u.click(f.active)
						u.p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
						u.assertLayout(name + " with a note open")
						u.shot(name + "-note")
					}
					switch f.name {
					case "changes":
						u.click("#send-btn")
						if u.result().cancelled {
							t.Fatal("send emitted a cancel")
						}
						u.assertDone(name + " sent")
						u.shot(name + "-sent")
					case "document":
						u.click(`.md-opt-btn[data-option="oneshot"]`)
						u.click("#cancel-btn")
						u.wantText("#cancel-btn", "Discard 1 item?")
						u.assertLayout(name + " confirming cancel")
						u.shot(name + "-cancel-confirm")
						u.click("#cancel-btn")
						if !u.result().cancelled {
							t.Fatal("confirmed cancel did not emit a cancel")
						}
						u.assertDone(name + " cancelled")
						u.shot(name + "-cancelled")
					}
				})
			}
		}
	}
}

func TestApproveAndSendTakesOneClick(t *testing.T) {
	u := openUI(t, bigDiffBundle(), uiOptions{})
	u.wantText("#send-label", "Approve & send")
	u.wantText("#next-hint", "Read the changes. Click a line to comment, or approve and send.")
	u.click("#send-btn")
	out := u.result()
	if out.cancelled {
		t.Fatal("unexpected cancel")
	}
	var buf bytes.Buffer
	_ = encodeJSON(&buf, out.result)
	if got := strings.TrimSpace(buf.String()); got != `{"lavagna":"review","verdict":"approve"}` {
		t.Fatalf("JSON = %s", got)
	}
}

func TestDiffNotesTakeTwoClicksAndCanBeUndone(t *testing.T) {
	u := openUI(t, bigDiffBundle(), uiOptions{})
	p := u.p

	// Hovering a line shows the "+" affordance in its gutter.
	var box struct{ X, Y float64 }
	p.MustEval(`(() => { const r = document.querySelector('.diff-card[data-file="main.go"] .dline.ctx td.code-cell').getBoundingClientRect(); return {X: r.left + 40, Y: r.top + r.height / 2}; })()`, &box)
	p.MouseMove(box.X, box.Y)
	p.WaitFor(`getComputedStyle(document.querySelector('.diff-card[data-file="main.go"] .dline.ctx td.ln.clickable .add-plus')).opacity === '1'`)

	// Click 1: a line opens a focused composer.
	u.click(`.diff-card[data-file="main.go"] .dline.ctx td.code-cell`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	u.wantText("#next-hint", "Type your note · Ctrl/⌘+Enter to add · Esc to cancel")
	p.Type("Rename this")
	// Click 2: Add note.
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelector('.comment-card .comment-body')?.textContent === 'Rename this'`)
	u.wantText("#send-label", "Request changes & send")
	u.wantText("#send-badge", "1")
	u.wantText("#next-hint", "1 note ready. Check the verdict, then send.")

	// Removing a note offers Undo, which restores it.
	u.click(".comment-card .comment-del")
	p.WaitFor(`document.querySelector('.comment-card') === null && !document.querySelector('#toast').hidden`)
	u.wantText("#toast-text", "Note removed")
	u.wantText("#send-badge", "0")
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('.comment-card .comment-body')?.textContent === 'Rename this'`)

	// Esc discards a written draft and Undo brings it back.
	u.click(`.diff-card[data-file="main.go"] .dline.add td.code-cell`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	p.Type("Draft text")
	p.Press("Escape", 0)
	p.WaitFor(`document.querySelector('.composer-box') === null`)
	u.wantText("#toast-text", "Draft discarded")
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('.composer-box textarea')?.value === 'Draft text'`)
	p.Press("Escape", 0)
	p.WaitFor(`document.querySelector('.composer-box') === null`)

	// A range takes three clicks: line, Shift+line, Add note.
	u.click(`.diff-card[data-file="internal/auth/token.go"] .dline[data-side="new"][data-line="12"] td.code-cell`)
	p.ClickSelector(`.diff-card[data-file="internal/auth/token.go"] .dline[data-side="new"][data-line="13"] td.code-cell`, 8)
	p.WaitFor(`document.querySelector('.composer-head strong')?.textContent.startsWith('Note on lines 12–13')`)
	p.Type("Range note")
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelectorAll('.comment-card').length === 2`)

	u.click("#send-btn")
	r := u.result().result
	if r.Verdict != "changes" || len(r.Diff) != 2 {
		t.Fatalf("unexpected result: %+v", r)
	}
	if r.Diff[0].Path != "main.go" || r.Diff[0].Comment != "Rename this" {
		t.Fatalf("unexpected first note: %+v", r.Diff[0])
	}
	if r.Diff[1].Path != "internal/auth/token.go" || r.Diff[1].Lines != "12-13" || r.Diff[1].Side != "new" {
		t.Fatalf("unexpected range note: %+v", r.Diff[1])
	}
}

func TestFindingsCriteriaAndCriticalFilesStayWithinBudget(t *testing.T) {
	u := openUI(t, bigDiffBundle(), uiOptions{})
	p := u.p
	// AC-1, F-2, F-3, and F-4 need a decision; F-1 shows inline in Changes instead.
	u.wantText("#checklist-toggle-label", "Checklist · 4 to check")

	// Every critical file says why.
	u.wantText(`.diff-card[data-file="main.go"] .risk-pill`, "Public API · entry point")
	u.wantText(`.diff-card[data-file="internal/auth/token.go"] .risk-pill`, `Security · path has "auth"`)

	// Next critical file: 1 click, and the button says where you are.
	u.wantText("#next-critical-pos", "· 1 of 2")
	u.click("#next-critical-btn")
	p.WaitFor(`document.querySelector('.file-item.active .critical-tag') !== null`)
	u.wantText("#next-critical-pos", "· 2 of 2")
	p.Press("j", 0)
	u.wantText("#next-critical-pos", "· 2 files")
	p.MustEval(`document.querySelector('#diff-scroll').scrollTop = 0`, nil)

	// Inline finding: 1 click; untoggling clears any typed note in every copy.
	u.click(`.diff-scroll .finding-card[data-finding="F-1"] .mini-pill[data-value="waive"]`)
	u.click(`.diff-scroll .finding-card[data-finding="F-1"] .finding-note`)
	p.Type("Temporary note")
	u.click(`.diff-scroll .finding-card[data-finding="F-1"] .mini-pill[data-value="waive"]`)
	p.WaitFor(`document.querySelector('.diff-scroll .finding-card[data-finding="F-1"] .finding-note').value === ''`)
	u.click(`.diff-scroll .finding-card[data-finding="F-1"] .mini-pill[data-value="waive"]`)
	// Acceptance criterion: Checklist + Pass = 2 clicks.
	u.click("#checklist-toggle")
	var inChecklist []string
	p.MustEval(`[...document.querySelectorAll('#checklist-drawer .finding-card')].map((c) => c.dataset.finding)`, &inChecklist)
	if !slices.Equal(inChecklist, []string{"F-2", "F-3", "F-4"}) {
		t.Fatalf("checklist findings = %v, want only the unanchored F-2, F-3, F-4", inChecklist)
	}
	// A finding outside the diff keeps its location as text.
	u.wantText(`#checklist-drawer .finding-card[data-finding="F-4"] .finding-loc`, "internal/other/x.go:12")
	// Jumping from the Checklist moves the critical-file position too.
	u.click(`#checklist-drawer .finding-card[data-finding="F-3"] .finding-head .mini-pill`)
	u.wantText("#next-critical-pos", "· 2 of 2")
	p.MustEval(`document.activeElement.blur()`, nil)
	p.Press("n", 0)
	u.wantText("#next-critical-pos", "· 1 of 2")
	u.click(`.ac-row[data-ac="AC-1"] .mini-pill[data-value="pass"]`)
	u.wantText("#checklist-toggle-label", "Checklist · 3 to check")
	u.wantText("#next-hint", "2 items ready (1 finding decision · 1 criterion). Check the verdict, then send.")

	u.click("#send-btn")
	r := u.result().result
	if r.Findings["F-1"].Decision != "waive" || r.ACs["AC-1"] != "pass" {
		t.Fatalf("unexpected result: %+v", r)
	}
}

func TestTopbarTitleAndChecklistVisibility(t *testing.T) {
	t.Run("implicit title and empty checklist stay hidden", func(t *testing.T) {
		u := openUI(t, specBundle(), uiOptions{})
		var got struct{ Title, Toggle, Drawer bool }
		u.p.MustEval(`({
			Title: !document.querySelector('#brand-title').hidden,
			Toggle: !document.querySelector('#checklist-toggle').hidden,
			Drawer: !document.querySelector('#checklist-drawer').hidden,
		})`, &got)
		if got.Title || got.Toggle || got.Drawer {
			t.Fatalf("unexpected topbar extras on implicit title without checklist: %+v", got)
		}
	})
	t.Run("explicit title and checklist appear in topbar", func(t *testing.T) {
		u := openUI(t, bigDiffBundle(), uiOptions{})
		var got struct {
			TitleShown  bool
			TitleText   string
			ToggleShown bool
		}
		u.p.MustEval(`({
			TitleShown: !document.querySelector('#brand-title').hidden,
			TitleText: document.querySelector('#brand-title').textContent,
			ToggleShown: !document.querySelector('#checklist-toggle').hidden,
		})`, &got)
		if !got.TitleShown || got.TitleText != longTitle || !got.ToggleShown {
			t.Fatalf("unexpected topbar state: %+v", got)
		}
	})
}

func TestCancelConfirmsOnlyWhenWorkWouldBeLost(t *testing.T) {
	t.Run("nothing staged cancels at once", func(t *testing.T) {
		u := openUI(t, bigDiffBundle(), uiOptions{})
		u.click("#cancel-btn")
		if !u.result().cancelled {
			t.Fatal("expected cancel")
		}
	})
	t.Run("staged work needs a second click", func(t *testing.T) {
		u := openUI(t, bigDiffBundle(), uiOptions{})
		u.click(`.diff-scroll .finding-card[data-finding="F-1"] .mini-pill[data-value="waive"]`)
		u.click("#cancel-btn")
		u.wantText("#cancel-btn", "Discard 1 item?")
		u.p.Press("Escape", 0)
		u.wantText("#cancel-btn", "Cancel review")
		select {
		case <-u.srv.resultCh:
			t.Fatal("cancel must wait for confirmation")
		default:
		}
		// Clicking anywhere else disarms it too (Safari never focuses the button).
		u.click("#cancel-btn")
		u.wantText("#cancel-btn", "Discard 1 item?")
		u.click("#next-hint")
		u.wantText("#cancel-btn", "Cancel review")
		u.click("#cancel-btn")
		u.click("#cancel-btn")
		if !u.result().cancelled {
			t.Fatal("expected cancel after confirmation")
		}
	})
	t.Run("criteria loaded with the review are not staged work", func(t *testing.T) {
		b := bigDiffBundle()
		b.Payload.ACs[0].Status = "pass"
		u := openUI(t, b, uiOptions{})
		u.wantText("#next-hint", "Read the changes. Click a line to comment, or approve and send.")
		u.wantText("#send-label", "Approve & send")
		u.click("#cancel-btn")
		if !u.result().cancelled {
			t.Fatal("expected an immediate cancel")
		}
	})
}

func TestDocumentNotesAndDecisionsStayWithinBudget(t *testing.T) {
	u := openUI(t, specBundle(), uiOptions{})
	p := u.p
	u.wantText("#next-hint", "Select text or hover a paragraph to comment. Pick an option in any decision card.")

	// Decision: 1 click.
	u.click(`.md-opt-btn[data-option="oneshot"]`)

	p.MustEval(`(() => {
		const para = document.querySelector('p.md-block[data-line-start="3"]');
		const node = [...para.childNodes].find((n) => n.nodeType === 3 && n.textContent.includes('persists state'));
		const range = document.createRange();
		const idx = node.textContent.indexOf('persists state');
		range.setStart(node, idx);
		range.setEnd(node, idx + 'persists state'.length);
		const sel = getSelection();
		sel.removeAllRanges();
		sel.addRange(range);
		document.querySelector('#md-body').dispatchEvent(new MouseEvent('mouseup', {bubbles: true}));
	})()`, nil)
	p.WaitFor(`document.querySelector('#sel-popover') !== null`)
	u.wantText("#next-hint", "Click Comment to annotate the selected text")
	// Selection comment: Comment + Add note = 2 clicks.
	u.click(`#sel-popover button[data-tag="fix"]`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	p.Type("Keep it stateless")
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelector('.comment-card') !== null`)
	u.wantText("#next-hint", "2 items ready (1 note · 1 choice). Check the verdict, then send.")

	u.click("#send-btn")
	r := u.result().result
	if r.Choices["model"] != "oneshot" || len(r.Doc) != 1 || r.Doc[0].Quote != "persists state" || r.Doc[0].Lines != "3" {
		t.Fatalf("unexpected result: %+v", r)
	}
}

func TestVisualPinsTakeTwoClicks(t *testing.T) {
	u := openUI(t, visualBundle(t, 320, 200), uiOptions{})
	p := u.p
	p.WaitFor(`[...document.querySelectorAll('.vis-card img')].every((i) => i.complete && i.naturalWidth === 320)`)
	u.wantText("#next-hint", "Click the image to pin a comment, or approve and send.")
	// Slider mode cannot take pins, and the hint says so.
	u.click(`.vis-modes button[data-value="slider"]`)
	u.wantText("#next-hint", "Slider compares the first two images. Switch to Side by side or Single to pin a comment.")
	u.click(`.vis-modes button[data-value="side-by-side"]`)
	p.WaitFor(`[...document.querySelectorAll('.vis-card img')].length === 2 && [...document.querySelectorAll('.vis-card img')].every((i) => i.complete && i.naturalWidth === 320)`)

	var box struct{ X, Y float64 }
	p.MustEval(`(() => { const r = document.querySelector('.vis-card[data-visual="before.png"] img').getBoundingClientRect(); return {X: r.left + r.width / 2, Y: r.top + r.height / 2}; })()`, &box)
	p.MouseMove(box.X, box.Y)
	p.WaitFor(`getComputedStyle(document.querySelector('.vis-card[data-visual="before.png"] .pin-hint:not(.static)')).opacity === '1'`)

	// Pin: click image + Add note = 2 clicks.
	p.Click(box.X, box.Y, 0)
	p.WaitFor(`document.querySelector('.vis-composer-slot textarea') === document.activeElement`)
	p.Type("Align the button")
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelector('.pin-dot:not(.draft)') !== null`)
	// Removing a pin offers Undo.
	u.click(`.side-panel .ann-item .comment-del`)
	p.WaitFor(`document.querySelector('.pin-dot:not(.draft)') === null`)
	u.wantText("#toast-text", "Note removed")
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('.pin-dot:not(.draft)') !== null`)
	// Choose a variant: 1 click.
	u.click(`.vis-card[data-visual="after.png"] .pick-btn`)

	u.click("#send-btn")
	r := u.result().result
	if r.Pick != "after.png" || len(r.Visual) != 1 || r.Visual[0].Comment != "Align the button" || r.Visual[0].Crop == "" {
		t.Fatalf("unexpected result: %+v", r)
	}
	defer os.RemoveAll(filepath.Dir(r.Visual[0].Crop))
}

func TestShortcutHintsFollowWidth(t *testing.T) {
	for _, c := range []struct {
		width int
		shown bool
	}{{1280, true}, {480, false}} {
		u := openUI(t, bigDiffBundle(), uiOptions{width: c.width, height: 800})
		var shown []bool
		u.p.MustEval(`['#send-btn', '#checklist-toggle', '#next-critical-btn'].map((s) => getComputedStyle(document.querySelector(s + ' .kbd')).display !== 'none')`, &shown)
		for i, s := range shown {
			if s != c.shown {
				t.Errorf("width %d: shortcut hint %d shown=%v, want %v", c.width, i, s, c.shown)
			}
		}
	}
}

// recordMotion collects every animation and transform transition that starts,
// so a check cannot miss a short animation that already finished.
const recordMotion = `(() => {
	window.__motion = [];
	const name = (el) => el.id || String(el.className || el.tagName);
	document.addEventListener('animationstart', (e) => window.__motion.push(name(e.target) + ':' + e.animationName), true);
	document.addEventListener('transitionrun', (e) => { if (e.propertyName === 'transform') window.__motion.push(name(e.target) + ':transform'); }, true);
})()`

// motion waits two frames so pending animations start, then returns and
// clears what was recorded.
func (u *uiRun) motion() []string {
	u.t.Helper()
	var got []string
	u.p.MustEval(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => r(window.__motion.splice(0)))))`, &got)
	return got
}

func TestKeyboardActionsDoNotAnimate(t *testing.T) {
	u := openUI(t, bigDiffBundle(), uiOptions{})
	p := u.p
	p.MustEval(recordMotion, nil)
	u.motion()
	for _, key := range []string{"c", "t", "s", "s", "?", "Escape", "c", "f", "f", "t"} {
		p.Press(key, 0)
		if got := u.motion(); len(got) > 0 {
			t.Errorf("key %q animated: %v", key, got)
		}
	}

	// j, k, and n jump straight to the file instead of scrolling smoothly.
	scrollTop := `document.querySelector('#diff-scroll').scrollTop`
	for _, key := range []string{"j", "j", "k", "n"} {
		var now, later float64
		p.Press(key, 0)
		p.MustEval(scrollTop, &now)
		time.Sleep(350 * time.Millisecond)
		p.MustEval(scrollTop, &later)
		if now != later {
			t.Errorf("key %q scrolled smoothly: %v, then %v", key, now, later)
		}
	}

	// Enter on a focused button is a keyboard action too.
	p.MustEval(`document.querySelector('#checklist-toggle').focus()`, nil)
	p.Press("Enter", 0)
	p.WaitFor(`!document.querySelector('#checklist-drawer').hidden`)
	if got := u.motion(); len(got) > 0 {
		t.Errorf("Enter on Checklist animated: %v", got)
	}
	p.Press("Enter", 0)
	p.WaitFor(`document.querySelector('#checklist-drawer').hidden`)

	// Esc on a written draft shows its Undo toast without motion.
	u.click(`.diff-card[data-file="main.go"] .dline[data-side="new"][data-line="12"] td.code-cell`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	p.Type("draft")
	u.motion()
	p.Press("Escape", 0)
	p.WaitFor(`!document.querySelector('#toast').hidden`)
	if got := u.motion(); len(got) > 0 {
		t.Errorf("Esc on a draft animated: %v", got)
	}

	// The same drawer opened with a click does animate, so the checks above can fail.
	u.click("#checklist-toggle")
	if got := u.motion(); !slices.Contains(got, "checklist-drawer:drawer-in") {
		t.Errorf("clicking Checklist should animate the drawer, got %v", got)
	}
}

func TestReducedMotionRemovesMovement(t *testing.T) {
	u := openUI(t, bigDiffBundle(), uiOptions{reducedMotion: true})
	p := u.p
	p.MustEval(recordMotion, nil)
	u.motion()
	u.click("#checklist-toggle")
	u.click(`.diff-card[data-file="main.go"] .dline[data-side="new"][data-line="12"] td.code-cell`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	p.Type("draft")
	u.click(".composer-box .ghost-btn")
	p.WaitFor(`!document.querySelector('#toast').hidden`)
	u.click("#help-toggle")
	for _, m := range u.motion() {
		if !strings.HasSuffix(m, ":fade-in") {
			t.Errorf("reduced motion: %s moved; only opacity fades are allowed", m)
		}
	}
}

func TestUndoKeepsEveryRemovalAndDraft(t *testing.T) {
	u := openUI(t, mixedBundle(), uiOptions{})
	p := u.p
	focused := `document.querySelector('.composer-box textarea') === document.activeElement`
	line := func(n int) string {
		return fmt.Sprintf(`.diff-card[data-file="main.go"] .dline[data-side="new"][data-line="%d"] td.code-cell`, n)
	}
	for i, text := range []string{"First", "Second"} {
		u.click(line(12 + 2*i))
		p.WaitFor(focused)
		p.Type(text)
		u.click(".add-note-btn")
	}
	p.WaitFor(`document.querySelectorAll('.comment-card').length === 2`)

	// Two removals keep two Undo steps, and an informational toast keeps them too.
	u.click(".comment-card .comment-del")
	u.click(".comment-card .comment-del")
	p.WaitFor(`document.querySelectorAll('.comment-card').length === 0`)
	u.click(line(16))
	p.WaitFor(focused)
	u.click(".add-note-btn")
	u.wantText("#toast-text", "Write a note before adding it")
	p.Press("Escape", 0)
	u.click("#toast-action")
	p.WaitFor(`document.querySelectorAll('.comment-card').length === 1`)
	u.wantText("#toast-text", "Note removed")
	u.click("#toast-action")
	p.WaitFor(`document.querySelectorAll('.comment-card').length === 2`)

	// A draft replaced from another tab comes back on its own tab.
	u.click(line(18))
	p.WaitFor(focused)
	p.Type("Draft on a line")
	u.click(`#tabs button[data-tab="docs"]`)
	u.wantText("#next-hint", "2 notes ready. Check the verdict, then send.")
	var box struct{ X, Y float64 }
	p.MustEval(`(() => { const r = document.querySelector('p.md-block[data-line-start="3"]').getBoundingClientRect(); return {X: r.left + 40, Y: r.top + r.height / 2}; })()`, &box)
	p.MouseMove(box.X, box.Y)
	p.WaitFor(`getComputedStyle(document.querySelector('p.md-block[data-line-start="3"] > .block-add-btn')).opacity === '1'`)
	u.click(`p.md-block[data-line-start="3"] > .block-add-btn`)
	p.WaitFor(focused)
	u.wantText("#toast-text", "Draft discarded")
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('#tabs button[data-tab="diff"]').classList.contains('on') && document.querySelector('.composer-box textarea')?.value === 'Draft on a line'`)

	u.click("#send-btn")
	if r := u.result().result; len(r.Diff) != 2 || len(r.Doc) != 0 {
		t.Fatalf("unexpected result: %+v", r)
	}
}

func TestNarrowNoteAndEmptyFilter(t *testing.T) {
	u := openUI(t, bigDiffBundle(), uiOptions{width: 480, height: 800})
	p := u.p
	p.WaitFor(`getComputedStyle(document.querySelector('#note-field')).display === 'none'`)
	u.click("#note-toggle")
	p.WaitFor(`document.querySelector('#overall-note') === document.activeElement`)
	u.assertLayout("480 with the overall note open")
	p.Type("Looks fine overall")

	p.MustEval(`document.activeElement.blur()`, nil)
	p.Press("/", 0)
	p.WaitFor(`document.querySelector('#file-filter-input') === document.activeElement`)
	p.Type("zzz")
	u.wantText(".diff-scroll .empty-state strong", "No files match this filter")

	u.click("#send-btn")
	if r := u.result().result; r.Note != "Looks fine overall" {
		t.Fatalf("note = %q", r.Note)
	}
}

// largeFileDiffBundle creates a multi-thousand-line file alongside a second
// file so chunked rendering and surgical DOM updates are exercised at scale.
func largeFileDiffBundle() *review.Bundle {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/big.go b/big.go\n--- a/big.go\n+++ b/big.go\n@@ -1,600 +1,1800 @@\n")
	for i := 1; i <= 600; i++ {
		fmt.Fprintf(&b, " func line%d() int { return %d }\n", i, i)
	}
	for i := 601; i <= 1800; i++ {
		if i == 1200 {
			fmt.Fprintf(&b, "+var wide = %q\n", strings.Repeat("segment_", 30))
			continue
		}
		fmt.Fprintf(&b, "+func added%d() int { return %d }\n", i, i)
	}
	fmt.Fprintf(&b, "diff --git a/small.go b/small.go\n--- a/small.go\n+++ b/small.go\n@@ -1,3 +1,4 @@\n package small\n-func old() {}\n+func fresh() {}\n+func extra() {}\n")
	files := review.ParseUnifiedDiff(b.String())
	review.AnnotateCriticalPaths("", files)
	findings := []review.Finding{
		{ID: "F-1", Severity: "consider", Path: "big.go", Line: 100, Title: "Keep helper pure"},
	}
	diff := &review.DiffView{Range: "main..large", Files: files}
	review.AttachFindingCounts(diff, findings)
	return &review.Bundle{
		Payload: review.Payload{
			Title:    "large-diff",
			Repo:     "demo",
			Branch:   "feat/perf",
			Range:    "main..large",
			Findings: findings,
			Diff:     diff,
		},
		Frames: map[string]*review.FrameBundle{},
		Assets: map[string]review.VisualAsset{},
	}
}

func TestLargeDiffChunkingAndSurgicalUpdates(t *testing.T) {
	u := openUI(t, largeFileDiffBundle(), uiOptions{width: 1280, height: 820})
	p := u.p

	// /data payload omits unused DiffLine.Text.
	var hasTextField bool
	p.MustEval(`fetch("data", {credentials: "same-origin"}).then((r) => r.json()).then((d) => "text" in d.payload.diff.files[0].hunks[0].lines[0])`, &hasTextField)
	if hasTextField {
		t.Fatal("expected /data diff lines to omit unused text field")
	}

	// Large file is split into multiple content-visibility:auto chunks.
	var chunkInfo struct {
		Count int
		CV    string
	}
	p.MustEval(`(() => {
		const chunks = document.querySelectorAll('.diff-card[data-file="big.go"] .diff-chunk');
		return {Count: chunks.length, CV: chunks[0] ? getComputedStyle(chunks[0]).contentVisibility : ''};
	})()`, &chunkInfo)
	if chunkInfo.Count < 10 {
		t.Fatalf("expected large file to be chunked, got %d chunks", chunkInfo.Count)
	}
	if chunkInfo.CV != "auto" {
		t.Fatalf("chunk content-visibility = %q, want auto", chunkInfo.CV)
	}

	// Record DOM identity of both file tables, inline finding, and sidebar item so any full teardown is caught.
	p.MustEval(`(() => {
		window.__bigTable = document.querySelector('.diff-card[data-file="big.go"] .diff-table');
		window.__smallTable = document.querySelector('.diff-card[data-file="small.go"] .diff-table');
		window.__bigFinding = document.querySelector('.diff-card[data-file="big.go"] .finding-card[data-finding="F-1"]');
		window.__bigSideItem = document.querySelector('#file-list .file-item[title="big.go"]');
	})()`, nil)
	assertTablesPreserved := func(step string, checkBig bool) {
		t.Helper()
		var ok bool
		p.MustEval(fmt.Sprintf(`window.__smallTable.isConnected && document.querySelector('.diff-card[data-file="small.go"] .diff-table') === window.__smallTable && (!%v || (window.__bigTable.isConnected && document.querySelector('.diff-card[data-file="big.go"] .diff-table') === window.__bigTable))`, checkBig), &ok)
		if !ok {
			t.Fatalf("%s rebuilt existing diff table DOM instead of updating surgically", step)
		}
	}
	assertFindingAndSidebarPreserved := func(step string) {
		t.Helper()
		var ok bool
		p.MustEval(`window.__bigFinding && window.__bigFinding.isConnected && document.querySelector('.diff-card[data-file="big.go"] .finding-card[data-finding="F-1"]') === window.__bigFinding && window.__bigSideItem && window.__bigSideItem.isConnected && document.querySelector('#file-list .file-item[title="big.go"]') === window.__bigSideItem`, &ok)
		if !ok {
			t.Fatalf("%s rebuilt inline finding card or sidebar file item instead of updating in place", step)
		}
	}

	// Scrolling through big.go (which has a wide line at L1200) keeps unified width and scrollHeight stable.
	var scrollCheck struct {
		UniqueWidths int
		HeightDrift  int
	}
	p.MustEval(`(async () => {
		const sc = document.getElementById('diff-scroll');
		const chunks = document.querySelector('.diff-card[data-file="big.go"] .diff-chunks');
		const widths = new Set();
		const heights = [];
		for (const y of [0, 8000, 16000, 24000, 32000, 0]) {
			sc.scrollTop = y;
			await new Promise((r) => requestAnimationFrame(r));
			widths.add(Math.round(chunks.getBoundingClientRect().width));
			heights.push(Math.round(sc.scrollHeight));
		}
		return {UniqueWidths: widths.size, HeightDrift: Math.max(...heights) - Math.min(...heights)};
	})()`, &scrollCheck)
	if scrollCheck.UniqueWidths != 1 {
		t.Fatalf("unified diff width jumped %d times during scroll, want 1 stable width", scrollCheck.UniqueWidths)
	}
	if scrollCheck.HeightDrift > 4 {
		t.Fatalf("scrollHeight drifted by %dpx across big.go chunks, want <= 4px", scrollCheck.HeightDrift)
	}

	// Scroll deep into the large file and verify sticky header + layout hold.
	u.click(`.diff-card[data-file="big.go"] .dline[data-side="new"][data-line="1200"] td.code-cell`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	assertTablesPreserved("open composer deep in large file", true)
	assertFindingAndSidebarPreserved("open composer deep in large file")
	u.assertLayout("large file scrolled to line 1200 with composer")

	// Shift+click extends range, tag chip switches and keeps textarea focus without rebuilding tables.
	p.ClickSelector(`.diff-card[data-file="big.go"] .dline[data-side="new"][data-line="1202"] td.code-cell`, 8)
	p.WaitFor(`document.querySelector('.composer-head strong')?.textContent.startsWith('Note on lines 1200–1202')`)
	u.click(`.composer-box .tag-chip[data-tag="drift"]`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	assertTablesPreserved("range select and tag switch", true)
	assertFindingAndSidebarPreserved("range select and tag switch")

	p.Type("Deep chunk note")
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelector('.comment-card .comment-body')?.textContent === 'Deep chunk note'`)
	p.WaitFor(`document.querySelector('#file-list .file-item[title="big.go"] .cnt-tag')?.textContent === '1'`)
	assertTablesPreserved("save note", true)
	assertFindingAndSidebarPreserved("save note")

	// Removing a note and restoring it with Undo preserves tables, findings, and sidebar item.
	u.click(".comment-card .comment-del")
	p.WaitFor(`document.querySelector('.comment-card') === null`)
	p.WaitFor(`document.querySelector('#file-list .file-item[title="big.go"] .cnt-tag') === null`)
	assertTablesPreserved("remove note", true)
	assertFindingAndSidebarPreserved("remove note")
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('.comment-card .comment-body')?.textContent === 'Deep chunk note'`)
	p.WaitFor(`document.querySelector('#file-list .file-item[title="big.go"] .cnt-tag')?.textContent === '1'`)
	assertTablesPreserved("undo removed note", true)
	assertFindingAndSidebarPreserved("undo removed note")

	// Esc discarding a draft preserves tables, findings, and sidebar item too.
	u.click(`.diff-card[data-file="big.go"] .dline[data-side="new"][data-line="1205"] td.code-cell`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	p.Type("Temp draft")
	p.Press("Escape", 0)
	p.WaitFor(`document.querySelector('.composer-box') === null`)
	assertTablesPreserved("discard draft with Esc", true)
	assertFindingAndSidebarPreserved("discard draft with Esc")

	// Keyboard nav, sidebar toggle, filter, and single-file collapse preserve untouched tables.
	p.Press("f", 0)
	p.Press("f", 0)
	assertTablesPreserved("toggle sidebar", true)

	p.Press("j", 0)
	p.Press("k", 0)
	assertTablesPreserved("j/k navigation", true)

	u.click(`.diff-card[data-file="big.go"] .diff-card-head button`)
	p.WaitFor(`document.querySelector('.diff-card[data-file="big.go"] .diff-table') === null`)
	assertTablesPreserved("collapse big.go leaves small.go intact", false)
	u.click(`.diff-card[data-file="big.go"] .diff-card-head button`)
	p.WaitFor(`document.querySelector('.diff-card[data-file="big.go"] .diff-table') !== null`)
	assertTablesPreserved("expand big.go leaves small.go intact", false)

	// Re-anchor big table sentinel and verify filtering preserves tables.
	p.MustEval(`window.__bigTable = document.querySelector('.diff-card[data-file="big.go"] .diff-table')`, nil)
	p.Press("/", 0)
	p.Type("small")
	p.WaitFor(`document.querySelector('.diff-card[data-file="big.go"]').hidden === true`)
	assertTablesPreserved("filter files", true)
	p.MustEval(`(() => { const i = document.querySelector('#file-filter-input'); i.value = ''; i.dispatchEvent(new Event('input', {bubbles: true})); i.blur(); })()`, nil)
	p.WaitFor(`document.querySelector('.diff-card[data-file="big.go"]').hidden === false`)
	assertTablesPreserved("clear filter", true)

	// Switch to Split mode and verify deep line still renders and comments cleanly.
	p.Press("s", 0)
	p.WaitFor(`document.querySelector('.diff-card[data-file="big.go"] .diff-table.split') !== null`)
	p.WaitFor(`document.querySelector('.comment-card .comment-body')?.textContent === 'Deep chunk note'`)

	u.click("#send-btn")
	r := u.result().result
	if len(r.Diff) != 1 || r.Diff[0].Path != "big.go" || r.Diff[0].Lines != "1200-1202" || r.Diff[0].Tag != "drift" || r.Diff[0].Comment != "Deep chunk note" {
		t.Fatalf("unexpected submitted diff note: %+v", r.Diff)
	}
}

func TestChangesProgressiveMountAndCriticalJump(t *testing.T) {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/a_first.go b/a_first.go\n--- a/a_first.go\n+++ b/a_first.go\n@@ -1,4 +1,5 @@\n package a\n+var ok = true\n func f() {}\n func g() {}\n func h() {}\n")
	fmt.Fprintf(&b, "diff --git a/b_huge.go b/b_huge.go\n--- a/b_huge.go\n+++ b/b_huge.go\n@@ -1,400 +1,2400 @@\n")
	for i := 1; i <= 400; i++ {
		fmt.Fprintf(&b, " func base%d() int { return %d }\n", i, i)
	}
	for i := 401; i <= 2400; i++ {
		if i == 1500 {
			fmt.Fprintf(&b, "+var wide = %q\n", strings.Repeat("token_", 28))
			continue
		}
		fmt.Fprintf(&b, "+func extra%d() int { return %d }\n", i, i)
	}
	fmt.Fprintf(&b, "diff --git a/internal/auth/z_crit.go b/internal/auth/z_crit.go\n--- a/internal/auth/z_crit.go\n+++ b/internal/auth/z_crit.go\n@@ -1,4 +1,6 @@\n package auth\n+func Verify() bool { return true }\n+func Guard() bool { return true }\n func a() {}\n func b() {}\n func c() {}\n")
	fmt.Fprintf(&b, "diff --git a/y_spacer.go b/y_spacer.go\n--- a/y_spacer.go\n+++ b/y_spacer.go\n@@ -1,10 +1,130 @@\n")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&b, " func sp%d() {}\n", i)
	}
	for i := 11; i <= 130; i++ {
		fmt.Fprintf(&b, "+func spAdd%d() {}\n", i)
	}
	fmt.Fprintf(&b, "diff --git a/z_tail.go b/z_tail.go\n--- a/z_tail.go\n+++ b/z_tail.go\n@@ -1,3 +1,5 @@\n package tail\n+var end = true\n+var done = true\n func t1() {}\n func t2() {}\n")

	files := review.ParseUnifiedDiff(b.String())
	review.AnnotateCriticalPaths("", files)
	diff := &review.DiffView{Range: "main..perf", Files: files}
	bundle := &review.Bundle{
		Payload: review.Payload{
			Title:  "progressive-critical",
			Repo:   "demo",
			Branch: "feat/perf",
			Range:  "main..perf",
			Diff:   diff,
		},
		Frames: map[string]*review.FrameBundle{},
		Assets: map[string]review.VisualAsset{},
	}

	u := openUI(t, bundle, uiOptions{width: 1280, height: 820})
	p := u.p

	// Clicking Next critical file across >2000 rows mounts the target immediately and lands without smooth-scroll drift.
	u.click("#next-critical-btn")
	p.WaitFor(`document.querySelector('.diff-card[data-file="internal/auth/z_crit.go"] .diff-table') !== null`)
	var jumpCheck struct {
		ScrollTop int
		AfterTop  int
		BoxShadow string
		BorderL   string
	}
	p.MustEval(`(async () => {
		const sc = document.getElementById('diff-scroll');
		const first = Math.round(sc.scrollTop);
		await new Promise((r) => setTimeout(r, 80));
		const after = Math.round(sc.scrollTop);
		const cs = getComputedStyle(document.querySelector('.diff-card[data-file="internal/auth/z_crit.go"]'));
		return {ScrollTop: first, AfterTop: after, BoxShadow: cs.boxShadow, BorderL: cs.borderLeftWidth};
	})()`, &jumpCheck)
	if jumpCheck.ScrollTop < 30000 || jumpCheck.ScrollTop != jumpCheck.AfterTop {
		t.Fatalf("far critical jump did not land instantly: first=%d after=%d", jumpCheck.ScrollTop, jumpCheck.AfterTop)
	}
	if jumpCheck.BoxShadow != "none" || jumpCheck.BorderL != "3px" {
		t.Fatalf("critical card accent = shadow:%q borderLeft:%q, want none / 3px", jumpCheck.BoxShadow, jumpCheck.BorderL)
	}

	// Switching Unified -> Split while anchored on z_crit.go keeps z_crit.go mounted at the top
	// of the viewport and defers far off-screen cards with placeholders before idle drain finishes.
	var splitCheck struct {
		CritMounted    bool
		AnchorDelta    int
		FirstDeferred  bool
		FirstMinHeight string
		TailDeferred   bool
		TailMinHeight  string
	}
	p.MustEval(`(() => {
		document.querySelector('.diff-modes button[data-value="split"]').click();
		const sc = document.getElementById('diff-scroll');
		const crit = document.querySelector('.diff-card[data-file="internal/auth/z_crit.go"]');
		const first = document.querySelector('.diff-card[data-file="a_first.go"]');
		const tail = document.querySelector('.diff-card[data-file="z_tail.go"]');
		return {
			CritMounted: crit.querySelector('.diff-table.split') !== null,
			AnchorDelta: Math.abs(Math.round(crit.offsetTop - sc.scrollTop)),
			FirstDeferred: first.querySelector('.diff-table-wrap') === null,
			FirstMinHeight: first.querySelector('.diff-card-body').style.minHeight,
			TailDeferred: tail.querySelector('.diff-table-wrap') === null,
			TailMinHeight: tail.querySelector('.diff-card-body').style.minHeight,
		};
	})()`, &splitCheck)
	if !splitCheck.CritMounted {
		t.Fatal("pressing Split while on z_crit.go did not mount z_crit.go immediately")
	}
	if splitCheck.AnchorDelta > 30 {
		t.Fatalf("Split switch lost anchor on z_crit.go: offsetTop-scrollTop=%dpx, want <= 30px", splitCheck.AnchorDelta)
	}
	if !splitCheck.FirstDeferred || splitCheck.FirstMinHeight == "" || !splitCheck.TailDeferred || splitCheck.TailMinHeight == "" {
		t.Fatalf("Split switch did not defer far off-screen cards with placeholders: %+v", splitCheck)
	}
	// Background idle drain completes so all 5 cards are mounted for native Cmd+F.
	p.WaitFor(`document.querySelectorAll('.diff-card .diff-table-wrap').length === 5`)

	// Switch back to Unified and verify Collapse all -> Expand all defers far off-screen cards and drains them.
	p.Press("s", 0)
	p.WaitFor(`document.querySelectorAll('.diff-card .diff-table.unified').length >= 1`)
	var expandCheck struct {
		CritMounted   bool
		TailDeferred  bool
		TailMinHeight string
	}
	p.MustEval(`(() => {
		const btns = [...document.querySelectorAll('.pane-toolbar .toolbar-right button')];
		const toggle = btns[btns.length - 1];
		toggle.click(); // Collapse all
		toggle.click(); // Expand all
		const crit = document.querySelector('.diff-card[data-file="internal/auth/z_crit.go"]');
		const tail = document.querySelector('.diff-card[data-file="z_tail.go"]');
		return {
			CritMounted: crit.querySelector('.diff-table-wrap') !== null,
			TailDeferred: tail.querySelector('.diff-table-wrap') === null,
			TailMinHeight: tail.querySelector('.diff-card-body').style.minHeight,
		};
	})()`, &expandCheck)
	if !expandCheck.CritMounted || !expandCheck.TailDeferred || expandCheck.TailMinHeight == "" {
		t.Fatalf("Expand all did not mount viewport card and defer far off-screen card: %+v", expandCheck)
	}
	p.WaitFor(`document.querySelectorAll('.diff-card .diff-table-wrap').length === 5`)

	// Scrolling back up through b_huge.go after jumping to the bottom keeps scrollHeight steady and width stable.
	var upCheck struct {
		HeightDrift  int
		UniqueWidths int
	}
	p.MustEval(`(async () => {
		const sc = document.getElementById('diff-scroll');
		const card = document.querySelector('.diff-card[data-file="b_huge.go"]');
		const start = sc.scrollTop;
		const heights = [];
		const widths = new Set();
		for (let i = 1; i <= 12; i++) {
			sc.scrollTop = Math.max(0, start - i * 3500);
			await new Promise((r) => requestAnimationFrame(r));
			heights.push(Math.round(sc.scrollHeight));
			const chunks = card.querySelector('.diff-chunks');
			if (chunks) widths.add(Math.round(chunks.getBoundingClientRect().width));
		}
		return {HeightDrift: Math.max(...heights) - Math.min(...heights), UniqueWidths: widths.size};
	})()`, &upCheck)
	if upCheck.HeightDrift > 4 {
		t.Fatalf("scrollHeight drifted by %dpx scrolling up after critical jump, want <= 4px", upCheck.HeightDrift)
	}
	if upCheck.UniqueWidths != 1 {
		t.Fatalf("b_huge.go unified width jumped %d times during scroll, want 1", upCheck.UniqueWidths)
	}

	u.click("#send-btn")
	if r := u.result().result; r.Verdict != "approve" {
		t.Fatalf("verdict = %q, want approve", r.Verdict)
	}
}

func TestSurgicalUpdatesAcrossVisualsDocumentDrawerAndTabs(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "card.png"), makeTestPNG(t, 320, 200, color.RGBA{30, 90, 160, 255}), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "proto.html"), []byte(`<!doctype html><html><body><h1 id="p">Proto</h1></body></html>`), 0o644)
	visBundle, err := review.Load(review.Request{
		Mode:    review.ModeView,
		Targets: []string{filepath.Join(dir, "card.png"), filepath.Join(dir, "proto.html")},
		Cwd:     dir,
	})
	if err != nil {
		t.Fatal(err)
	}

	var md strings.Builder
	md.WriteString("# Long Spec\n\n")
	for i := 1; i <= 55; i++ {
		fmt.Fprintf(&md, "## Section %d\n\nParagraph %d with reviewable copy.\n\n", i, i)
		if i == 10 {
			md.WriteString("```mermaid\nflowchart LR\n  A[Start] --> B[Finish +]\n```\n\n")
		}
	}
	longDoc := review.RenderMarkdown("doc-long", "docs/long-spec.md", md.String())

	bundle := bigDiffBundle()
	bundle.Payload.Docs = []review.DocView{longDoc}
	bundle.Payload.Visuals = visBundle.Payload.Visuals
	bundle.Frames = visBundle.Frames
	bundle.Assets = visBundle.Assets

	u := openUI(t, bundle, uiOptions{width: 1280, height: 820})
	p := u.p

	// AC-3 (Drawer): marking an AC updates the Checklist in place.
	u.click("#checklist-toggle")
	p.MustEval(`window.__findingCard = document.querySelector('#checklist-drawer .finding-card[data-finding="F-2"]')`, nil)
	u.click(`.ac-row[data-ac="AC-1"] .mini-pill[data-value="pass"]`)
	var cardKept bool
	p.MustEval(`window.__findingCard.isConnected && document.querySelector('#checklist-drawer .finding-card[data-finding="F-2"]') === window.__findingCard`, &cardKept)
	if !cardKept {
		t.Fatal("marking an AC rebuilt the Checklist")
	}
	u.click("#checklist-toggle")

	// Record Changes table sentinel before switching tabs, and filter/collapse main.go so jumpToFile is tested.
	p.MustEval(`window.__diffTable = document.querySelector('.diff-card[data-file="main.go"] .diff-table')`, nil)
	// Open a draft on Changes to verify cross-tab composer replacement leaves zero stale hidden composers.
	u.click(`.diff-card[data-file="main.go"] .dline.add td.code-cell`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)

	// AC-2 (Document): chunked long spec + surgical note/tag/Undo/Esc/sidebar updates.
	u.click(`#tabs button[data-tab="docs"]`)
	p.WaitFor(`document.querySelectorAll('#md-body .md-chunk').length >= 4`)
	var mdCV string
	p.MustEval(`getComputedStyle(document.querySelector('#md-body .md-chunk')).contentVisibility`, &mdCV)
	if mdCV != "auto" {
		t.Fatalf(".md-chunk content-visibility = %q, want auto", mdCV)
	}
	p.MustEval(`(() => {
		window.__mdBody = document.querySelector('#md-body');
		window.__mdSvg = document.querySelector('#md-body svg');
	})()`, nil)
	assertDocPreserved := func(step string) {
		t.Helper()
		var ok bool
		p.MustEval(`window.__mdBody.isConnected && document.querySelector('#md-body') === window.__mdBody && window.__mdSvg.isConnected`, &ok)
		if !ok {
			t.Fatalf("Document %s rebuilt #md-body or Mermaid SVG", step)
		}
	}

	// Clicking + replaces the hidden diff composer with a single active composer across the whole DOM.
	u.click(`#md-body .md-block .block-add-btn`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	var composerCount int
	p.MustEval(`document.querySelectorAll('.composer-box').length`, &composerCount)
	if composerCount != 1 {
		t.Fatalf("expected 1 composer across all tabs after cross-tab replacement, got %d", composerCount)
	}
	u.click(`.composer-box .tag-chip[data-tag="drift"]`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	assertDocPreserved("open composer and tag switch")

	p.Type("Clarify section 1")
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelector('#md-body .comment-card .comment-body')?.textContent === 'Clarify section 1'`)
	assertDocPreserved("save note")

	u.click(`#md-body .comment-card .comment-del`)
	p.WaitFor(`document.querySelector('#md-body .comment-card') === null`)
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('#md-body .comment-card .comment-body')?.textContent === 'Clarify section 1'`)
	assertDocPreserved("remove and undo note")

	// Esc dismisses a Document draft without rebuilding #md-body, and TOC jumps cleanly into a deep chunk.
	u.click(`#md-body .md-block .block-add-btn`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	p.Press("Escape", 0)
	p.WaitFor(`document.querySelector('.composer-box') === null`)
	assertDocPreserved("Esc discard draft")
	u.click(`#doc-sidebar .toc-item:last-child`)
	p.WaitFor(`document.querySelector('#doc-scroll').scrollTop > 0`)
	assertDocPreserved("TOC deep jump")

	p.Press("f", 0)
	p.Press("f", 0)
	assertDocPreserved("toggle sidebar")
	u.assertLayout("long chunked document after surgical updates")

	// AC-1 (Visuals): iframe and img survive backdrop, viewport, Pin on page, Choose this, pin CRUD, Esc, and sidebar toggle.
	u.click(`#tabs button[data-tab="visuals"]`)
	p.WaitFor(`document.querySelector('.vis-frame') !== null && document.querySelector('.vis-pin-host img')?.complete`)
	p.MustEval(`(() => {
		window.__visIframe = document.querySelector('.vis-frame');
		window.__visImg = document.querySelector('.vis-pin-host img');
	})()`, nil)
	assertVisPreserved := func(step string) {
		t.Helper()
		var ok bool
		p.MustEval(`window.__visIframe.isConnected && document.querySelector('.vis-frame') === window.__visIframe && window.__visImg.isConnected && document.querySelector('.vis-pin-host img') === window.__visImg`, &ok)
		if !ok {
			t.Fatalf("Visuals %s recreated iframe or img", step)
		}
	}

	u.click(`.vis-backdrops button[data-value="dark"]`)
	u.click(`.vis-widths button[data-value="390"]`)
	u.click(`.pin-mode`)
	u.click(`.vis-card[data-visual="proto.html"] .pick-btn`)
	assertVisPreserved("backdrop, viewport, Pin on page, and Choose this")

	// Pin on HTML shield, switch tag (keeps focus), save, remove + Undo, Esc discard, toggle sidebar.
	var shieldPt struct{ X, Y float64 }
	p.MustEval(`(() => { const r = document.querySelector('.vis-pin-shield').getBoundingClientRect(); return {X: r.left + 40, Y: r.top + 40}; })()`, &shieldPt)
	p.Click(shieldPt.X, shieldPt.Y, 0)
	p.WaitFor(`document.querySelector('.vis-composer-slot textarea') === document.activeElement`)
	u.click(`.vis-composer-slot .tag-chip[data-tag="question"]`)
	p.WaitFor(`document.querySelector('.vis-composer-slot textarea') === document.activeElement`)
	p.Type("Check responsive header")
	u.click(`.vis-composer-slot .add-note-btn`)
	p.WaitFor(`document.querySelector('.vis-frame-wrap .pin-dot:not(.draft)') !== null`)
	assertVisPreserved("add pin on HTML shield")

	u.click(`#vis-sidebar .ann-item .comment-del`)
	p.WaitFor(`document.querySelector('.vis-frame-wrap .pin-dot:not(.draft)') === null`)
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('.vis-frame-wrap .pin-dot:not(.draft)') !== null`)
	p.MustEval(`(() => { const r = document.querySelector('.vis-pin-shield').getBoundingClientRect(); return {X: r.left + 90, Y: r.top + 90}; })()`, &shieldPt)
	p.Click(shieldPt.X, shieldPt.Y, 0)
	p.WaitFor(`document.querySelector('.vis-composer-slot textarea') === document.activeElement`)
	p.Press("Escape", 0)
	p.WaitFor(`document.querySelector('.vis-composer-slot .composer-box') === null`)
	p.Press("f", 0)
	p.Press("f", 0)
	assertVisPreserved("remove, undo pin, Esc discard, and toggle sidebar")

	// AC-3 (Tab preservation + jumpToFile): filter & collapse main.go, go to Visuals, then jumpToFile from the Checklist.
	u.click(`#tabs button[data-tab="diff"]`)
	var allTabsPreserved bool
	p.MustEval(`window.__diffTable.isConnected && window.__mdBody.isConnected && window.__visIframe.isConnected`, &allTabsPreserved)
	if !allTabsPreserved {
		t.Fatal("tab switching destroyed preserved pane DOM")
	}
	u.click(`.diff-card[data-file="main.go"] .diff-card-head button`)
	p.Press("/", 0)
	p.Type("token")
	p.WaitFor(`document.querySelector('.diff-card[data-file="main.go"]').hidden === true`)
	p.MustEval(`document.activeElement.blur()`, nil)
	u.click(`#tabs button[data-tab="visuals"]`)
	u.click("#checklist-toggle")
	u.click(`#checklist-drawer .finding-card[data-finding="F-2"] .finding-head .mini-pill`)
	p.WaitFor(`document.querySelector('#tabs button[data-tab="diff"]').classList.contains('on') && document.querySelector('.diff-card[data-file="main.go"]').hidden === false && document.querySelector('.diff-card[data-file="main.go"] .diff-table') !== null`)
	u.click("#checklist-toggle")

	u.click("#send-btn")
	r := u.result().result
	if r.ACs["AC-1"] != "pass" || len(r.Doc) != 1 || r.Doc[0].Tag != "drift" || r.Pick != "proto.html" || len(r.Visual) != 1 || r.Visual[0].Tag != "question" {
		t.Fatalf("unexpected combined result: %+v", r)
	}
}

func TestVisualFlipAndScrollOptimization(t *testing.T) {
	t.Run("HTML flip preserves iframes and scroll without refetch or white flash", func(t *testing.T) {
		dir := t.TempDir()
		mkHTML := func(name, bg string) string {
			p := filepath.Join(dir, name)
			html := fmt.Sprintf(`<!doctype html><html><body style="margin:0;background:%s;color:#fff;min-height:1200px"><h1 style="margin:0;padding:12px">%s</h1><script>
			requestAnimationFrame(() => requestAnimationFrame(() => parent.postMessage({ready: %q}, '*')));
			</script></body></html>`, bg, name, name)
			if err := os.WriteFile(p, []byte(html), 0o644); err != nil {
				t.Fatal(err)
			}
			return p
		}
		h1 := mkHTML("v1.html", "#142038")
		h2 := mkHTML("v2.html", "#143824")
		bundle, err := review.Load(review.Request{Mode: review.ModeView, Targets: []string{h1, h2}, Cwd: dir})
		if err != nil {
			t.Fatal(err)
		}

		var frameReqs atomic.Int64
		// 640px height gives #vis-stage vertical scroll room over the 540px iframe so scrollTop preservation is exercised.
		u := openUI(t, bundle, uiOptions{
			width:  1280,
			height: 640,
			theme:  "dark",
			onResponse: func(r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/f/") {
					frameReqs.Add(1)
				}
			},
		})
		p := u.p
		p.WaitFor(`document.querySelectorAll('iframe.vis-frame').length === 2`)
		// Wait until both iframes have completed initial load and paint (via reload if ready message fired before listener).
		p.MustEval(`(() => {
			window.__readyFrames = new Set();
			window.addEventListener('message', (ev) => {
				if (ev.data && ev.data.ready) window.__readyFrames.add(ev.data.ready);
			});
			for (const f of document.querySelectorAll('iframe.vis-frame')) f.src = f.src;
		})()`, nil)
		p.WaitFor(`window.__readyFrames.has('v1.html') && window.__readyFrames.has('v2.html')`)
		baseFrameReqs := frameReqs.Load()

		p.MustEval(`(() => {
			window.__frames = [...document.querySelectorAll('iframe.vis-frame')];
			window.__sideItems = [...document.querySelectorAll('#vis-sidebar .file-item')];
		})()`, nil)

		// Switch side-by-side -> Flip -> Single -> Flip: zero reloads, zero DOM teardown.
		u.click(`.vis-modes button[data-value="toggle"]`)
		u.click(`.vis-modes button[data-value="single"]`)
		u.click(`.vis-modes button[data-value="toggle"]`)

		// Scroll #vis-stage down before flipping equal-height HTML variants; scrollTop must stay preserved.
		var scrollBefore int
		p.MustEval(`(() => {
			const s = document.getElementById('vis-stage');
			s.scrollTop = 120;
			return Math.round(s.scrollTop);
		})()`, &scrollBefore)
		if scrollBefore < 40 {
			t.Fatalf("expected scrollable stage for HTML flip, got scrollTop=%d", scrollBefore)
		}

		// Press Space twice and verify active variant cycles, scrollTop is preserved, zero refetches,
		// and the center pixel matches the active dark variant (no white flash, no missing iframe).
		shotDir := t.TempDir()
		wantSteps := []struct {
			name    string
			r, g, b int
		}{
			{"v2.html", 0x14, 0x38, 0x24},
			{"v1.html", 0x14, 0x20, 0x38},
		}
		absDiff := func(a, b int) int {
			if a < b {
				return b - a
			}
			return a - b
		}
		for step, want := range wantSteps {
			p.Press(" ", 0)
			p.WaitFor(fmt.Sprintf(`document.querySelector('.vis-card:not(.vis-inactive) .vis-card-name')?.textContent === %q`, want.name))

			var snap struct {
				X, Y      int
				ScrollTop int
			}
			p.MustEval(`(() => {
				const r = document.querySelector('.vis-card:not(.vis-inactive) iframe.vis-frame').getBoundingClientRect();
				const top = Math.max(r.top, 0), bottom = Math.min(r.bottom, innerHeight);
				return {
					X: Math.round(r.left + r.width / 2),
					Y: Math.round((top + bottom) / 2),
					ScrollTop: Math.round(document.getElementById('vis-stage').scrollTop),
				};
			})()`, &snap)
			if snap.ScrollTop != scrollBefore {
				t.Fatalf("step %d (%s): scrollTop changed from %d to %d on equal-height flip", step, want.name, scrollBefore, snap.ScrollTop)
			}
			shotPath := filepath.Join(shotDir, fmt.Sprintf("flip-%d.png", step))
			p.Screenshot(shotPath)
			f, err := os.Open(shotPath)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			r16, g16, b16, _ := img.At(snap.X, snap.Y).RGBA()
			gr, gg, gb := int(r16>>8), int(g16>>8), int(b16>>8)
			if absDiff(gr, want.r) > 6 || absDiff(gg, want.g) > 6 || absDiff(gb, want.b) > 6 {
				t.Fatalf("step %d (%s): sampled iframe pixel rgb(%d,%d,%d), want ~rgb(%d,%d,%d)", step, want.name, gr, gg, gb, want.r, want.g, want.b)
			}
		}

		// Click the visible Next variant button too.
		u.click(`.vis-card:not(.vis-inactive) .vis-next-btn`)
		p.WaitFor(`document.querySelector('.vis-card:not(.vis-inactive) .vis-card-name')?.textContent === 'v2.html'`)

		if got := frameReqs.Load(); got != baseFrameReqs {
			t.Fatalf("frame HTTP fetches after mode switches and flips = %d, want %d (no reloads)", got, baseFrameReqs)
		}

		var stateCheck struct {
			FramesPreserved  bool
			SidebarPreserved bool
			InactiveHidden   bool
			InactiveInert    bool
			InactiveAria     string
		}
		p.MustEval(`(() => {
			const frames = [...document.querySelectorAll('iframe.vis-frame')];
			const items = [...document.querySelectorAll('#vis-sidebar .file-item')];
			const inactive = document.querySelector('.vis-card.vis-inactive');
			return {
				FramesPreserved: frames.length === 2 && frames.every((f, i) => f === window.__frames[i] && f.isConnected),
				SidebarPreserved: items.length === 2 && items.every((b, i) => b === window.__sideItems[i] && b.isConnected),
				InactiveHidden: Boolean(inactive) && getComputedStyle(inactive).visibility === 'hidden',
				InactiveInert: Boolean(inactive) && inactive.inert === true,
				InactiveAria: inactive ? (inactive.getAttribute('aria-hidden') || '') : '',
			};
		})()`, &stateCheck)
		if !stateCheck.FramesPreserved || !stateCheck.SidebarPreserved || !stateCheck.InactiveHidden || !stateCheck.InactiveInert || stateCheck.InactiveAria != "true" {
			t.Fatalf("unexpected flip DOM state: %+v", stateCheck)
		}
		u.assertLayout("html flip mode")
	})

	t.Run("images scroll styles, scroll-gated pinHints, scrollHeight isolation, and pin preservation", func(t *testing.T) {
		dir := t.TempDir()
		tallPath := filepath.Join(dir, "tall.png")
		shortPath := filepath.Join(dir, "short.png")
		_ = os.WriteFile(tallPath, makeTestPNG(t, 900, 2400, color.RGBA{20, 40, 80, 255}), 0o644)
		_ = os.WriteFile(shortPath, makeTestPNG(t, 900, 400, color.RGBA{20, 90, 60, 255}), 0o644)
		bundle, err := review.Load(review.Request{Mode: review.ModeView, Targets: []string{tallPath, shortPath}, Cwd: dir})
		if err != nil {
			t.Fatal(err)
		}

		var visualReqs atomic.Int64
		u := openUI(t, bundle, uiOptions{
			width:  1280,
			height: 820,
			onResponse: func(r *http.Request) {
				if strings.Contains(r.URL.Path, "/visual/") {
					visualReqs.Add(1)
				}
			},
		})
		p := u.p
		p.WaitFor(`[...document.querySelectorAll('.vis-card img')].length === 2 && [...document.querySelectorAll('.vis-card img')].every((i) => i.complete && i.naturalWidth === 900)`)
		initialReqs := visualReqs.Load()
		p.MustEval(`window.__imgs = [...document.querySelectorAll('.vis-card img')]`, nil)

		// Verify composited scroll/backdrop/card/hint styles across checkerboard backdrop.
		var cssCheck struct {
			WrapHasConic    bool
			StageBgImg      string
			StageWillChange string
			CardOverflow    string
			CardShadow      string
			SurfaceOverflow string
			HintWillChange  string
		}
		p.MustEval(`(() => {
			const wrap = document.querySelector('.vis-stage-wrap');
			const stage = document.getElementById('vis-stage');
			const card = document.querySelector('.vis-card');
			const surf = document.querySelector('.vis-surface');
			const hint = document.querySelector('.pin-hint:not(.static)');
			return {
				WrapHasConic: Boolean(wrap) && getComputedStyle(wrap).backgroundImage.includes('conic-gradient'),
				StageBgImg: getComputedStyle(stage).backgroundImage,
				StageWillChange: getComputedStyle(stage).willChange,
				CardOverflow: getComputedStyle(card).overflow,
				CardShadow: getComputedStyle(card).boxShadow,
				SurfaceOverflow: getComputedStyle(surf).overflow,
				HintWillChange: getComputedStyle(hint).willChange,
			};
		})()`, &cssCheck)
		if !cssCheck.WrapHasConic || cssCheck.StageBgImg != "none" || !strings.Contains(cssCheck.StageWillChange, "scroll-position") ||
			cssCheck.CardOverflow != "clip" || cssCheck.CardShadow != "none" || cssCheck.SurfaceOverflow != "visible" || !strings.Contains(cssCheck.HintWillChange, "transform") {
			t.Fatalf("unexpected visuals scroll CSS: %+v", cssCheck)
		}

		// Verify pinHints skips transform updates during active scroll (both pointermove and queued rAF / pointerenter)
		// and resumes updating once scrolling settles.
		var hintGate struct {
			DuringScroll string
			AfterSettle  string
		}
		p.MustEval(`(async () => {
			const stage = document.getElementById('vis-stage');
			const host = document.querySelector('.vis-card[data-visual="tall.png"] .vis-pin-host');
			const hint = host.querySelector('.pin-hint:not(.static)');
			const r = host.getBoundingClientRect();
			hint.style.transform = '';
			stage.scrollTop = 40;
			stage.dispatchEvent(new Event('scroll'));
			host.dispatchEvent(new PointerEvent('pointerenter', {clientX: r.left + 30, clientY: r.top + 30}));
			host.dispatchEvent(new PointerEvent('pointermove', {clientX: r.left + 60, clientY: r.top + 60}));
			await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
			const during = hint.style.transform;
			await new Promise((res) => setTimeout(res, 150));
			host.dispatchEvent(new PointerEvent('pointermove', {clientX: r.left + 80, clientY: r.top + 80}));
			await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
			return {DuringScroll: during, AfterSettle: hint.style.transform};
		})()`, &hintGate)
		if hintGate.DuringScroll != "" {
			t.Fatalf("pinHints mutated transform during active scroll: %q", hintGate.DuringScroll)
		}
		if !strings.HasPrefix(hintGate.AfterSettle, "translate3d(") {
			t.Fatalf("pinHints did not resume after scroll settled: %q", hintGate.AfterSettle)
		}

		// Save a real pin on tall.png and verify it survives side-by-side -> Flip -> Single -> sidebar switches.
		u.click(`.vis-card[data-visual="tall.png"] img`)
		p.WaitFor(`document.querySelector('.vis-card[data-visual="tall.png"] .composer-box textarea') === document.activeElement`)
		p.Type("Saved pin survives flips")
		u.click(`.vis-card[data-visual="tall.png"] .add-note-btn`)
		p.WaitFor(`document.querySelector('.vis-card[data-visual="tall.png"] .pin-dot:not(.draft)') !== null`)

		// Switch to Flip on tall.png, scroll down, flip to short.png, and verify inactive tall card does not inflate scrollHeight.
		u.click(`.vis-modes button[data-value="toggle"]`)
		p.WaitFor(`document.querySelector('.vis-card:not(.vis-inactive) .vis-card-name')?.textContent === 'tall.png'`)
		var tallScrollH int
		p.MustEval(`(() => {
			const s = document.getElementById('vis-stage');
			s.scrollTop = 300;
			return Math.round(s.scrollHeight);
		})()`, &tallScrollH)

		p.Press(" ", 0)
		p.WaitFor(`document.querySelector('.vis-card:not(.vis-inactive) .vis-card-name')?.textContent === 'short.png'`)
		var shortScrollH int
		p.MustEval(`Math.round(document.getElementById('vis-stage').scrollHeight)`, &shortScrollH)
		if shortScrollH >= tallScrollH-500 {
			t.Fatalf("inactive tall variant inflated scrollHeight: tall=%d short=%d", tallScrollH, shortScrollH)
		}

		// Flip back to tall.png, open a pin draft, click Next variant while draft is open, verify layout stays clean, then Esc + Undo returns to tall.png.
		p.Press(" ", 0)
		p.WaitFor(`document.querySelector('.vis-card:not(.vis-inactive) .vis-card-name')?.textContent === 'tall.png'`)
		u.click(`.vis-card:not(.vis-inactive) img`)
		p.WaitFor(`document.querySelector('.vis-card:not(.vis-inactive) .composer-box textarea') === document.activeElement`)
		p.Type("Keep draft across flip")
		u.click(`.vis-card:not(.vis-inactive) .vis-next-btn`)
		p.WaitFor(`document.querySelector('.vis-card:not(.vis-inactive) .vis-card-name')?.textContent === 'short.png'`)
		u.assertLayout("image flip with draft on inactive variant")
		p.Press("Escape", 0)
		p.WaitFor(`document.querySelector('.composer-box') === null && !document.querySelector('#toast').hidden`)
		u.click("#toast-action")
		p.WaitFor(`document.querySelector('.vis-card:not(.vis-inactive) .vis-card-name')?.textContent === 'tall.png' && document.querySelector('.vis-card:not(.vis-inactive) .composer-box textarea')?.value === 'Keep draft across flip'`)
		p.Press("Escape", 0)
		p.WaitFor(`document.querySelector('.composer-box') === null`)

		// Sidebar click and mode switch back to side-by-side preserve <img> nodes, saved pin dot, and zero extra fetches.
		u.click(`#vis-sidebar .file-item:nth-child(2)`)
		p.WaitFor(`document.querySelector('.vis-card:not(.vis-inactive) .vis-card-name')?.textContent === 'short.png'`)
		u.click(`.vis-modes button[data-value="side-by-side"]`)
		p.WaitFor(`document.querySelectorAll('.vis-card:not(.vis-inactive)').length === 2`)

		var preserved struct {
			Imgs   bool
			PinDot bool
		}
		p.MustEval(`({
			Imgs: [...document.querySelectorAll('.vis-card img')].every((img, i) => img === window.__imgs[i] && img.isConnected),
			PinDot: document.querySelector('.vis-card[data-visual="tall.png"] .pin-dot:not(.draft)') !== null,
		})`, &preserved)
		if !preserved.Imgs || !preserved.PinDot {
			t.Fatalf("preservation failed across flip/sidebar/mode switches: %+v", preserved)
		}
		if got := visualReqs.Load(); got != initialReqs {
			t.Fatalf("visual HTTP fetches changed from %d to %d after flips", initialReqs, got)
		}
		u.assertLayout("image side-by-side after flips")

		u.click("#send-btn")
		r := u.result().result
		if len(r.Visual) != 1 || r.Visual[0].Target != "tall.png" || r.Visual[0].Comment != "Saved pin survives flips" {
			t.Fatalf("unexpected submitted visual pins: %+v", r.Visual)
		}
		if r.Visual[0].Crop != "" {
			defer os.RemoveAll(filepath.Dir(r.Visual[0].Crop))
		}
	})
}

func makeRichSpecDoc(id, path, title, decPrefix string) review.DocView {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", title)
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "## Section %d\n\n", i)
		fmt.Fprintf(&b, "Paragraph %d describes architecture boundaries, invariants, and lifecycle guarantees for %s.\n\n", i, title)
		if i%6 == 0 {
			d := i / 6
			fmt.Fprintf(&b, "### Decision %d {id=\"%s-%d\"}\n", d, decPrefix, d)
			fmt.Fprintf(&b, "- [opt-a] Option A %d {recommended} — Minimal stateless approach\n", d)
			fmt.Fprintf(&b, "- [opt-b] Option B %d — Adds local cache layer\n", d)
			fmt.Fprintf(&b, "- [opt-c] Option C %d — Defers to next milestone\n", d)
			fmt.Fprintf(&b, "- [opt-d] Option D %d — Full boundary rewrite\n\n", d)
		}
		if i%15 == 0 {
			fmt.Fprintf(&b, "```mermaid\nflowchart LR\n  A%d[Step %d] -->|next| B%d[Done +]\n```\n\n", i, i, i)
		}
		if i%10 == 0 {
			fmt.Fprintf(&b, "| Key | Value |\n| --- | --- |\n| K%d | V%d |\n| M%d | N%d |\n\n", i, i, i, i)
			fmt.Fprintf(&b, "```\nfunc step%d() error {\n\treturn nil\n}\n```\n\n", i)
		}
	}
	return review.RenderMarkdown(id, path, b.String())
}

func TestSpecScrollOptionsAndMultiDocPreservation(t *testing.T) {
	docA := makeRichSpecDoc("doc-1", "docs/spec-a.md", "Spec A", "dec-a")
	docB := makeRichSpecDoc("doc-2", "docs/spec-b.md", "Spec B", "dec-b")
	bundle := &review.Bundle{
		Payload: review.Payload{
			Title: "Specs",
			Docs:  []review.DocView{docA, docB},
		},
		Frames: map[string]*review.FrameBundle{},
		Assets: map[string]review.VisualAsset{},
	}

	u := openUI(t, bundle, uiOptions{width: 1280, height: 820})
	p := u.p
	p.WaitFor(`document.querySelectorAll('#md-body .md-chunk').length >= 6`)

	// AC-2: scroll/hover CSS properties and decision/code containment.
	var cssCheck struct {
		ScrollWillChange string
		AddBtnWillChange string
		DecOverflow      string
		DecContain       string
		CodeOverflow     string
		OptTransition    string
	}
	p.MustEval(`(() => {
		const sc = document.getElementById('doc-scroll');
		const addBtn = document.querySelector('#md-body .block-add-btn');
		const dec = document.querySelector('#md-body .md-decision');
		const code = document.querySelector('#md-body .md-code');
		const opt = document.querySelector('#md-body .md-opt-btn');
		return {
			ScrollWillChange: getComputedStyle(sc).willChange,
			AddBtnWillChange: getComputedStyle(addBtn).willChange,
			DecOverflow: getComputedStyle(dec).overflow,
			DecContain: getComputedStyle(dec).contain,
			CodeOverflow: getComputedStyle(code).overflow,
			OptTransition: getComputedStyle(opt).transitionDuration,
		};
	})()`, &cssCheck)
	if !strings.Contains(cssCheck.ScrollWillChange, "scroll-position") ||
		!strings.Contains(cssCheck.AddBtnWillChange, "opacity") ||
		cssCheck.DecOverflow != "clip" ||
		!strings.Contains(cssCheck.DecContain, "layout") ||
		!strings.Contains(cssCheck.DecContain, "style") ||
		cssCheck.CodeOverflow != "clip" ||
		cssCheck.OptTransition != "0s" {
		t.Fatalf("unexpected spec scroll/option CSS: %+v", cssCheck)
	}

	// AC-2: improved chunk height estimation keeps scrollHeight drift bounded while scrolling through a long rich spec.
	var driftPx int
	p.MustEval(`(async () => {
		const sc = document.getElementById('doc-scroll');
		const heights = [];
		for (let y = 0; y <= 14000; y += 2000) {
			sc.scrollTop = y;
			await new Promise((r) => requestAnimationFrame(r));
			heights.push(Math.round(sc.scrollHeight));
		}
		sc.scrollTop = 0;
		await new Promise((r) => requestAnimationFrame(r));
		return Math.max(...heights) - Math.min(...heights);
	})()`, &driftPx)
	if driftPx > 1800 {
		t.Fatalf("spec chunk scrollHeight drifted by %dpx, want <= 1800px", driftPx)
	}

	// AC-2: scrolling #doc-scroll dismisses an open #sel-popover instead of leaving it stranded.
	p.MustEval(`(() => {
		const para = document.querySelector('#md-body p.md-block');
		const tn = [...para.childNodes].find((n) => n.nodeType === 3 && n.textContent.includes('architecture'));
		const range = document.createRange();
		const idx = tn.textContent.indexOf('architecture');
		range.setStart(tn, idx);
		range.setEnd(tn, idx + 'architecture'.length);
		const sel = getSelection();
		sel.removeAllRanges();
		sel.addRange(range);
		document.getElementById('md-body').dispatchEvent(new MouseEvent('mouseup', {bubbles: true}));
	})()`, nil)
	p.WaitFor(`document.getElementById('sel-popover') !== null`)
	p.MustEval(`(() => {
		const sc = document.getElementById('doc-scroll');
		sc.scrollTop = 300;
		sc.dispatchEvent(new Event('scroll'));
	})()`, nil)
	p.WaitFor(`document.getElementById('sel-popover') === null`)

	// AC-1: option clicks do not animate transform and do not mutate #footer when staged counts/verdict are unchanged.
	p.MustEval(recordMotion, nil)
	u.motion()
	u.click(`.md-opt-btn[data-decision="dec-a-1"][data-option="opt-a"]`)
	p.WaitFor(`document.querySelector('.md-opt-btn[data-decision="dec-a-1"][data-option="opt-a"]').classList.contains('on')`)
	p.MustEval(`(() => {
		window.__footerMutations = 0;
		window.__footerObs = new MutationObserver((list) => { window.__footerMutations += list.length; });
		window.__footerObs.observe(document.getElementById('footer'), {subtree: true, childList: true, characterData: true, attributes: true});
	})()`, nil)
	u.click(`.md-opt-btn[data-decision="dec-a-1"][data-option="opt-b"]`)
	u.click(`.md-opt-btn[data-decision="dec-a-1"][data-option="opt-a"]`)
	if got := u.motion(); len(got) > 0 {
		t.Fatalf("clicking decision option triggered motion: %v", got)
	}
	var footerMuts int
	p.MustEval(`(() => { window.__footerObs.disconnect(); return window.__footerMutations; })()`, &footerMuts)
	if footerMuts != 0 {
		t.Fatalf("switching between options mutated #footer %d times when count/verdict did not change, want 0", footerMuts)
	}

	// AC-3: multi-document switching preserves #md-body, Mermaid SVG, scrollTop, switcher buttons, and unique TOC IDs.
	p.MustEval(`(() => {
		document.getElementById('doc-scroll').scrollTop = 1800;
		window.__docABody = document.getElementById('md-body');
		window.__docASvg = document.querySelector('#md-body svg');
		window.__docSwitchBtns = [...document.querySelectorAll('#doc-sidebar .file-item')];
	})()`, nil)

	// Open a written draft on Spec A, switch to Spec B, verify Undo returns to Spec A with preserved DOM and draft.
	u.click(`#md-body p.md-block .block-add-btn`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	p.Type("Draft on Spec A")
	p.MustEval(`document.getElementById('doc-scroll').scrollTop = 1800`, nil)

	u.click(`#doc-sidebar .file-item:nth-child(2)`)
	p.WaitFor(`document.querySelector('.doc-sheet')?.dataset.docPath === 'docs/spec-b.md'`)
	u.wantText("#toast-text", "Draft discarded")

	var docBCheck struct {
		SwitchPreserved bool
		UniqueHeadingID int
	}
	p.MustEval(`({
		SwitchPreserved: [...document.querySelectorAll('#doc-sidebar .file-item')].every((b, i) => b === window.__docSwitchBtns[i] && b.isConnected),
		UniqueHeadingID: document.querySelectorAll('#md-h-section-1').length,
	})`, &docBCheck)
	if !docBCheck.SwitchPreserved || docBCheck.UniqueHeadingID != 1 {
		t.Fatalf("unexpected multi-doc state on Spec B: %+v", docBCheck)
	}

	// Jump via TOC in Spec B and pick an option on Spec B.
	u.click(`#doc-sidebar .toc-item:last-child`)
	p.WaitFor(`document.getElementById('doc-scroll').scrollTop > 0`)
	u.click(`.md-opt-btn[data-decision="dec-b-1"][data-option="opt-b"]`)
	p.WaitFor(`document.querySelector('.md-opt-btn[data-decision="dec-b-1"][data-option="opt-b"]').classList.contains('on')`)

	// Undo discarded draft returns to Spec A with exact preserved #md-body and Mermaid SVG.
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('.doc-sheet')?.dataset.docPath === 'docs/spec-a.md' && document.querySelector('.composer-box textarea')?.value === 'Draft on Spec A'`)
	p.Press("Escape", 0)
	p.WaitFor(`document.querySelector('.composer-box') === null`)

	// Switch Spec A (scrollTop=1800) -> Spec B -> Spec A and confirm scrollTop + DOM identity survive intact.
	p.MustEval(`document.getElementById('doc-scroll').scrollTop = 1800`, nil)
	u.click(`#doc-sidebar .file-item:nth-child(2)`)
	p.WaitFor(`document.querySelector('.doc-sheet')?.dataset.docPath === 'docs/spec-b.md'`)
	u.click(`#doc-sidebar .file-item:nth-child(1)`)
	p.WaitFor(`document.querySelector('.doc-sheet')?.dataset.docPath === 'docs/spec-a.md'`)

	var docARestore struct {
		BodyPreserved bool
		SvgPreserved  bool
		ScrollTop     int
	}
	p.MustEval(`({
		BodyPreserved: document.getElementById('md-body') === window.__docABody && window.__docABody.isConnected,
		SvgPreserved: document.querySelector('#md-body svg') === window.__docASvg && window.__docASvg.isConnected,
		ScrollTop: Math.round(document.getElementById('doc-scroll').scrollTop),
	})`, &docARestore)
	if !docARestore.BodyPreserved || !docARestore.SvgPreserved || docARestore.ScrollTop != 1800 {
		t.Fatalf("Spec A DOM or scrollTop not preserved across multi-doc switch: %+v", docARestore)
	}
	u.assertLayout("multi-doc spec after switches")

	u.click("#send-btn")
	r := u.result().result
	if r.Choices["dec-a-1"] != "opt-a" || r.Choices["dec-b-1"] != "opt-b" {
		t.Fatalf("unexpected submitted choices: %+v", r.Choices)
	}
}

func TestHorizontalScrollAndSpecHeaderCleanup(t *testing.T) {
	const longExternalPath = "/Users/demo/.gemini/antigravity-cli/brain/229e88cf-31d5-45a9-827a-44b9fae83c7a/scratch/architecture-preview.md"
	wideCode := strings.Repeat("segment_value_", 20)
	md := strings.Join([]string{
		"# Architecture Overview",
		"",
		"Intro paragraph before wide elements.",
		"",
		"```mermaid",
		"flowchart LR",
		"  A[Host CLI TypeScript Worker] -->|JSON-RPC 2.0 UDS| B[VM Manager Swift Virtualization]",
		"  B -->|vsock TCP tunnel stream| C[Guest LaunchAgent Sandbox Daemon]",
		"  C -->|VirtioFS mounted workspace| D[Xcode Build and Simulator Runtime]",
		"  D -->|Offscreen Framebuffer Capture| E[Artifacts Verification Output]",
		"```",
		"",
		"```mermaid",
		"flowchart LR",
		"  S[Small] --> T[Fit]",
		"```",
		"",
		"| Column One | Column Two | Column Three | Column Four | Column Five | Column Six |",
		"| --- | --- | --- | --- | --- | --- |",
		"| `" + strings.Repeat("alpha_", 8) + "` | `" + strings.Repeat("beta_", 8) + "` | `" + strings.Repeat("gamma_", 8) + "` | `" + strings.Repeat("delta_", 8) + "` | `" + strings.Repeat("eps_", 8) + "` | `" + strings.Repeat("zeta_", 8) + "` |",
		"",
		"| K | V |",
		"| --- | --- |",
		"| a | b |",
		"",
		"```go",
		"var wideLine = \"" + wideCode + "\"",
		"```",
		"",
		"```go",
		"var ok = 1",
		"```",
	}, "\n")
	doc := review.RenderMarkdown("doc-ext", longExternalPath, md)

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "shot.png"), makeTestPNG(t, 240, 160, color.RGBA{40, 100, 180, 255}), 0o644)
	visBundle, err := review.Load(review.Request{
		Mode:    review.ModeView,
		Targets: []string{filepath.Join(dir, "shot.png")},
		Cwd:     dir,
	})
	if err != nil {
		t.Fatal(err)
	}

	diffText := strings.Join([]string{
		"diff --git a/wide.go b/wide.go",
		"--- a/wide.go",
		"+++ b/wide.go",
		"@@ -1,2 +1,3 @@",
		" package demo",
		"+var wide = \"" + wideCode + "\"",
		" func end() {}",
		"diff --git a/narrow.go b/narrow.go",
		"--- a/narrow.go",
		"+++ b/narrow.go",
		"@@ -1,2 +1,3 @@",
		" package demo",
		"+var ok = 1",
		" func small() {}",
	}, "\n")
	files := review.ParseUnifiedDiff(diffText)
	bundle := &review.Bundle{
		Payload: review.Payload{
			Title:   "Horizontal Scroll Check",
			Diff:    &review.DiffView{Range: "HEAD", Files: files},
			Docs:    []review.DocView{doc},
			Visuals: visBundle.Payload.Visuals,
		},
		Frames: visBundle.Frames,
		Assets: visBundle.Assets,
	}

	u := openUI(t, bundle, uiOptions{width: 720, height: 820, theme: "dark"})
	p := u.p

	// AC-2: root prevents horizontal overscroll navigation; diff scroller contains it.
	var diffCheck struct {
		RootOverscroll   string
		WrapOverscroll   string
		WideBarVisible   bool
		WideBarPosition  string
		WideCanRight     bool
		WideCanLeft      bool
		NarrowBarHidden  bool
		NarrowCanRight   bool
	}
	p.MustEval(`(() => {
		const wideCard = document.querySelector('.diff-card[data-file="wide.go"]');
		const narrowCard = document.querySelector('.diff-card[data-file="narrow.go"]');
		const wideFrame = wideCard.querySelector('.hscroll-frame');
		const wideBar = wideFrame.querySelector('.hscroll-bar');
		const narrowFrame = narrowCard.querySelector('.hscroll-frame');
		const narrowBar = narrowFrame.querySelector('.hscroll-bar');
		return {
			RootOverscroll: getComputedStyle(document.documentElement).overscrollBehaviorX,
			WrapOverscroll: getComputedStyle(wideCard.querySelector('.diff-table-wrap')).overscrollBehaviorX,
			WideBarVisible: !wideBar.hidden,
			WideBarPosition: getComputedStyle(wideBar).position,
			WideCanRight: wideFrame.classList.contains('can-right'),
			WideCanLeft: wideFrame.classList.contains('can-left'),
			NarrowBarHidden: narrowBar.hidden,
			NarrowCanRight: narrowFrame.classList.contains('can-right'),
		};
	})()`, &diffCheck)
	if diffCheck.RootOverscroll != "none" || diffCheck.WrapOverscroll != "contain" {
		t.Fatalf("unexpected diff overscrollBehaviorX: %+v", diffCheck)
	}
	if !diffCheck.WideBarVisible || diffCheck.WideBarPosition != "sticky" || !diffCheck.WideCanRight || diffCheck.WideCanLeft {
		t.Fatalf("unexpected wide diff hscroll state: %+v", diffCheck)
	}
	if !diffCheck.NarrowBarHidden || diffCheck.NarrowCanRight {
		t.Fatalf("unexpected narrow diff hscroll state (should stay hidden): %+v", diffCheck)
	}

	// AC-4: Shift+wheel scrolls wide diff horizontally and flips edge cues.
	var diffWheel struct {
		ScrollLeft int
		CanLeft    bool
	}
	p.MustEval(`(async () => {
		const frame = document.querySelector('.diff-card[data-file="wide.go"] .hscroll-frame');
		const view = frame.querySelector('.diff-table-wrap');
		view.dispatchEvent(new WheelEvent('wheel', {shiftKey: true, deltaY: 160, deltaX: 0, bubbles: true, cancelable: true}));
		await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
		return {ScrollLeft: Math.round(view.scrollLeft), CanLeft: frame.classList.contains('can-left')};
	})()`, &diffWheel)
	if diffWheel.ScrollLeft < 100 || !diffWheel.CanLeft {
		t.Fatalf("Shift+wheel did not scroll wide diff: %+v", diffWheel)
	}
	u.assertLayout("diff horizontal scroll at 720 dark")

	// Switch to Document tab: verify AC-1, AC-2, AC-3, AC-4 on spec.
	u.click(`#tabs button[data-tab="docs"]`)
	p.WaitFor(`document.querySelector('.doc-sheet')?.dataset.docPath === ` + fmt.Sprintf("%q", longExternalPath))

	var specCheck struct {
		MetaExists       bool
		FirstChildID     string
		FirstHeading     string
		DiagOverscroll   string
		TableOverscroll  string
		CodeOverscroll   string
		WideDiagBar      bool
		WideDiagSticky   string
		WideDiagCanRight bool
		SmallDiagHidden  bool
		WideTableBar     bool
		SmallTableHidden bool
		WideCodeBar      bool
		SmallCodeHidden  bool
	}
	p.MustEval(`(() => {
		const sheet = document.querySelector('.doc-sheet');
		const diags = [...document.querySelectorAll('.diagram-frame')];
		const tables = [...document.querySelectorAll('.md-table-frame')];
		const codes = [...document.querySelectorAll('.md-code-frame')];
		return {
			MetaExists: document.querySelector('.doc-sheet-meta') !== null,
			FirstChildID: sheet.firstElementChild?.id || '',
			FirstHeading: document.querySelector('#md-body > :first-child')?.textContent?.replace(/^\+/, '').trim() || '',
			DiagOverscroll: getComputedStyle(diags[0].querySelector('.diagram-scroll')).overscrollBehaviorX,
			TableOverscroll: getComputedStyle(tables[0].querySelector('.md-table-scroll')).overscrollBehaviorX,
			CodeOverscroll: getComputedStyle(codes[0].querySelector('pre')).overscrollBehaviorX,
			WideDiagBar: !diags[0].querySelector('.hscroll-bar').hidden,
			WideDiagSticky: getComputedStyle(diags[0].querySelector('.hscroll-bar')).position,
			WideDiagCanRight: diags[0].classList.contains('can-right'),
			SmallDiagHidden: diags[1].querySelector('.hscroll-bar').hidden,
			WideTableBar: !tables[0].querySelector('.hscroll-bar').hidden,
			SmallTableHidden: tables[1].querySelector('.hscroll-bar').hidden,
			WideCodeBar: !codes[0].querySelector('.hscroll-bar').hidden,
			SmallCodeHidden: codes[1].querySelector('.hscroll-bar').hidden,
		};
	})()`, &specCheck)
	if specCheck.MetaExists || specCheck.FirstChildID != "md-body" || specCheck.FirstHeading != "Architecture Overview" {
		t.Fatalf("AC-1 failed: spec sheet still shows meta header or wrong first child: %+v", specCheck)
	}
	if specCheck.DiagOverscroll != "contain" || specCheck.TableOverscroll != "contain" || specCheck.CodeOverscroll != "contain" {
		t.Fatalf("AC-2 failed: spec overscrollBehaviorX mismatch: %+v", specCheck)
	}
	if !specCheck.WideDiagBar || specCheck.WideDiagSticky != "sticky" || !specCheck.WideDiagCanRight || !specCheck.SmallDiagHidden ||
		!specCheck.WideTableBar || !specCheck.SmallTableHidden || !specCheck.WideCodeBar || !specCheck.SmallCodeHidden {
		t.Fatalf("AC-3 failed: unexpected spec hscroll bars/fades: %+v", specCheck)
	}

	// AC-3 + AC-4: Drag-to-pan on wide diagram and track click on wide table update scrollLeft, thumb transform, and fades.
	var panCheck struct {
		DiagScrollLeft int
		DiagCanLeft    bool
		DiagThumbTx    string
		TableScroll    int
		TableCanLeft   bool
	}
	p.MustEval(`(async () => {
		const diagFrame = document.querySelectorAll('.diagram-frame')[0];
		const diagView = diagFrame.querySelector('.diagram-scroll');
		const r = diagView.getBoundingClientRect();
		diagView.dispatchEvent(new PointerEvent('pointerdown', {button: 0, clientX: r.left + 200, clientY: r.top + 40, pointerId: 1, bubbles: true}));
		diagView.dispatchEvent(new PointerEvent('pointermove', {button: 0, clientX: r.left + 50, clientY: r.top + 40, pointerId: 1, bubbles: true}));
		diagView.dispatchEvent(new PointerEvent('pointerup', {button: 0, clientX: r.left + 50, clientY: r.top + 40, pointerId: 1, bubbles: true}));
		const tableFrame = document.querySelectorAll('.md-table-frame')[0];
		const tableView = tableFrame.querySelector('.md-table-scroll');
		const track = tableFrame.querySelector('.hscroll-track');
		const tr = track.getBoundingClientRect();
		track.dispatchEvent(new PointerEvent('pointerdown', {button: 0, clientX: tr.left + tr.width * 0.75, clientY: tr.top + tr.height / 2, pointerId: 2, bubbles: true}));
		await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
		return {
			DiagScrollLeft: Math.round(diagView.scrollLeft),
			DiagCanLeft: diagFrame.classList.contains('can-left'),
			DiagThumbTx: diagFrame.querySelector('.hscroll-thumb').style.transform,
			TableScroll: Math.round(tableView.scrollLeft),
			TableCanLeft: tableFrame.classList.contains('can-left'),
		};
	})()`, &panCheck)
	if panCheck.DiagScrollLeft < 100 || !panCheck.DiagCanLeft || !strings.HasPrefix(panCheck.DiagThumbTx, "translate3d(") || panCheck.DiagThumbTx == "translate3d(0px, 0px, 0px)" {
		t.Fatalf("AC-4 failed: diagram drag-to-pan did not sync: %+v", panCheck)
	}
	if panCheck.TableScroll < 50 || !panCheck.TableCanLeft {
		t.Fatalf("AC-3 failed: table sticky scrollbar track click did not scroll: %+v", panCheck)
	}

	// AC-4 + AC-1: Block '+' comment button on diagram is unobstructed and submitted JSON preserves full doc.path.
	u.click(`figure.diagram > .block-add-btn`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	p.Type("Clarify host vs guest boundary")
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelector('#md-body .comment-card .comment-body')?.textContent === 'Clarify host vs guest boundary'`)
	u.assertLayout("spec horizontal scroll at 720 dark")

	// Switch to Visuals tab: verify AC-2 overscroll containment.
	u.click(`#tabs button[data-tab="visuals"]`)
	p.WaitFor(`document.querySelector('#vis-stage') !== null`)
	var visOverscroll string
	p.MustEval(`getComputedStyle(document.getElementById('vis-stage')).overscrollBehaviorX`, &visOverscroll)
	if visOverscroll != "contain" {
		t.Fatalf("AC-2 failed: visuals stage overscrollBehaviorX = %q, want contain", visOverscroll)
	}

	u.click("#send-btn")
	r := u.result().result
	if len(r.Doc) != 1 || r.Doc[0].File != longExternalPath || r.Doc[0].Comment != "Clarify host vs guest boundary" {
		t.Fatalf("AC-1 failed: submitted doc comment lost full path: %+v", r.Doc)
	}
}

func TestMultiForkVisualStepperBarAndPreservation(t *testing.T) {
	t.Run("pure multi-fork preserves iframes, per-fork tools, and submits picks", func(t *testing.T) {
		dir := t.TempDir()
		f1 := filepath.Join(dir, "1-escape-hatch")
		f2 := filepath.Join(dir, "2-feedback-ui")
		if err := os.MkdirAll(f1, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(f2, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"1a.html", "1b.html", "1c.html"} {
			html := fmt.Sprintf(`<!doctype html><html><body style="margin:0;padding:16px;background:#141a24;color:#eee"><h1>%s</h1></body></html>`, name)
			if err := os.WriteFile(filepath.Join(f1, name), []byte(html), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(f2, "2a.png"), makeTestPNG(t, 220, 140, color.RGBA{30, 90, 160, 255}), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f2, "2b.png"), makeTestPNG(t, 220, 140, color.RGBA{40, 140, 110, 255}), 0o644); err != nil {
			t.Fatal(err)
		}

		bundle, err := review.Load(review.Request{
			Mode:    review.ModeView,
			Targets: []string{f1, f2},
			Cwd:     dir,
		})
		if err != nil {
			t.Fatal(err)
		}

		u := openUI(t, bundle, uiOptions{width: 1280, height: 820, theme: "dark"})
		p := u.p
		p.WaitFor(`document.querySelector('#vis-fork-bar') !== null && document.querySelectorAll('.vis-fork-tabs button').length === 2`)
		p.WaitFor(`document.querySelectorAll('.vis-card:not(.vis-inactive)').length === 3`)

		// Verify initial Fork Stepper Bar state: 0 of 2 chosen, Next jump points to 2-feedback-ui, Slider hidden on HTML fork.
		u.wantText(".vis-fork-progress", "0 of 2 chosen")
		u.wantText(".vis-next-fork-btn", "Next: 2-feedback-ui →")
		var initTools struct {
			SliderHidden bool
			WidthHidden  bool
			PinHidden    bool
		}
		p.MustEval(`({
			SliderHidden: document.querySelector('.vis-modes button[data-value="slider"]').hidden,
			WidthHidden: document.querySelector('.vis-widths').hidden,
			PinHidden: document.querySelector('.pin-mode').hidden,
		})`, &initTools)
		if !initTools.SliderHidden || initTools.WidthHidden || initTools.PinHidden {
			t.Fatalf("unexpected HTML fork toolbar visibility: %+v", initTools)
		}

		// Record Fork 1 iframe DOM identity to prove switching forks never reloads or recreates iframes.
		p.MustEval(`window.__f1Frame = document.querySelector('.vis-card[data-visual="1-escape-hatch/1b.html"] iframe.vis-frame')`, nil)

		// Choose 1b.html in Fork 1 -> star appears on Fork 1 pill, progress updates, Cancel review arms Discard 1 item?.
		u.click(`.vis-card[data-visual="1-escape-hatch/1b.html"] .pick-btn`)
		p.WaitFor(`document.querySelector('.vis-fork-tabs button[data-group="1-escape-hatch"] .fork-star')?.textContent === '★'`)
		u.wantText(".vis-fork-progress", "1 of 2 chosen")
		u.click("#cancel-btn")
		u.wantText("#cancel-btn", "Discard 1 item?")
		p.Press("Escape", 0)
		u.wantText("#cancel-btn", "Cancel review")

		// Jump to Fork 2 (images) via Next button -> Fork 1 iframe stays alive, Slider appears, HTML controls hide.
		u.click(".vis-next-fork-btn")
		p.WaitFor(`document.querySelectorAll('.vis-card:not(.vis-inactive)').length === 2`)
		var f2State struct {
			FramePreserved bool
			SliderHidden   bool
			WidthHidden    bool
			PinHidden      bool
			NextHidden     bool
		}
		p.MustEval(`({
			FramePreserved: window.__f1Frame.isConnected && document.querySelector('.vis-card[data-visual="1-escape-hatch/1b.html"] iframe.vis-frame') === window.__f1Frame,
			SliderHidden: document.querySelector('.vis-modes button[data-value="slider"]').hidden,
			WidthHidden: document.querySelector('.vis-widths').hidden,
			PinHidden: document.querySelector('.pin-mode').hidden,
			NextHidden: document.querySelector('.vis-next-fork-btn').hidden,
		})`, &f2State)
		if !f2State.FramePreserved || f2State.SliderHidden || !f2State.WidthHidden || !f2State.PinHidden || !f2State.NextHidden {
			t.Fatalf("unexpected Fork 2 state after jump: %+v", f2State)
		}

		// Activate Slider on image Fork 2, then switch back to HTML Fork 1 -> automatically falls back from Slider.
		u.click(`.vis-modes button[data-value="slider"]`)
		p.WaitFor(`document.querySelector('.slider-wrap') !== null`)
		u.click(`.vis-fork-tabs button[data-group="1-escape-hatch"]`)
		p.WaitFor(`document.querySelector('.slider-wrap') === null && document.querySelectorAll('.vis-card:not(.vis-inactive)').length === 3`)

		// Flip mode + Space cycles strictly within Fork 1's 3 options and preserves iframe identity.
		u.click(`.vis-modes button[data-value="toggle"]`)
		p.WaitFor(`document.querySelectorAll('.vis-card:not(.vis-inactive)').length === 1`)
		p.Press(" ", 0)
		p.WaitFor(`document.querySelector('.vis-card:not(.vis-inactive)').dataset.visual === '1-escape-hatch/1b.html'`)
		u.click(`.vis-modes button[data-value="side-by-side"]`)

		// Switch back to Fork 2, choose 2b.png -> 2 of 2 chosen, Next hidden, layout clean at 1280 and 480.
		u.click(`.vis-fork-tabs button[data-group="2-feedback-ui"]`)
		p.WaitFor(`document.querySelectorAll('.vis-card:not(.vis-inactive)').length === 2`)
		u.click(`.vis-card[data-visual="2-feedback-ui/2b.png"] .pick-btn`)
		p.WaitFor(`document.querySelector('.vis-fork-tabs button[data-group="2-feedback-ui"] .fork-star')?.textContent === '★'`)
		u.wantText(".vis-fork-progress", "2 of 2 chosen")
		u.assertLayout("multi-fork dark 1280")
		p.Resize(480, 800, false)
		u.assertLayout("multi-fork dark 480")

		var frameStillAlive bool
		p.MustEval(`window.__f1Frame.isConnected && document.querySelector('.vis-card[data-visual="1-escape-hatch/1b.html"] iframe.vis-frame') === window.__f1Frame`, &frameStillAlive)
		if !frameStillAlive {
			t.Fatal("Fork 1 iframe was recreated during multi-fork navigation")
		}

		u.click("#send-btn")
		r := u.result().result
		if r.Pick != "" {
			t.Fatalf("expected empty single pick in multi-fork submit, got %q", r.Pick)
		}
		if r.Picks["1-escape-hatch"] != "1-escape-hatch/1b.html" || r.Picks["2-feedback-ui"] != "2-feedback-ui/2b.png" {
			t.Fatalf("unexpected multi-fork picks: %+v", r.Picks)
		}
	})

	t.Run("mixed spec and multi-fork visuals keep choices and picks isolated", func(t *testing.T) {
		dir := t.TempDir()
		specPath := filepath.Join(dir, "spec.md")
		md := "# Plan\n\n## Feedback UI {id=\"feedback-ui\"}\n- [inline] Inline\n- [toast] Toast {recommended}\n"
		if err := os.WriteFile(specPath, []byte(md), 0o644); err != nil {
			t.Fatal(err)
		}
		f1 := filepath.Join(dir, "escape-hatch")
		f2 := filepath.Join(dir, "feedback-ui")
		if err := os.MkdirAll(f1, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(f2, 0o755); err != nil {
			t.Fatal(err)
		}
		for p, body := range map[string]string{
			filepath.Join(f1, "1a.html"): "<!doctype html><html><body>1A</body></html>",
			filepath.Join(f1, "1b.html"): "<!doctype html><html><body>1B</body></html>",
			filepath.Join(f2, "2a.html"): "<!doctype html><html><body>2A</body></html>",
			filepath.Join(f2, "2b.html"): "<!doctype html><html><body>2B</body></html>",
		} {
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		bundle, err := review.Load(review.Request{
			Mode:    review.ModeAuto,
			Targets: []string{specPath, f1, f2},
			Cwd:     dir,
		})
		if err != nil {
			t.Fatal(err)
		}

		u := openUI(t, bundle, uiOptions{width: 1280, height: 820, theme: "light"})
		p := u.p
		// Choose spec decision {id="feedback-ui"} -> "toast"
		u.click(`.md-opt-btn[data-decision="feedback-ui"][data-option="toast"]`)
		// Switch to Visuals tab, pick in both forks (including dir named "feedback-ui")
		u.click(`#tabs button[data-tab="visuals"]`)
		p.WaitFor(`document.querySelector('#vis-fork-bar') !== null`)
		u.click(`.vis-card[data-visual="escape-hatch/1b.html"] .pick-btn`)
		u.click(`.vis-next-fork-btn`)
		p.WaitFor(`document.querySelector('.vis-card[data-visual="feedback-ui/2b.html"]:not(.vis-inactive)') !== null`)
		u.click(`.vis-card[data-visual="feedback-ui/2b.html"] .pick-btn`)
		u.assertLayout("mixed spec + multi-fork light 1280")

		u.click("#send-btn")
		r := u.result().result
		if r.Choices["feedback-ui"] != "toast" {
			t.Fatalf("spec choice overwritten or missing: %+v", r.Choices)
		}
		if r.Picks["escape-hatch"] != "escape-hatch/1b.html" || r.Picks["feedback-ui"] != "feedback-ui/2b.html" {
			t.Fatalf("visual picks missing or wrong: %+v", r.Picks)
		}
	})
}
