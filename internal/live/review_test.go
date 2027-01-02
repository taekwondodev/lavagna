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
	review.AnnotateCriticalPaths("", files)
	findings := []review.Finding{
		{ID: "F-1", Severity: "hard", Path: "main.go", Line: 3, Title: "Avoid println in production"},
	}
	diff := &review.DiffView{Range: "working tree", Files: files}
	review.AttachFindingCounts(diff, findings)
	return &review.Bundle{
		Payload: review.Payload{
			Title:         "demo",
			TitleExplicit: true,
			Repo:          "demo",
			Branch:        "feat/test",
			Range:         "working tree",
			ACs:           []review.ACItem{{ID: "AC-1", Text: "Zero deps"}},
			Findings:      findings,
			Diff:          diff,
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
	req = httptest.NewRequest("POST", srv.pageURL()+"submit", strings.NewReader(`{"verdict":"approve","visual":[{"target":"a.png","x":0.5,"y":0.5,"comment":"hi","crop":"/etc/passwd"}]}`))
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
	req = httptest.NewRequest("POST", srv2.pageURL()+"submit", strings.NewReader(`{"verdict":"approve"}`))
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

	// Verify the critical diff card and explicit topbar title rendered
	p.WaitFor(`!document.querySelector('#brand-title').hidden && document.querySelector('#brand-title').textContent === 'demo'`)
	p.WaitFor(`document.querySelector('.diff-card.is-critical') !== null`)

	// Toggle Side by side; verify the diff pane is never duplicated
	p.MustEval(`document.querySelector('.diff-modes button[data-value="split"]').click()`, nil)
	p.WaitFor(`document.querySelector('table.diff-table.split') !== null && document.querySelectorAll('.diff-scroll').length === 1`)

	// Click old-side gutter on context line 1 in Side by side mode -> composer must open
	p.MustEval(`(() => {
		const ctxLn = document.querySelector('table.diff-table.split td.ln.ctx');
		if (!ctxLn) throw new Error('context line gutter not found');
		ctxLn.click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.composer-box textarea') !== null`)

	// Switch back to Unified and select a range (line 2 -> Shift+click line 3)
	p.MustEval(`document.querySelector('.diff-modes button[data-value="unified"]').click()`, nil)
	p.WaitFor(`document.querySelector('table.diff-table.unified') !== null && document.querySelectorAll('.diff-scroll').length === 1`)

	p.MustEval(`(() => {
		const cells = [...document.querySelectorAll('.dline.add td.ln.clickable')];
		const l2 = cells.find(c => c.textContent.includes('2'));
		const l3 = cells.find(c => c.textContent.includes('3'));
		if (!l2 || !l3) throw new Error('lines 2-3 not found');
		l2.click();
		l3.dispatchEvent(new MouseEvent('click', {bubbles: true, shiftKey: true}));
	})()`, nil)
	p.WaitFor(`document.querySelector('.composer-box textarea') !== null`)

	// Select the Off scope tag, enter a comment, and save
	p.MustEval(`(() => {
		document.querySelector('.tag-chip[data-tag="drift"]').click();
		const ta = document.querySelector('.composer-box textarea');
		ta.value = 'Avoid side effects in main';
		ta.dispatchEvent(new Event('input', {bubbles: true}));
		document.querySelector('.composer-box .add-note-btn').click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.comment-card[data-tag="drift"]') !== null`)

	// Triage inline finding F-1 as waive
	p.MustEval(`document.querySelector('.finding-card[data-finding="F-1"] .mini-pill[data-value="waive"]').click()`, nil)

	// Open the Checklist from the topbar and mark AC-1 pass
	p.MustEval(`document.querySelector('#checklist-toggle').click()`, nil)
	p.WaitFor(`!document.querySelector('#checklist-drawer').hidden && document.querySelector('#checklist-drawer svg') === null`)
	p.MustEval(`document.querySelector('.ac-row[data-ac="AC-1"] .mini-pill[data-value="pass"]').click()`, nil)

	// Submit via primary button
	p.MustEval(`document.querySelector('#send-btn').click()`, nil)
	p.WaitFor(`document.querySelector('.done-card') !== null`)

	select {
	case out := <-srv.resultCh:
		if out.cancelled {
			t.Fatal("unexpected cancel")
		}
		r := out.result
		if r.Verdict != "changes" {
			t.Fatalf("unexpected verdict: %+v", r)
		}
		if len(r.Diff) != 1 || r.Diff[0].Path != "main.go" || r.Diff[0].Lines != "2-3" || r.Diff[0].Tag != "drift" {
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
		"## Model {id=\"model\"}",
		"- [oneshot] One-shot stateless {recommended} — Zero ledger",
		"- [stateful] Multi-round ledger — Complex",
	}, "\n")
	doc := review.RenderMarkdown("doc-1", "docs/spec.md", md)
	bundle := &review.Bundle{
		Payload: review.Payload{
			Title: doc.Title,
			Docs:  []review.DocView{doc},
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

	// Select text inside paragraph on line 3 and trigger mouseup -> floating popover -> Off scope comment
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
	p.MustEval(`document.querySelector('#sel-popover button[data-tag="drift"]').click()`, nil)
	p.WaitFor(`document.querySelector('.composer-box textarea') !== null`)
	p.MustEval(`(() => {
		const ta = document.querySelector('.composer-box textarea');
		ta.value = 'Stay stateless and one-shot';
		ta.dispatchEvent(new Event('input', {bubbles: true}));
		document.querySelector('.composer-box .add-note-btn').click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.comment-card[data-tag="drift"]') !== null`)

	// Submit
	p.MustEval(`document.querySelector('#send-btn').click()`, nil)
	p.WaitFor(`document.querySelector('.done-card') !== null`)

	select {
	case out := <-srv.resultCh:
		r := out.result
		if r.Verdict != "changes" {
			t.Fatalf("unexpected verdict: %+v", r)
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
		ta.value = 'Align the button';
		ta.dispatchEvent(new Event('input', {bubbles: true}));
		document.querySelector('.vis-composer-slot .add-note-btn').click();
	})()`, nil)
	p.WaitFor(`document.querySelector('.pin-dot:not(.draft)') !== null`)

	// Pick variant after.png
	p.MustEval(`(() => {
		const btn = document.querySelector('.vis-card[data-visual="after.png"] .pick-btn');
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
		if len(r.Visual) != 1 || r.Visual[0].Target != "before.png" || r.Visual[0].Comment != "Align the button" {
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

	// Standalone HTML file must serve only itself (no sibling file exposure, no failure on unrelated sibling symlinks).
	soloDir := t.TempDir()
	soloHTML := filepath.Join(soloDir, "page.html")
	_ = os.WriteFile(soloHTML, []byte("<!doctype html><html><body><h1>Solo</h1></body></html>"), 0o644)
	_ = os.WriteFile(filepath.Join(soloDir, "secrets.json"), []byte(`{"secret":"nope"}`), 0o644)
	_ = os.Symlink("/etc/hosts", filepath.Join(soloDir, "unrelated.link"))

	soloBundle, err := review.Load(review.Request{
		Mode:    review.ModeView,
		Targets: []string{soloHTML},
		Cwd:     soloDir,
	})
	if err != nil {
		t.Fatalf("standalone HTML load failed: %v", err)
	}
	var soloSrv *reviewServer
	soloHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		soloSrv.handler().ServeHTTP(w, r)
	}))
	defer soloHTTP.Close()
	soloSrv = newReviewServer(strings.TrimPrefix(soloHTTP.URL, "http://"), soloBundle)

	soloFrameURL := soloHTTP.URL + soloBundle.Payload.Visuals[0].FrameURL
	soloResp, err := http.Get(soloFrameURL)
	if err != nil {
		t.Fatal(err)
	}
	soloResp.Body.Close()
	if soloResp.StatusCode != http.StatusOK || soloResp.Header.Get("Content-Security-Policy") != frameCSP {
		t.Fatalf("standalone frame response: status=%d csp=%q", soloResp.StatusCode, soloResp.Header.Get("Content-Security-Policy"))
	}
	siblingURL := strings.TrimSuffix(soloFrameURL, "page.html") + "secrets.json"
	sibResp, err := http.Get(siblingURL)
	if err != nil {
		t.Fatal(err)
	}
	sibResp.Body.Close()
	if sibResp.StatusCode != http.StatusNotFound {
		t.Fatalf("standalone HTML exposed sibling secrets.json: status=%d, want 404", sibResp.StatusCode)
	}
}

func TestMarkdownAndDiffXSSSanitizationInBrowser(t *testing.T) {
	files := review.ParseUnifiedDiff(strings.Join([]string{
		"diff --git a/xss.html b/xss.html",
		"--- a/xss.html",
		"+++ b/xss.html",
		"@@ -1,1 +1,2 @@",
		" <div>safe</div>",
		"+<script>window.__xss = 'diff';</script><img src=x onerror=\"window.__xss='img'\">",
	}, "\n"))
	md := strings.Join([]string{
		"# XSS Probe",
		"",
		`Raw <script>window.__xss = 'md';</script> and <img src=x onerror="window.__xss='mdimg'">`,
		"",
		`[bad-js](javascript:window.__xss='js') [bad-data](data:text/html,<script>window.__xss='data'</script>) [safe](https://example.com)`,
		"",
		"```mermaid",
		"flowchart LR",
		`  A["<script>window.__xss='svg'</script>"] --> B[Done]`,
		"```",
	}, "\n")
	doc := review.RenderMarkdown("doc-xss", "docs/xss.md", md)
	review.AnnotateCriticalPaths("", files)
	bundle := &review.Bundle{
		Payload: review.Payload{
			Title: "xss-check",
			Diff:  &review.DiffView{Range: "working tree", Files: files},
			Docs:  []review.DocView{doc},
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

	// Check Changes tab rendered escaped script text without executing it.
	p.MustEval(`document.querySelector('#tabs button[data-tab="docs"]').click()`, nil)
	p.WaitFor(`document.querySelector('#md-body svg') !== null`)

	var res struct {
		XSS            string
		ScriptCount    int
		ImgCount       int
		UnsafeLinks    int
		SafeLinkOK     bool
		EscapedDiff    bool
		EscapedDiffImg bool
		EscapedMD      bool
		EscapedMDImg   bool
		EscapedSVG     bool
	}
	p.MustEval(`(() => ({
		XSS: String(window.__xss || ''),
		ScriptCount: document.querySelectorAll('#md-body script, #diff-scroll script').length,
		ImgCount: document.querySelectorAll('#md-body img, #diff-scroll img').length,
		UnsafeLinks: [...document.querySelectorAll('#md-body a[href]')].filter(a => /^(javascript|data):/i.test(a.getAttribute('href') || '')).length,
		SafeLinkOK: document.querySelector('#md-body a[href="https://example.com"]') !== null,
		EscapedDiff: (document.querySelector('#diff-scroll')?.textContent || '').includes("<script>window.__xss = 'diff';</script>"),
		EscapedDiffImg: (document.querySelector('#diff-scroll')?.textContent || '').includes("<img src=x onerror=\"window.__xss='img'\">"),
		EscapedMD: (document.querySelector('#md-body')?.textContent || '').includes("<script>window.__xss = 'md';</script>"),
		EscapedMDImg: (document.querySelector('#md-body')?.textContent || '').includes("<img src=x onerror=\"window.__xss='mdimg'\">"),
		EscapedSVG: (document.querySelector('#md-body svg')?.textContent || '').includes("<script>window.__xss='svg'</script>")
	}))()`, &res)
	if res.XSS != "" || res.ScriptCount != 0 || res.ImgCount != 0 || res.UnsafeLinks != 0 || !res.SafeLinkOK || !res.EscapedDiff || !res.EscapedDiffImg || !res.EscapedMD || !res.EscapedMDImg || !res.EscapedSVG {
		t.Fatalf("XSS sanitization failed in live browser DOM: %+v", res)
	}
}

func TestBenchWorkbenchNavigationNotesAndSubmitInBrowser(t *testing.T) {
	u := openUI(t, benchBundle(), uiOptions{})
	p := u.p

	// 1. Hero SVG bars, dashed target line, winner badge, summary, and directional deltas.
	p.WaitFor(`document.querySelectorAll('.bench-hero-svg .bench-bar').length === 5`)
	u.wantText(".bench-winner", "Winner: v4")
	u.wantText(".bench-summary", "Lower frame time across all runs; v4 hits the 60 fps target.")
	u.wantText(".bench-target-label", "60 fps, 16.7 ms")
	u.wantText(".bench-metric-sub", "Scroll the grid, ms")
	u.wantText(`.bench-metric-row[data-metric="scroll"] .bench-delta.delta-good`, "-42%")
	u.wantText(`.bench-metric-row[data-metric="pass"] .bench-delta.delta-good`, "+27%")
	u.wantText(`.bench-metric-row[data-metric="memory"] .bench-delta.delta-bad`, "+18%")
	u.wantText(`.bench-metric-row[data-metric="score"] .bench-delta.delta-neutral`, "+14%")

	// 2. ArrowDown and clicking a metric row update the hero chart subtitle.
	p.Press("ArrowDown", 0)
	u.wantText(".bench-metric-sub", "Pass rate, %")
	u.click(`.bench-metric-row[data-metric="memory"]`)
	u.wantText(".bench-metric-sub", "Peak memory, MB")

	// 3. Clicking a bar switches compare run; changing baseline select updates deltas.
	u.click(`.bench-bar[data-run-id="v2"]`)
	u.wantText(".bench-cmp-name", "v2")
	u.wantText(`.bench-metric-row[data-metric="scroll"] .bench-delta.delta-good`, "-13%")
	p.MustEval(`(() => {
		const sel = document.querySelector('.bench-base-select');
		sel.value = 'v3';
		sel.dispatchEvent(new Event('change', {bubbles: true}));
	})()`, nil)
	u.wantText(`.bench-metric-row[data-metric="scroll"] .bench-delta.delta-bad`, "+15%")

	// Switch back to v1 vs v4 for cases checks.
	p.MustEval(`(() => {
		const sel = document.querySelector('.bench-base-select');
		sel.value = 'v1';
		sel.dispatchEvent(new Event('change', {bubbles: true}));
	})()`, nil)
	u.click(`.bench-bar[data-run-id="v4"]`)

	// 4. Cases filter buttons (Flipped default -> Failed -> All).
	var flippedCount, failedCount, allCount int
	p.MustEval(`document.querySelectorAll('.bench-case-group').length`, &flippedCount)
	if flippedCount != 2 {
		t.Fatalf("flipped case count = %d, want 2", flippedCount)
	}
	u.click(`.bench-case-filters button[data-filter="failed"]`)
	p.MustEval(`document.querySelectorAll('.bench-case-group').length`, &failedCount)
	if failedCount != 1 {
		t.Fatalf("failed case count = %d, want 1", failedCount)
	}
	u.click(`.bench-case-filters button[data-filter="all"]`)
	p.MustEval(`document.querySelectorAll('.bench-case-group').length`, &allCount)
	if allCount != 4 {
		t.Fatalf("all case count = %d, want 4", allCount)
	}

	// 4b. Case + focuses its live composer; adding, removing, and Undo work end-to-end.
	u.click(`.bench-case-group[data-case-id="c1"] .bench-note-btn`)
	p.WaitFor(`document.querySelector('.bench-case-group .bench-row-composer textarea') === document.activeElement`)
	p.Type("Fixed jitter")
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelector('.bench-case-group[data-case-id="c1"] .bench-row-notes .comment-card') !== null`)
	u.click(`.bench-case-group[data-case-id="c1"] .comment-del`)
	p.WaitFor(`document.querySelector('.bench-case-group[data-case-id="c1"] .bench-row-notes') === null && !document.querySelector('#toast').hidden`)
	u.click("#toast-action")
	p.WaitFor(`document.querySelector('.bench-case-group[data-case-id="c1"] .bench-row-notes .comment-card') !== null`)
	u.click(`.bench-case-group[data-case-id="c1"] .comment-del`)
	p.WaitFor(`document.querySelector('.bench-case-group[data-case-id="c1"] .bench-row-notes') === null`)

	// 5. Add a bench note + Choose v4 + submit produces compact JSON (default fix tag omitted).
	u.click(`.bench-metric-row[data-metric="scroll"] .bench-note-btn`)
	p.WaitFor(`document.querySelector('.bench-row-composer textarea') === document.activeElement`)
	p.Type("Looks great below 16.7ms")
	u.click(".add-note-btn")
	p.WaitFor(`document.querySelector('.bench-row-notes .comment-card') !== null`)
	u.click(".bench-card-foot .pick-btn")
	u.click("#send-btn")

	out := u.result()
	if out.cancelled {
		t.Fatal("unexpected cancel")
	}
	r := out.result
	if r.Verdict != "changes" || r.Pick != "v4" || len(r.Bench) != 1 {
		t.Fatalf("unexpected result: %+v", r)
	}
	if r.Bench[0].Metric != "scroll" || r.Bench[0].Run != "v4" || r.Bench[0].Comment != "Looks great below 16.7ms" || r.Bench[0].Tag != "" {
		t.Fatalf("unexpected bench comment: %+v", r.Bench[0])
	}

	// 6. XSS check: hostile strings in bench fields must not execute or inject HTML.
	xss := `<img src=x onerror=window.__xss=1>`
	xssBundle := &review.Bundle{
		Payload: review.Payload{
			Title: xss,
			Bench: &review.BenchView{
				Title:   xss,
				Summary: xss,
				Runs:    []review.BenchRun{{ID: "r1", Label: xss}, {ID: "r2", Label: "clean"}},
				Metrics: []review.BenchMetric{{ID: "m1", Label: xss, Values: map[string]float64{"r1": 10, "r2": 8}}},
				Cases:   []review.BenchCase{{ID: "c1", Label: xss, Status: map[string]string{"r1": "fail", "r2": "pass"}, Note: map[string]string{"r2": xss}}},
			},
		},
		Frames: map[string]*review.FrameBundle{},
		Assets: map[string]review.VisualAsset{},
	}
	ux := openUI(t, xssBundle, uiOptions{})
	var xssRes struct {
		XSS      string
		ImgCount int
		HasText  bool
	}
	ux.p.MustEval(`(() => ({
		XSS: String(window.__xss || ''),
		ImgCount: document.querySelectorAll('.bench-pane img').length,
		HasText: (document.querySelector('.bench-title')?.textContent || '').includes('<img src=x')
	}))()`, &xssRes)
	if xssRes.XSS != "" || xssRes.ImgCount != 0 || !xssRes.HasText {
		t.Fatalf("XSS probe failed on Benchmarks view: %+v", xssRes)
	}
}
