package live

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

	// Wrong Origin rejected
	req = httptest.NewRequest("POST", srv.pageURL()+"submit", strings.NewReader(`{"verdict":"approve"}`))
	req.Header.Set("Origin", "http://evil.example")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Lavagna-Token", srv.token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wrong origin: got %d, want 403", rec.Code)
	}

	// Non-PNG /crop rejected
	req = httptest.NewRequest("POST", srv.pageURL()+"crop", strings.NewReader("not-a-png"))
	req.Header.Set("Origin", "http://127.0.0.1:12345")
	req.Header.Set("Content-Type", "image/png")
	req.Header.Set("Lavagna-Token", srv.token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-png crop: got %d, want 415", rec.Code)
	}

	// Upload a valid PNG crop, then submit with a spoofed crop ID -> spoofed stripped and unused crop dir removed
	pngBytes := makeTestPNG(t, 8, 8, color.RGBA{10, 20, 30, 255})
	req = httptest.NewRequest("POST", srv.pageURL()+"crop", bytes.NewReader(pngBytes))
	req.Header.Set("Origin", "http://127.0.0.1:12345")
	req.Header.Set("Content-Type", "image/png")
	req.Header.Set("Lavagna-Token", srv.token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("valid crop: got %d (%s)", rec.Code, rec.Body.String())
	}
	srv.mu.Lock()
	cropDir := srv.cropDir
	srv.mu.Unlock()
	if cropDir == "" {
		t.Fatal("expected cropDir to be created")
	}

	// Valid submit with spoofed crop path strips spoofed crop and removes unreferenced cropDir
	req = httptest.NewRequest("POST", srv.pageURL()+"submit", strings.NewReader(`{"verdict":"approve","direction":"on-track","visual":[{"target":"a.png","x":0.5,"y":0.5,"comment":"hi","crop":"/etc/passwd"}]}`))
	req.Header.Set("Origin", "http://127.0.0.1:12345")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Lavagna-Token", srv.token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid submit: got %d (%s)", rec.Code, rec.Body.String())
	}
	out := <-srv.resultCh
	if len(out.result.Visual) != 1 || out.result.Visual[0].Crop != "" {
		t.Fatalf("spoofed crop must be stripped, got %+v", out.result.Visual)
	}
	if _, err := os.Stat(cropDir); !os.IsNotExist(err) {
		t.Fatalf("unused cropDir %q should have been removed on submit", cropDir)
	}

	// Minimal approve omits defaults (compact token economy!)
	srv2 := newReviewServer("127.0.0.1:12345", sampleBundle())
	req = httptest.NewRequest("POST", srv2.pageURL()+"submit", strings.NewReader(`{"verdict":"approve","direction":"on-track"}`))
	req.Header.Set("Origin", "http://127.0.0.1:12345")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Lavagna-Token", srv2.token)
	rec = httptest.NewRecorder()
	srv2.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("minimal approve: got %d", rec.Code)
	}
	out2 := <-srv2.resultCh
	var buf bytes.Buffer
	_ = encodeJSON(&buf, out2.result)
	got := strings.TrimSpace(buf.String())
	want := `{"lavagna":"review","verdict":"approve"}`
	if got != want {
		t.Fatalf("compact JSON:\n got %s\nwant %s", got, want)
	}

	// Cancel removes uploaded crop directory cleanly
	srv3 := newReviewServer("127.0.0.1:12345", sampleBundle())
	h3 := srv3.handler()
	req = httptest.NewRequest("POST", srv3.pageURL()+"crop", bytes.NewReader(pngBytes))
	req.Header.Set("Origin", "http://127.0.0.1:12345")
	req.Header.Set("Content-Type", "image/png")
	req.Header.Set("Lavagna-Token", srv3.token)
	rec = httptest.NewRecorder()
	h3.ServeHTTP(rec, req)
	srv3.mu.Lock()
	cancelDir := srv3.cropDir
	srv3.mu.Unlock()
	req = httptest.NewRequest("POST", srv3.pageURL()+"cancel", nil)
	req.Header.Set("Origin", "http://127.0.0.1:12345")
	req.Header.Set("Lavagna-Token", srv3.token)
	rec = httptest.NewRecorder()
	h3.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel: got %d", rec.Code)
	}
	if _, err := os.Stat(cancelDir); !os.IsNotExist(err) {
		t.Fatalf("cropDir %q should be removed on cancel", cancelDir)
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

	// Toggle Side-by-side and sidebar buttons; verify .diff-layout is never duplicated
	p.MustEval(`(() => {
		const splitBtn = [...document.querySelectorAll('.seg-toggle button')].find(b => b.textContent === 'Side-by-side');
		splitBtn.click();
	})()`, nil)
	p.WaitFor(`document.querySelector('table.diff-table.split') !== null && document.querySelectorAll('.diff-layout').length === 1`)

	// Click old-side gutter on context line 1 in Side-by-side mode -> composer must open
	p.MustEval(`(() => {
		const ctxLn = document.querySelector('table.diff-table.split td.ln.ctx');
		if (!ctxLn) throw new Error('context line gutter not found');
		ctxLn.click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.composer-box textarea') !== null`)

	// Switch back to Unified and select a range (line 2 -> Shift+click line 3)
	p.MustEval(`(() => {
		const uniBtn = [...document.querySelectorAll('.seg-toggle button')].find(b => b.textContent === 'Unified');
		uniBtn.click();
	})()`, nil)
	p.WaitFor(`document.querySelector('table.diff-table.unified') !== null && document.querySelectorAll('.diff-layout').length === 1`)

	p.MustEval(`(() => {
		const cells = [...document.querySelectorAll('.dline.add td.ln.clickable')];
		const l2 = cells.find(c => c.textContent.includes('2'));
		const l3 = cells.find(c => c.textContent.includes('3'));
		if (!l2 || !l3) throw new Error('lines 2-3 not found');
		l2.click();
		l3.dispatchEvent(new MouseEvent('click', {bubbles: true, shiftKey: true}));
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

	// Open Compass drawer, verify auto-generated SVG impact map, and mark AC-1 pass
	p.MustEval(`document.querySelector('#compass-toggle').click()`, nil)
	p.WaitFor(`!document.querySelector('#compass-drawer').hidden && document.querySelector('.compass-map-card svg') !== null`)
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
		if len(r.Diff) != 1 || r.Diff[0].Path != "main.go" || r.Diff[0].Lines != "2-3" || r.Diff[0].Tag != "critical-path" {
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
		"## Footer",
		"## Overall Note",
		"",
		"```mermaid Pipeline",
		"flowchart LR",
		"  CLI[lavagna spec] -->|open| UI[Browser +]",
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
	p.WaitFor(`!document.querySelector('#footer').hidden`)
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

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestVisualCanvasPinCropAndVariantPickInBrowser(t *testing.T) {
	dir := t.TempDir()
	aPath := filepath.Join(dir, "before.png")
	bPath := filepath.Join(dir, "after.png")
	_ = os.WriteFile(aPath, makeTestPNG(t, 200, 120, color.RGBA{30, 90, 160, 255}), 0o644)
	_ = os.WriteFile(bPath, makeTestPNG(t, 200, 120, color.RGBA{20, 140, 120, 255}), 0o644)

	bundle, err := review.Load(review.Request{
		Mode:    review.ModeView,
		Targets: []string{aPath, bPath},
		Cwd:     dir,
	})
	if err != nil {
		t.Fatal(err)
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
	p.WaitFor(`document.querySelectorAll('.vis-card img').length === 2`)
	p.WaitFor(`[...document.querySelectorAll('.vis-card img')].every(i => i.complete && i.naturalWidth === 200)`)

	// Click center of first image to place a spatial pin
	p.MustEval(`(() => {
		const img = document.querySelector('.vis-card[data-visual="before.png"] img');
		const r = img.getBoundingClientRect();
		img.dispatchEvent(new MouseEvent('click', {bubbles: true, clientX: r.left + r.width * 0.5, clientY: r.top + r.height * 0.5}));
	})()`, nil)
	p.WaitFor(`document.querySelector('.vis-composer-slot textarea') !== null`)

	// Enter comment and save pin (uploads PNG crop to /crop)
	p.MustEval(`(() => {
		const ta = document.querySelector('.vis-composer-slot textarea');
		ta.value = 'Allinea il pulsante';
		ta.dispatchEvent(new Event('input', {bubbles: true}));
		document.querySelector('.vis-composer-slot .primary-btn').click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.pin-dot:not(.draft)') !== null`)

	// Pick variant after.png
	p.MustEval(`(() => {
		const btn = document.querySelector('.vis-card[data-visual="after.png"] .filter-pill');
		btn.click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.vis-card.picked[data-visual="after.png"]') !== null`)

	// Submit
	p.MustEval(`document.querySelector('#send-btn').click()`, nil)
	p.WaitFor(`document.querySelector('.done-card') !== null`)

	select {
	case out := <-srv.resultCh:
		r := out.result
		if r.Pick != "after.png" {
			t.Fatalf("pick=%q, want after.png", r.Pick)
		}
		if len(r.Visual) != 1 || r.Visual[0].Target != "before.png" || r.Visual[0].Comment != "Allinea il pulsante" {
			t.Fatalf("unexpected visual pins: %+v", r.Visual)
		}
		cropPath := r.Visual[0].Crop
		if cropPath == "" {
			t.Fatalf("expected non-empty crop path in %+v", r.Visual[0])
		}
		defer os.RemoveAll(filepath.Dir(cropPath))
		cropBytes, err := os.ReadFile(cropPath)
		if err != nil || http.DetectContentType(cropBytes) != "image/png" {
			t.Fatalf("expected valid PNG crop at %q: err=%v", cropPath, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for visual submit")
	}
}

func TestHTMLVisualFrameIsolationInBrowser(t *testing.T) {
	dir := t.TempDir()
	hostileHTML := `<!doctype html><html><body><h1 id="status">init</h1><script>
	let leaked = false;
	try { if (window.parent.document.body) leaked = true; } catch (e) {}
	let opaqueOrigin = window.origin === 'null';
	window.parent.postMessage({probe: 'isolation', leaked: leaked, opaqueOrigin: opaqueOrigin}, '*');
	</script></body></html>`
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte(hostileHTML), 0o644)

	bundle, err := review.Load(review.Request{
		Mode:    review.ModeView,
		Targets: []string{dir},
		Cwd:     dir,
	})
	if err != nil {
		t.Fatal(err)
	}

	var srv *reviewServer
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.handler().ServeHTTP(w, r)
	}))
	defer httpSrv.Close()
	srv = newReviewServer(strings.TrimPrefix(httpSrv.URL, "http://"), bundle)

	// Verify frame endpoint returns 200 with strict frameCSP
	frameURL := httpSrv.URL + bundle.Payload.Visuals[0].FrameURL
	resp, err := http.Get(frameURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Security-Policy") != frameCSP {
		t.Fatalf("unexpected frame response: status=%d csp=%q", resp.StatusCode, resp.Header.Get("Content-Security-Policy"))
	}

	b := cdptest.Start(t)
	p := b.Open(srv.pageURL(), 1280, 820)
	// Install listener before/around load and reload so we reliably catch the frame's probe message
	p.WaitFor(`document.querySelector('#app')?.dataset.state === 'ready'`)
	p.MustEval(`(() => {
		window.__probe = null;
		window.addEventListener('message', (ev) => {
			if (ev.data && ev.data.probe === 'isolation') window.__probe = ev.data;
		});
		const f = document.querySelector('iframe.vis-frame');
		f.src = f.src;
	})()`, nil)
	p.WaitFor(`window.__probe !== null`)

	var probe struct {
		Leaked       bool `json:"leaked"`
		OpaqueOrigin bool `json:"opaqueOrigin"`
	}
	p.MustEval(`window.__probe`, &probe)
	if probe.Leaked || !probe.OpaqueOrigin {
		t.Fatalf("iframe isolation probe failed: %+v", probe)
	}
}


