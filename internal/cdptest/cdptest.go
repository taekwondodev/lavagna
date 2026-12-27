package cdptest

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	callTimeout             = 10 * time.Second
	gracefulShutdownTimeout = 5 * time.Second
	painted                 = `await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));`
)

type Browser struct {
	t         testing.TB
	w         *os.File
	writeMu   sync.Mutex
	mu        sync.Mutex
	next      int
	pending   map[int]chan message
	closed    bool
	contextID string
	shared    *Browser
}

var (
	sharedMu      sync.Mutex
	sharedBrowser *Browser
	sharedClean   func()
)

// UseShared launches one headless Chrome process shared across all tests in a
// package; each Start(t) call gets an isolated CDP BrowserContext (separate
// localStorage, cookies, and caches). Call the returned cleanup function from
// TestMain after m.Run().
func UseShared() func() {
	path := chromePath()
	if path == "" {
		return func() {}
	}
	dir, err := os.MkdirTemp("", "cdptest-shared-")
	if err != nil {
		return func() {}
	}
	b, stop, err := launch(path, dir)
	if err != nil {
		os.RemoveAll(dir)
		return func() {}
	}
	sharedMu.Lock()
	sharedBrowser = b
	sharedClean = func() {
		stop()
		os.RemoveAll(dir)
	}
	sharedMu.Unlock()
	return func() {
		sharedMu.Lock()
		clean := sharedClean
		sharedBrowser = nil
		sharedClean = nil
		sharedMu.Unlock()
		if clean != nil {
			clean()
		}
	}
}

type message struct {
	ID     int             `json:"id,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

type request struct {
	ID        int    `json:"id"`
	Method    string `json:"method"`
	Params    any    `json:"params,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

func chromePath() string {
	for _, p := range []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

func launch(path, userDataDir string) (*Browser, func(), error) {
	toChromeR, toChromeW, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	fromChromeR, fromChromeW, err := os.Pipe()
	if err != nil {
		toChromeR.Close()
		toChromeW.Close()
		return nil, nil, err
	}
	cmd := exec.Command(path, "--headless=new", "--remote-debugging-pipe", "--use-mock-keychain", "--password-store=basic",
		"--user-data-dir="+userDataDir, "--no-first-run", "--no-default-browser-check", "about:blank")
	cmd.ExtraFiles = []*os.File{toChromeR, fromChromeW}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		for _, f := range []*os.File{toChromeR, toChromeW, fromChromeR, fromChromeW} {
			f.Close()
		}
		return nil, nil, err
	}
	toChromeR.Close()
	fromChromeW.Close()
	b := &Browser{w: toChromeW, pending: map[int]chan message{}}
	go b.read(fromChromeR)
	stop := func() {
		processExit := make(chan error, 1)
		go func() { processExit <- cmd.Wait() }()
		killProcessGroup := func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		b.shutdown(processExit, gracefulShutdownTimeout, killProcessGroup)
		fromChromeR.Close()
	}
	return b, stop, nil
}

func Start(t testing.TB) *Browser {
	sharedMu.Lock()
	sb := sharedBrowser
	sharedMu.Unlock()
	if sb != nil {
		var ctx struct {
			BrowserContextID string `json:"browserContextId"`
		}
		raw, err := sb.call("", "Target.createBrowserContext", map[string]any{"disposeOnDetach": false})
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			sb.call("", "Target.disposeBrowserContext", map[string]any{"browserContextId": ctx.BrowserContextID})
		})
		return &Browser{t: t, shared: sb, contextID: ctx.BrowserContextID}
	}
	path := chromePath()
	if path == "" {
		t.Skip("no Chrome or Chromium installed")
	}
	b, stop, err := launch(path, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b.t = t
	t.Cleanup(stop)
	return b
}

func (b *Browser) core() *Browser {
	if b.shared != nil {
		return b.shared
	}
	return b
}

func (b *Browser) shutdown(processExit <-chan error, gracefulTimeout time.Duration, killProcessGroup func()) {
	deadline := time.Now().Add(gracefulTimeout)
	b.requestClose(deadline)

	gracefulExitTimer := time.NewTimer(time.Until(deadline))
	defer gracefulExitTimer.Stop()
	select {
	case exitError := <-processExit:
		if exitError != nil {
			killProcessGroup()
		}
	case <-gracefulExitTimer.C:
		killProcessGroup()
		<-processExit
	}
}

func (b *Browser) requestClose(deadline time.Time) {
	b.mu.Lock()
	b.next++
	id := b.next
	b.mu.Unlock()
	closeRequest := request{ID: id, Method: "Browser.close"}
	b.writeMu.Lock()
	if commandJSON, err := json.Marshal(closeRequest); err == nil {
		b.w.SetWriteDeadline(deadline)
		b.w.Write(append(commandJSON, 0))
	}
	b.w.Close()
	b.writeMu.Unlock()
}

func (b *Browser) read(r *os.File) {
	rd := bufio.NewReader(r)
	defer func() {
		b.mu.Lock()
		b.closed = true
		for id, ch := range b.pending {
			ch <- message{Error: json.RawMessage(`"browser pipe closed"`)}
			delete(b.pending, id)
		}
		b.mu.Unlock()
	}()
	for {
		raw, err := rd.ReadBytes(0)
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal(raw[:len(raw)-1], &m) != nil {
			continue
		}
		b.mu.Lock()
		ch := b.pending[m.ID]
		delete(b.pending, m.ID)
		b.mu.Unlock()
		if m.ID != 0 && ch != nil {
			ch <- m
		}
	}
}

func (b *Browser) call(session, method string, params any) (json.RawMessage, error) {
	c := b.core()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("browser closed")
	}
	c.next++
	id := c.next
	ch := make(chan message, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	removePending := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	raw, err := json.Marshal(request{ID: id, Method: method, Params: params, SessionID: session})
	if err != nil {
		removePending()
		return nil, err
	}
	c.writeMu.Lock()
	_, err = c.w.Write(append(raw, 0))
	c.writeMu.Unlock()
	if err != nil {
		removePending()
		return nil, err
	}
	timer := time.NewTimer(callTimeout)
	defer timer.Stop()
	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, m.Error)
		}
		return m.Result, nil
	case <-timer.C:
		removePending()
		return nil, fmt.Errorf("%s: timeout", method)
	}
}

func (b *Browser) must(into any, session, method string, params any) {
	b.t.Helper()
	raw, err := b.call(session, method, params)
	if err != nil {
		b.t.Fatal(err)
	}
	if into != nil {
		if err := json.Unmarshal(raw, into); err != nil {
			b.t.Fatalf("%s: %v", method, err)
		}
	}
}

type Page struct {
	t       testing.TB
	b       *Browser
	session string
}

func (b *Browser) Open(url string, width, height int) *Page {
	b.t.Helper()
	params := map[string]any{"url": "about:blank"}
	if b.contextID != "" {
		params["browserContextId"] = b.contextID
	}
	var target struct {
		TargetID string `json:"targetId"`
	}
	b.must(&target, "", "Target.createTarget", params)
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	b.must(&attached, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true})
	p := &Page{t: b.t, b: b, session: attached.SessionID}
	p.Resize(width, height, false)
	b.must(nil, p.session, "Page.navigate", map[string]any{"url": url})
	return p
}

func (p *Page) Resize(width, height int, mobile bool) {
	p.t.Helper()
	p.b.must(nil, p.session, "Emulation.setDeviceMetricsOverride",
		map[string]any{"width": width, "height": height, "deviceScaleFactor": 1, "mobile": mobile})
	p.WaitFor(fmt.Sprintf("innerWidth === %d && innerHeight === %d", width, height))
	p.MustEval("(async () => { "+painted+" })()", nil)
}

func (p *Page) eval(expr string, into any) error {
	raw, err := p.b.call(p.session, "Runtime.evaluate",
		map[string]any{"expression": expr, "returnByValue": true, "awaitPromise": true})
	if err != nil {
		return err
	}
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if r.ExceptionDetails != nil {
		return fmt.Errorf("%s: %s %s", expr, r.ExceptionDetails.Text, r.ExceptionDetails.Exception.Description)
	}
	if into == nil || r.Result.Value == nil {
		return nil
	}
	return json.Unmarshal(r.Result.Value, into)
}

func (p *Page) MustEval(expr string, into any) {
	p.t.Helper()
	if err := p.eval(expr, into); err != nil {
		p.t.Fatal(err)
	}
}

func (p *Page) WaitFor(expr string) {
	p.t.Helper()
	deadline := time.Now().Add(callTimeout)
	for {
		var ok bool
		if p.eval("Boolean("+expr+")", &ok) == nil && ok {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("timed out waiting for %s", expr)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// Navigate loads url in the page; pair it with EmulateMedia to start a page
// under emulated media features.
func (p *Page) Navigate(url string) {
	p.t.Helper()
	p.b.must(nil, p.session, "Page.navigate", map[string]any{"url": url})
}

// EmulateMedia overrides CSS media features such as prefers-color-scheme or
// prefers-reduced-motion for this page. It applies to later loads and to the
// current document.
func (p *Page) EmulateMedia(features map[string]string) {
	p.t.Helper()
	list := make([]map[string]string, 0, len(features))
	for name, value := range features {
		list = append(list, map[string]string{"name": name, "value": value})
	}
	p.b.must(nil, p.session, "Emulation.setEmulatedMedia", map[string]any{"features": list})
}

// Screenshot writes a PNG of the current viewport to path.
func (p *Page) Screenshot(path string) {
	p.t.Helper()
	var shot struct {
		Data string `json:"data"`
	}
	p.b.must(&shot, p.session, "Page.captureScreenshot", map[string]any{"format": "png"})
	raw, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		p.t.Fatal(err)
	}
}

// MouseMove moves the real pointer to (x, y) in CSS pixels, so :hover styles
// and pointer listeners respond as they would for a user.
func (p *Page) MouseMove(x, y float64) {
	p.t.Helper()
	p.b.must(nil, p.session, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y})
}

// Click presses and releases the left mouse button at (x, y) in CSS pixels.
// Modifiers follow CDP: 8 is Shift.
func (p *Page) Click(x, y float64, modifiers int) {
	p.t.Helper()
	p.MouseMove(x, y)
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		p.b.must(nil, p.session, "Input.dispatchMouseEvent", map[string]any{
			"type": kind, "x": x, "y": y, "button": "left", "clickCount": 1, "modifiers": modifiers,
		})
	}
}

// ClickSelector clicks the centre of the visible part of the first element
// matching selector with a real mouse event and fails if it is missing or
// off-screen.
func (p *Page) ClickSelector(selector string, modifiers int) {
	p.t.Helper()
	var box struct {
		X, Y float64
		OK   bool
	}
	p.MustEval(fmt.Sprintf(`(() => {
		const el = document.querySelector(%q);
		if (!el) return {OK: false};
		el.scrollIntoView({block: "nearest", inline: "nearest"});
		const r = el.getBoundingClientRect();
		const left = Math.max(r.left, 0), right = Math.min(r.right, innerWidth);
		const top = Math.max(r.top, 0), bottom = Math.min(r.bottom, innerHeight);
		return {X: (left + right) / 2, Y: (top + bottom) / 2, OK: right > left && bottom > top};
	})()`, selector), &box)
	if !box.OK {
		p.t.Fatalf("no visible element for %s", selector)
	}
	p.Click(box.X, box.Y, modifiers)
}

// Press dispatches a real key press. key is a DOM key value such as "Enter",
// "Escape", or "j"; modifiers follow CDP (2 is Ctrl, 4 is Meta, 8 is Shift).
func (p *Page) Press(key string, modifiers int) {
	p.t.Helper()
	params := map[string]any{"type": "keyDown", "key": key, "modifiers": modifiers}
	switch key {
	case "Enter":
		params["code"] = "Enter"
		params["windowsVirtualKeyCode"] = 13
		if modifiers == 0 {
			params["text"] = "\r" // activates a focused button like a real key press
		}
	case "Escape":
		params["code"] = "Escape"
		params["windowsVirtualKeyCode"] = 27
	default:
		if len(key) == 1 && modifiers&^8 == 0 {
			params["text"] = key
		}
	}
	p.b.must(nil, p.session, "Input.dispatchKeyEvent", params)
	params["type"] = "keyUp"
	delete(params, "text")
	p.b.must(nil, p.session, "Input.dispatchKeyEvent", params)
}

// Type inserts text at the focused element as if typed by the user.
func (p *Page) Type(text string) {
	p.t.Helper()
	p.b.must(nil, p.session, "Input.insertText", map[string]any{"text": text})
}
