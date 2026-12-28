package live

import (
	"bytes"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taekwondodev/lavagna/internal/cdptest"
	"github.com/taekwondodev/lavagna/internal/review"
)

const longGoal = "Keep lavagna lean, zero-dependency and one-shot: every review returns one compact JSON line, never persists state, and stays readable inside a narrow Rex split as well as a full browser window."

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
	compass := review.BuildCompass("", longGoal, files)
	// A second reason, as a .lavagna.json listing main.go would add, so card
	// headers carry two risk pills.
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
			Title:    "demo",
			Repo:     "demo",
			Branch:   "feat/ui",
			Range:    "main..feature",
			Compass:  compass,
			ACs:      []review.ACItem{{ID: "AC-1", Text: "Zero deps"}},
			Findings: findings,
			Diff:     diff,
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
			Title:   doc.Title,
			Compass: review.Compass{Direction: longGoal, Scope: "focused"},
			Docs:    []review.DocView{doc},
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

type uiRun struct {
	t   *testing.T
	srv *reviewServer
	p   *cdptest.Page
}

type uiOptions struct {
	width, height int
	theme         string // light | dark
	reducedMotion bool
}

func openUI(t *testing.T, bundle *review.Bundle, o uiOptions) *uiRun {
	t.Helper()
	var srv *reviewServer
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.handler().ServeHTTP(w, r)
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
// primary button, a goal longer than two lines, squashed diff cards, and text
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
	const controls = ['#send-btn', '.verdict-group > button', '#cancel-btn', '#tabs > button', '#compass-toggle', '.note-tags > button', '#theme-toggle', '#help-toggle', '#note-toggle'];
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
	const goal = document.querySelector('#compass-goal');
	if (goal && visible(goal)) {
		const lh = parseFloat(getComputedStyle(goal).lineHeight);
		if (goal.getBoundingClientRect().height > 2 * lh + 1) out.push('goal wraps past two lines');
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
					u.p.MustEval(`!document.querySelector('#compass-toggle').hidden`, &drawer)
					if drawer {
						u.click("#compass-toggle")
						u.p.WaitFor(`!document.querySelector('#compass-drawer').hidden`)
						u.assertLayout(name + " with the checklist")
						u.shot(name + "-checklist")
						u.click("#compass-toggle")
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
	u.wantText("#compass-sentence", "2 files touch critical areas")
	// AC-1, F-2, F-3, and F-4 need a decision; F-1 shows inline in Changes instead.
	u.wantText("#compass-toggle-label", "Checklist · 4 to check")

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
	u.click("#compass-toggle")
	var inChecklist []string
	p.MustEval(`[...document.querySelectorAll('#compass-drawer .finding-card')].map((c) => c.dataset.finding)`, &inChecklist)
	if !slices.Equal(inChecklist, []string{"F-2", "F-3", "F-4"}) {
		t.Fatalf("checklist findings = %v, want only the unanchored F-2, F-3, F-4", inChecklist)
	}
	// A finding outside the diff keeps its location as text.
	u.wantText(`#compass-drawer .finding-card[data-finding="F-4"] .finding-loc`, "internal/other/x.go:12")
	// Jumping from the Checklist moves the critical-file position too.
	u.click(`#compass-drawer .finding-card[data-finding="F-3"] .finding-head .mini-pill`)
	u.wantText("#next-critical-pos", "· 2 of 2")
	p.MustEval(`document.activeElement.blur()`, nil)
	p.Press("n", 0)
	u.wantText("#next-critical-pos", "· 1 of 2")
	u.click(`.ac-row[data-ac="AC-1"] .mini-pill[data-value="pass"]`)
	u.wantText("#compass-toggle-label", "Checklist · 3 to check")
	u.wantText("#next-hint", "2 items ready (1 finding decision · 1 criterion). Check the verdict, then send.")

	u.click("#send-btn")
	r := u.result().result
	if r.Findings["F-1"].Decision != "waive" || r.ACs["AC-1"] != "pass" {
		t.Fatalf("unexpected result: %+v", r)
	}
}

func TestOverallNoteFlagSetsDirection(t *testing.T) {
	u := openUI(t, bigDiffBundle(), uiOptions{})
	flag := func(tag string) string { return `.note-tags > button[data-tag="` + tag + `"]` }
	u.click(flag("drift"))
	u.wantText("#next-hint", "1 item ready (flagged off scope). Check the verdict, then send.")
	u.wantText("#send-label", "Request changes & send")
	// Clicking the same flag again clears it; the other flag replaces it.
	u.click(flag("drift"))
	u.wantText("#send-badge", "0")
	u.click(flag("drift"))
	u.click(flag("critical-path"))
	u.p.WaitFor(`document.querySelectorAll('.note-tags > button.on').length === 1`)
	u.wantText("#next-hint", "1 item ready (flagged risky). Check the verdict, then send.")

	u.click("#send-btn")
	r := u.result().result
	if r.Verdict != "changes" || r.Direction != "critical-path" {
		t.Fatalf("unexpected verdict/direction: %+v", r)
	}
}

func TestOverviewShowsOnlyForAGoalOrAChecklist(t *testing.T) {
	t.Run("visuals without a goal", func(t *testing.T) {
		u := openUI(t, visualBundle(t, 300, 200), uiOptions{})
		u.p.WaitFor(`document.querySelector('#compass').hidden`)
	})
	t.Run("document with a goal", func(t *testing.T) {
		u := openUI(t, specBundle(), uiOptions{})
		var got struct {
			Bar, Sentence, Toggle bool
			Goal                  string
		}
		u.p.MustEval(`({Bar: !document.querySelector('#compass').hidden, Sentence: !document.querySelector('#compass-sentence').hidden, Toggle: !document.querySelector('#compass-toggle').hidden, Goal: document.querySelector('#compass-goal').textContent})`, &got)
		if !got.Bar || got.Sentence || got.Toggle || !strings.HasPrefix(got.Goal, "Goal: Keep lavagna lean") {
			t.Fatalf("document overview = %+v; want only the goal", got)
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
		u.click(`.note-tags > button[data-tag="drift"]`)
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
		u.p.MustEval(`['#send-btn', '#compass-toggle', '#next-critical-btn'].map((s) => getComputedStyle(document.querySelector(s + ' .kbd')).display !== 'none')`, &shown)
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
	p.MustEval(`document.querySelector('#compass-toggle').focus()`, nil)
	p.Press("Enter", 0)
	p.WaitFor(`!document.querySelector('#compass-drawer').hidden`)
	if got := u.motion(); len(got) > 0 {
		t.Errorf("Enter on Checklist animated: %v", got)
	}
	p.Press("Enter", 0)
	p.WaitFor(`document.querySelector('#compass-drawer').hidden`)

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
	u.click("#compass-toggle")
	if got := u.motion(); !slices.Contains(got, "compass-drawer:drawer-in") {
		t.Errorf("clicking Checklist should animate the drawer, got %v", got)
	}
}

func TestReducedMotionRemovesMovement(t *testing.T) {
	u := openUI(t, bigDiffBundle(), uiOptions{reducedMotion: true})
	p := u.p
	p.MustEval(recordMotion, nil)
	u.motion()
	u.click("#compass-toggle")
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
	diff := &review.DiffView{Range: "main..large", Files: files}
	return &review.Bundle{
		Payload: review.Payload{
			Title:   "large-diff",
			Repo:    "demo",
			Branch:  "feat/perf",
			Range:   "main..large",
			Compass: review.BuildCompass("", "Optimize large diffs", files),
			Diff:    diff,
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

	// Record DOM identity of both file tables so any full diff teardown is caught.
	p.MustEval(`(() => {
		window.__bigTable = document.querySelector('.diff-card[data-file="big.go"] .diff-table');
		window.__smallTable = document.querySelector('.diff-card[data-file="small.go"] .diff-table');
	})()`, nil)
	assertTablesPreserved := func(step string, checkBig bool) {
		t.Helper()
		var ok bool
		p.MustEval(fmt.Sprintf(`window.__smallTable.isConnected && document.querySelector('.diff-card[data-file="small.go"] .diff-table') === window.__smallTable && (!%v || (window.__bigTable.isConnected && document.querySelector('.diff-card[data-file="big.go"] .diff-table') === window.__bigTable))`, checkBig), &ok)
		if !ok {
			t.Fatalf("%s rebuilt existing diff table DOM instead of updating surgically", step)
		}
	}

	// Scroll deep into the large file and verify sticky header + layout hold.
	u.click(`.diff-card[data-file="big.go"] .dline[data-side="new"][data-line="1200"] td.code-cell`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	assertTablesPreserved("open composer deep in large file", true)
	u.assertLayout("large file scrolled to line 1200 with composer")

	// Shift+click extends range, tag chip switches and keeps textarea focus without rebuilding tables.
	p.ClickSelector(`.diff-card[data-file="big.go"] .dline[data-side="new"][data-line="1202"] td.code-cell`, 8)
	p.WaitFor(`document.querySelector('.composer-head strong')?.textContent.startsWith('Note on lines 1200–1202')`)
	u.click(`.composer-box .tag-chip[data-tag="drift"]`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	assertTablesPreserved("range select and tag switch", true)

	p.Type("Deep chunk note")
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelector('.comment-card .comment-body')?.textContent === 'Deep chunk note'`)
	assertTablesPreserved("save note", true)

	// Removing a note and restoring it with Undo preserves tables.
	u.click(".comment-card .comment-del")
	p.WaitFor(`document.querySelector('.comment-card') === null`)
	assertTablesPreserved("remove note", true)
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('.comment-card .comment-body')?.textContent === 'Deep chunk note'`)
	assertTablesPreserved("undo removed note", true)

	// Esc discarding a draft preserves tables too.
	u.click(`.diff-card[data-file="big.go"] .dline[data-side="new"][data-line="1205"] td.code-cell`)
	p.WaitFor(`document.querySelector('.composer-box textarea') === document.activeElement`)
	p.Type("Temp draft")
	p.Press("Escape", 0)
	p.WaitFor(`document.querySelector('.composer-box') === null`)
	assertTablesPreserved("discard draft with Esc", true)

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
	u.click("#compass-toggle")
	p.MustEval(`window.__findingCard = document.querySelector('#compass-drawer .finding-card[data-finding="F-2"]')`, nil)
	u.click(`.ac-row[data-ac="AC-1"] .mini-pill[data-value="pass"]`)
	var cardKept bool
	p.MustEval(`window.__findingCard.isConnected && document.querySelector('#compass-drawer .finding-card[data-finding="F-2"]') === window.__findingCard`, &cardKept)
	if !cardKept {
		t.Fatal("marking an AC rebuilt the Checklist")
	}
	u.click("#compass-toggle")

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
	u.click("#compass-toggle")
	u.click(`#compass-drawer .finding-card[data-finding="F-2"] .finding-head .mini-pill`)
	p.WaitFor(`document.querySelector('#tabs button[data-tab="diff"]').classList.contains('on') && document.querySelector('.diff-card[data-file="main.go"]').hidden === false && document.querySelector('.diff-card[data-file="main.go"] .diff-table') !== null`)
	u.click("#compass-toggle")

	u.click("#send-btn")
	r := u.result().result
	if r.ACs["AC-1"] != "pass" || len(r.Doc) != 1 || r.Doc[0].Tag != "drift" || r.Pick != "proto.html" || len(r.Visual) != 1 || r.Visual[0].Tag != "question" {
		t.Fatalf("unexpected combined result: %+v", r)
	}
}
