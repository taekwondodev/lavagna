package cdptest

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	callTimeout             = 10 * time.Second
	gracefulShutdownTimeout = 5 * time.Second
)

type Browser struct {
	t         testing.TB
	w         *os.File
	writeMu   sync.Mutex
	mu        sync.Mutex
	next      int
	pending   map[int]chan message
	paused    map[string][]string
	frames    map[string]string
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
// localStorage, cookies, caches, and service workers). Call the returned
// cleanup function from TestMain after m.Run().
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
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     json.RawMessage `json:"error,omitempty"`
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
	b := &Browser{w: toChromeW, pending: map[int]chan message{}, paused: map[string][]string{}, frames: map[string]string{}}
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
		switch m.Method {
		case "Fetch.requestPaused":
			var p struct {
				RequestID string `json:"requestId"`
			}
			json.Unmarshal(m.Params, &p)
			b.paused[m.SessionID] = append(b.paused[m.SessionID], p.RequestID)
		case "Target.attachedToTarget":
			var a struct {
				SessionID  string `json:"sessionId"`
				TargetInfo struct {
					Type     string `json:"type"`
					TargetID string `json:"targetId"`
				} `json:"targetInfo"`
			}
			json.Unmarshal(m.Params, &a)
			if a.TargetInfo.Type == "iframe" {
				b.frames[a.TargetInfo.TargetID] = a.SessionID
			}
		case "Target.detachedFromTarget":
			var d struct {
				SessionID string `json:"sessionId"`
				TargetID  string `json:"targetId"`
			}
			json.Unmarshal(m.Params, &d)
			if b.frames[d.TargetID] == d.SessionID {
				delete(b.frames, d.TargetID)
			}
		}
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
	target  string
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
	p := &Page{t: b.t, b: b, target: target.TargetID, session: attached.SessionID}
	b.must(nil, p.session, "Target.setAutoAttach",
		map[string]any{"autoAttach": true, "waitForDebuggerOnStart": false, "flatten": true})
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

func (p *Page) Reload() {
	p.t.Helper()
	p.b.must(nil, p.session, "Page.reload", map[string]any{})
}

func (p *Page) eval(expr string, into any) error { return p.b.eval(p.session, expr, into) }

func (b *Browser) eval(session, expr string, into any) error {
	raw, err := b.call(session, "Runtime.evaluate",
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
	waitFor(p.t, p.eval, expr)
}

func waitFor(t testing.TB, eval func(string, any) error, expr string) {
	t.Helper()
	deadline := time.Now().Add(callTimeout)
	for {
		var ok bool
		if eval("Boolean("+expr+")", &ok) == nil && ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", expr)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func (p *Page) Click(selector string) {
	p.t.Helper()
	p.ClickTimes(selector, 1)
}

func (p *Page) center(selector string) (pt point) {
	p.t.Helper()
	p.b.must(nil, p.session, "Page.bringToFront", map[string]any{})
	p.MustEval(fmt.Sprintf(`(async () => {
		const el = document.querySelector(%q);
		let last = '';
		for (let i = 0; i < 30; i++) {
			el.scrollIntoView({block: 'center'});
			%s
			const r = el.getBoundingClientRect();
			const pt = {X: r.left + r.width / 2, Y: r.top + r.height / 2};
			const hit = document.elementFromPoint(pt.X, pt.Y);
			const key = pt.X + ',' + pt.Y;
			if (hit && el.contains(hit) && (i === 0 || key === last)) return pt;
			last = key;
		}
		const r = el.getBoundingClientRect();
		return {X: r.left + r.width / 2, Y: r.top + r.height / 2};
	})()`, selector, painted), &pt)
	return pt
}

func (p *Page) ClickTimes(selector string, n int) {
	p.t.Helper()
	p.press(p.aim(selector), n)
}

func (p *Page) aim(selector string) point {
	p.t.Helper()
	deadline := time.Now().Add(callTimeout)
	for {
		pt := p.center(selector)
		p.MustEval(tracking, nil)
		p.hover(pt)
		var routed bool
		p.MustEval(reached(selector), &routed)
		if routed {
			return pt
		}
		p.repaint()
		if time.Now().After(deadline) {
			p.t.Fatalf("the pointer never reached %s", selector)
		}
	}
}

func reached(selector string) string {
	return fmt.Sprintf(`Boolean(window.cdptestHover && document.querySelector(%q).contains(cdptestHover))`, selector)
}

const tracking = `window.cdptestHover = null; if (!window.cdptestTracking) { window.cdptestTracking = true; addEventListener('pointermove', e => { cdptestHover = e.target; }, true); }`

func (p *Page) repaint() {
	p.t.Helper()
	p.MustEval(`(async () => {
		const frames = () => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		document.documentElement.style.opacity = '0.999';
		await frames();
		document.documentElement.style.opacity = '';
		await frames();
	})()`, nil)
}

func (p *Page) hover(pt point) {
	p.t.Helper()
	for _, dx := range []float64{1, 0} {
		p.b.must(nil, p.session, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": pt.X + dx, "y": pt.Y})
	}
}

type point struct{ X, Y float64 }

const painted = `await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));`

func (p *Page) press(pt point, n int) {
	p.t.Helper()
	for i := 0; i < n; i++ {
		for _, typ := range []string{"mousePressed", "mouseReleased"} {
			p.b.must(nil, p.session, "Input.dispatchMouseEvent",
				map[string]any{"type": typ, "x": pt.X, "y": pt.Y, "button": "left", "clickCount": 1})
		}
	}
}

func (p *Page) Type(selector, text string) {
	p.t.Helper()
	p.Click(selector)
	p.Insert(text)
}

func (p *Page) Insert(text string) {
	p.t.Helper()
	p.b.must(nil, p.session, "Input.insertText", map[string]any{"text": text})
}

func (p *Page) Hold(urlPattern string) {
	p.t.Helper()
	p.b.must(nil, p.session, "Fetch.enable", map[string]any{"patterns": []map[string]string{{"urlPattern": urlPattern}}})
}

func (p *Page) Held() []string {
	c := p.b.core()
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.paused[p.session]...)
}

func (p *Page) Release(id string) {
	p.t.Helper()
	c := p.b.core()
	c.mu.Lock()
	if list := c.paused[p.session]; len(list) > 0 {
		if i := slices.Index(list, id); i >= 0 {
			c.paused[p.session] = slices.Delete(list, i, i+1)
		}
	}
	c.mu.Unlock()
	p.b.must(nil, p.session, "Fetch.continueRequest", map[string]any{"requestId": id})
}

func (p *Page) Press(key string, keyCode, modifiers int) {
	p.t.Helper()
	for _, typ := range []string{"rawKeyDown", "keyUp"} {
		p.b.must(nil, p.session, "Input.dispatchKeyEvent",
			map[string]any{"type": typ, "key": key, "code": key, "windowsVirtualKeyCode": keyCode, "modifiers": modifiers})
	}
}

type Frame struct {
	p        *Page
	selector string
}

func (p *Page) Frame(selector string) *Frame { return &Frame{p: p, selector: selector} }

func (f *Frame) eval(expr string, into any) error {
	session, err := f.session()
	if err != nil {
		return err
	}
	return f.p.b.eval(session, expr, into)
}

func (f *Frame) session() (string, error) {
	raw, err := f.p.b.call(f.p.session, "Runtime.evaluate", map[string]any{"expression": fmt.Sprintf("document.querySelector(%q)", f.selector)})
	if err != nil {
		return "", err
	}
	var found struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &found); err != nil || found.Result.ObjectID == "" {
		return "", fmt.Errorf("no %s in the page", f.selector)
	}
	raw, err = f.p.b.call(f.p.session, "DOM.describeNode", map[string]any{"objectId": found.Result.ObjectID})
	f.p.b.call(f.p.session, "Runtime.releaseObject", map[string]any{"objectId": found.Result.ObjectID})
	if err != nil {
		return "", err
	}
	var owner struct {
		Node struct {
			FrameID string `json:"frameId"`
		} `json:"node"`
	}
	if err := json.Unmarshal(raw, &owner); err != nil {
		return "", err
	}
	c := f.p.b.core()
	c.mu.Lock()
	defer c.mu.Unlock()
	if session := c.frames[owner.Node.FrameID]; session != "" {
		return session, nil
	}
	return "", fmt.Errorf("%s has no attached document", f.selector)
}

func (f *Frame) MustEval(expr string, into any) {
	f.p.t.Helper()
	waitFor(f.p.t, f.eval, "document.readyState === 'complete'")
	if err := f.eval(expr, into); err != nil {
		f.p.t.Fatal(err)
	}
}

func (f *Frame) WaitFor(expr string) {
	f.p.t.Helper()
	waitFor(f.p.t, f.eval, expr)
}

func (f *Frame) Click(selector string) {
	f.p.t.Helper()
	f.p.b.must(nil, f.p.session, "Page.bringToFront", map[string]any{})
	waitFor(f.p.t, f.eval, "document.readyState === 'complete'")
	deadline := time.Now().Add(callTimeout)
	for i, last := 0, (point{-1, -1}); ; i++ {
		session, err := f.session()
		if err != nil {
			f.p.t.Fatal(err)
		}
		var inner struct {
			X, Y float64
			Hit  bool
		}
		if err := f.p.b.eval(session, fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			const r = el.getBoundingClientRect();
			const x = r.left + r.width / 2, y = r.top + r.height / 2;
			const hit = document.elementFromPoint(x, y);
			return {X: x, Y: y, Hit: Boolean(hit && el.contains(hit))};
		})()`, selector), &inner); err != nil {
			f.p.t.Fatal(err)
		}
		var at point
		f.p.MustEval(fmt.Sprintf(`(async () => {
			const el = document.querySelector(%q);
			window.scrollBy({top: el.getBoundingClientRect().top + el.clientTop + %f - innerHeight / 2, behavior: 'instant'});
			%s
			const r = el.getBoundingClientRect();
			return {X: r.left + el.clientLeft, Y: r.top + el.clientTop};
		})()`, f.selector, inner.Y, painted), &at)
		at = point{at.X + inner.X, at.Y + inner.Y}
		if inner.Hit && (i == 0 || at == last) {
			f.p.b.eval(session, tracking, nil)
			f.p.hover(at)
			var routed bool
			if err := f.p.b.eval(session, reached(selector), &routed); err == nil && routed {
				f.p.press(at, 1)
				return
			}
			f.p.repaint()
		}
		if time.Now().After(deadline) {
			f.p.t.Fatalf("%s in %s never settled under the pointer", selector, f.selector)
		}
		last = at
	}
}

type DragItem struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

func (p *Page) Drop(selector string, files []string, items ...DragItem) {
	p.t.Helper()
	pt := p.aim(selector)
	data := map[string]any{"items": append([]DragItem{}, items...), "files": append([]string{}, files...), "dragOperationsMask": 1}
	for _, typ := range []string{"dragEnter", "dragOver", "drop"} {
		p.b.must(nil, p.session, "Input.dispatchDragEvent", map[string]any{"type": typ, "x": pt.X, "y": pt.Y, "data": data})
	}
}

func (p *Page) Paste(mimeType string, data []byte) {
	p.t.Helper()
	params := map[string]any{"permissions": []string{"clipboardReadWrite", "clipboardSanitizedWrite"}}
	if p.b.contextID != "" {
		params["browserContextId"] = p.b.contextID
	}
	p.b.must(nil, "", "Browser.grantPermissions", params)
	p.b.must(nil, p.session, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true})
	encoded, _ := json.Marshal(data)
	p.MustEval(fmt.Sprintf(`(async () => {
		const bytes = Uint8Array.from(atob(%s), c => c.charCodeAt(0));
		await navigator.clipboard.write([new ClipboardItem({%q: new Blob([bytes], {type: %q})})]);
	})()`, encoded, mimeType, mimeType), nil)
	for _, typ := range []string{"rawKeyDown", "keyUp"} {
		p.b.must(nil, p.session, "Input.dispatchKeyEvent",
			map[string]any{"type": typ, "key": "v", "code": "KeyV", "windowsVirtualKeyCode": 86, "modifiers": 4, "commands": []string{"paste"}})
	}
}
