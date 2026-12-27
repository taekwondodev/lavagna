package live

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/taekwondodev/lavagna/internal/cdptest"
	"github.com/taekwondodev/lavagna/internal/review"
)

func TestMain(m *testing.M) {
	clean := cdptest.UseShared()
	code := m.Run()
	clean()
	os.Exit(code)
}

func sampleBundle() *review.Bundle {
	files := review.ParseUnifiedDiff(strings.Join([]string{
		"diff --git a/main.go b/main.go",
		"--- a/main.go",
		"+++ b/main.go",
		"@@ -1,3 +1,4 @@",
		" package main",
		"-func main() {}",
		"+func main() {",
		"+    println(\"hello\")",
		"+}",
	}, "\n"))
	compass := review.BuildCompass("", "Keep main lean", files, nil)
	findings := []review.Finding{
		{ID: "F-1", Severity: "hard", Path: "main.go", Line: 3, Title: "Avoid println in production"},
	}
	diff := &review.DiffView{Range: "working tree", Files: files}
	review.AttachFindingCounts(diff, findings)
	return &review.Bundle{
		Payload: review.Payload{
			Title:    "demo",
			Repo:     "demo",
			Branch:   "feat/test",
			Range:    "working tree",
			Compass:  compass,
			ACs:      []review.ACItem{{ID: "AC-1", Text: "Zero deps"}},
			Findings: findings,
			Diff:     diff,
		},
		Frames: map[string]*review.FrameBundle{},
		Assets: map[string]review.VisualAsset{},
	}
}

func TestServerSecurityAndCompactResult(t *testing.T) {
	srv := newReviewServer("127.0.0.1:12345", sampleBundle())
	h := srv.handler()

	// Wrong host rejected
	req := httptest.NewRequest("GET", "http://evil.example/s/"+srv.cap+"/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wrong host: got %d, want 403", rec.Code)
	}

	// Wrong capability rejected
	req = httptest.NewRequest("GET", "http://127.0.0.1:12345/s/deadbeef/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wrong cap: got %d, want 403", rec.Code)
	}

	// Submit without token rejected
	req = httptest.NewRequest("POST", srv.pageURL()+"submit", strings.NewReader(`{"verdict":"approve"}`))
	req.Header.Set("Origin", "http://127.0.0.1:12345")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing token: got %d, want 403", rec.Code)
	}

	// Valid minimal approve omits defaults (compact token economy!)
	req = httptest.NewRequest("POST", srv.pageURL()+"submit", strings.NewReader(`{"verdict":"approve","direction":"on-track"}`))
	req.Header.Set("Origin", "http://127.0.0.1:12345")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Lavagna-Token", srv.token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid submit: got %d (%s)", rec.Code, rec.Body.String())
	}

	out := <-srv.resultCh
	var buf bytes.Buffer
	_ = encodeJSON(&buf, out.result)
	got := strings.TrimSpace(buf.String())
	want := `{"lavagna":"review","verdict":"approve"}`
	if got != want {
		t.Fatalf("compact JSON:\n got %s\nwant %s", got, want)
	}
}

func TestDiffWorkbenchEndToEndInBrowser(t *testing.T) {
	bundle := sampleBundle()
	var srv *reviewServer
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.handler().ServeHTTP(w, r)
	}))
	defer httpSrv.Close()

	host := strings.TrimPrefix(httpSrv.URL, "http://")
	srv = newReviewServer(host, bundle)

	b := cdptest.Start(t)
	p := b.Open(srv.pageURL(), 1280, 820)
	p.WaitFor(`document.querySelector('#app')?.dataset.state === 'ready'`)

	// Verify Compass critical-path pill and Diff card rendered
	p.WaitFor(`document.querySelector('#scope-pill')?.dataset.scope === 'critical'`)
	p.WaitFor(`document.querySelector('.diff-card.is-critical') !== null`)

	// Click line 3 (new side) in main.go to open inline composer
	p.MustEval(`(() => {
		const cells = [...document.querySelectorAll('.dline.add td.ln.clickable')];
		const target = cells.find(c => c.textContent.includes('3'));
		if (!target) throw new Error('line 3 not found');
		target.click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.composer-box textarea') !== null`)

	// Select Critical Path tag, enter comment, and save
	p.MustEval(`(() => {
		document.querySelector('.tag-chip[data-tag="critical-path"]').click();
		const ta = document.querySelector('.composer-box textarea');
		ta.value = 'Evita side-effect nel main';
		ta.dispatchEvent(new Event('input', {bubbles: true}));
		document.querySelector('.composer-box .primary-btn').click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.comment-card[data-tag="critical-path"]') !== null`)

	// Triage inline finding F-1 as waive
	p.MustEval(`(() => {
		const btn = [...document.querySelectorAll('.finding-card .mini-pill')].find(b => b.textContent === 'Waive');
		if (!btn) throw new Error('Waive button not found');
		btn.click();
	})()`, nil)

	// Open Compass drawer and mark AC-1 pass
	p.MustEval(`document.querySelector('#compass-toggle').click()`, nil)
	p.WaitFor(`!document.querySelector('#compass-drawer').hidden`)
	p.MustEval(`(() => {
		const btn = [...document.querySelectorAll('.ac-row .mini-pill')].find(b => b.textContent === 'Pass');
		if (!btn) throw new Error('Pass button not found');
		btn.click();
	})()`, nil)

	// Submit via primary button
	p.MustEval(`document.querySelector('#send-btn').click()`, nil)
	p.WaitFor(`document.querySelector('.done-card') !== null`)

	select {
	case out := <-srv.resultCh:
		if out.cancelled {
			t.Fatal("unexpected cancel")
		}
		r := out.result
		if r.Verdict != "changes" || r.Direction != "critical-path" {
			t.Fatalf("unexpected verdict/direction: %+v", r)
		}
		if len(r.Diff) != 1 || r.Diff[0].Path != "main.go" || r.Diff[0].Lines != "3" || r.Diff[0].Tag != "critical-path" {
			t.Fatalf("unexpected diff comments: %+v", r.Diff)
		}
		if r.Findings["F-1"].Decision != "waive" {
			t.Fatalf("unexpected finding decision: %+v", r.Findings)
		}
		if r.ACs["AC-1"] != "pass" {
			t.Fatalf("unexpected AC status: %+v", r.ACs)
		}
		bJSON, _ := json.Marshal(r)
		if len(bJSON) > 320 {
			t.Fatalf("expected compact JSON payload (<320 bytes), got %d: %s", len(bJSON), bJSON)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for submit result")
	}
}

func TestSpecAnnotationAndGrillingDecisionsInBrowser(t *testing.T) {
	md := strings.Join([]string{
		"# Lavagna Spec",
		"",
		"Every call persists state to disk forever.",
		"",
		"```flow Pipeline",
		"CLI -> UI: open",
		"```",
		"",
		"## Modello {id=\"model\"}",
		"- [oneshot] One-shot stateless {recommended} — Zero ledger",
		"- [stateful] Multi-round ledger — Complesso",
	}, "\n")
	doc := review.RenderMarkdown("doc-1", "docs/spec.md", md)
	bundle := &review.Bundle{
		Payload: review.Payload{
			Title:   doc.Title,
			Compass: review.Compass{Direction: "Keep lavagna lean", Scope: "focused"},
			Docs:    []review.DocView{doc},
		},
		Frames: map[string]*review.FrameBundle{},
		Assets: map[string]review.VisualAsset{},
	}

	var srv *reviewServer
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.handler().ServeHTTP(w, r)
	}))
	defer httpSrv.Close()
	srv = newReviewServer(strings.TrimPrefix(httpSrv.URL, "http://"), bundle)

	b := cdptest.Start(t)
	p := b.Open(srv.pageURL(), 1280, 820)
	p.WaitFor(`document.querySelector('#app')?.dataset.state === 'ready'`)
	p.WaitFor(`document.querySelector('.md-body svg') !== null`)

	// Select grilling decision option `oneshot`
	p.MustEval(`document.querySelector('.md-opt-btn[data-option="oneshot"]').click()`, nil)
	p.WaitFor(`document.querySelector('.md-opt-btn[data-option="oneshot"].on') !== null`)

	// Select text inside paragraph on line 3 and trigger mouseup -> floating popover -> Drift comment
	p.MustEval(`(() => {
		const para = document.querySelector('p.md-block[data-line-start="3"]');
		const textNode = [...para.childNodes].find(n => n.nodeType === 3 && n.textContent.includes('persists state'));
		const range = document.createRange();
		const idx = textNode.textContent.indexOf('persists state');
		range.setStart(textNode, idx);
		range.setEnd(textNode, idx + 'persists state'.length);
		const sel = window.getSelection();
		sel.removeAllRanges();
		sel.addRange(range);
		document.querySelector('#md-body').dispatchEvent(new MouseEvent('mouseup', {bubbles: true}));
	})()`, nil)
	p.WaitFor(`document.querySelector('#sel-popover') !== null`)
	p.MustEval(`(() => {
		const btn = [...document.querySelectorAll('#sel-popover button')].find(b => b.textContent === 'Drift');
		btn.click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.composer-box textarea') !== null`)
	p.MustEval(`(() => {
		const ta = document.querySelector('.composer-box textarea');
		ta.value = 'Resta stateless one-shot';
		ta.dispatchEvent(new Event('input', {bubbles: true}));
		document.querySelector('.composer-box .primary-btn').click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.comment-card[data-tag="drift"]') !== null`)

	// Submit
	p.MustEval(`document.querySelector('#send-btn').click()`, nil)
	p.WaitFor(`document.querySelector('.done-card') !== null`)

	select {
	case out := <-srv.resultCh:
		r := out.result
		if r.Verdict != "changes" || r.Direction != "drift" {
			t.Fatalf("unexpected verdict/direction: %+v", r)
		}
		if r.Choices["model"] != "oneshot" {
			t.Fatalf("expected choice model=oneshot, got %+v", r.Choices)
		}
		if len(r.Doc) != 1 || r.Doc[0].File != "docs/spec.md" || r.Doc[0].Lines != "3" || r.Doc[0].Quote != "persists state" || r.Doc[0].Tag != "drift" {
			t.Fatalf("unexpected doc comment: %+v", r.Doc)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for spec submit")
	}
}

