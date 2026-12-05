package rex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	sessionID = "session:test0001"
	anchorID  = "block:anchor001"
	windowID  = "window:win00001"
	appID     = "client:app00001"
	capA      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	capB      = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	pageA     = "http://127.0.0.1:41000/s/" + capA + "/"
	pageB     = "http://127.0.0.1:41000/s/" + capB + "/"
)

func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case "rex", "terminal-browser":
		os.Exit(fakeTool(filepath.Base(os.Args[0]), os.Args[1:]))
	}
	os.Exit(m.Run())
}

type fakeBlock struct {
	Session string `json:"session"`
	block
}

type fakeState struct {
	Blocks               []fakeBlock `json:"blocks"`
	Next                 int         `json:"next"`
	FailSplitAfterCreate bool        `json:"fail_split_after_create"`
	RefuseActions        bool        `json:"refuse_actions"`
}

type call struct {
	Tool string   `json:"tool"`
	Args []string `json:"args"`
}

func fakeTool(tool string, args []string) int {
	entry := call{Tool: tool, Args: args}
	line, _ := json.Marshal(entry)
	log, _ := os.OpenFile(os.Getenv("FAKE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	log.Write(append(line, '\n'))
	log.Close()
	if tool == "terminal-browser" {
		return 0
	}

	lockf, _ := os.OpenFile(os.Getenv("FAKE_STATE")+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	syscall.Flock(int(lockf.Fd()), syscall.LOCK_EX)
	defer lockf.Close()
	var st fakeState
	raw, _ := os.ReadFile(os.Getenv("FAKE_STATE"))
	json.Unmarshal(raw, &st)
	save := func() { b, _ := json.Marshal(st); os.WriteFile(os.Getenv("FAKE_STATE"), b, 0o600) }
	deny := func() int { fmt.Fprintln(os.Stderr, "boom http://127.0.0.1:41000/SECRETCAP-STDERR"); return 1 }

	rest := args
	for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
		switch rest[0] {
		case "--server", "--timeout", "-C", "--client":
			if len(rest) < 2 {
				return deny()
			}
			rest = rest[2:]
		default:
			rest = rest[1:]
		}
	}
	if len(rest) == 0 {
		return deny()
	}
	switch rest[0] {
	case "block":
		if len(rest) < 2 {
			return deny()
		}
		switch rest[1] {
		case "ls":
			if !slices.Contains(rest, anchorID) {
				return deny()
			}
			out := []block{}
			for _, b := range st.Blocks {
				if b.Session == sessionID {
					out = append(out, b.block)
				}
			}
			json.NewEncoder(os.Stdout).Encode(map[string]any{"blocks": out})
		case "focus":
			if !slices.Contains(rest, anchorID) {
				return deny()
			}
		default:
			return deny()
		}
	case "split":
		var blockArg, label string
		for i := 1; i < len(rest); i++ {
			if rest[i] == "--" {
				break
			}
			switch rest[i] {
			case "-b", "--block":
				if i+1 < len(rest) {
					blockArg = rest[i+1]
					i++
				}
			case "--label":
				if i+1 < len(rest) {
					label = rest[i+1]
					i++
				}
			}
		}
		anchor := slices.IndexFunc(st.Blocks, func(b fakeBlock) bool { return b.ID == blockArg && b.Session == sessionID })
		if anchor < 0 {
			return deny()
		}
		st.Next++
		made := fmt.Sprintf("block:made%04d", st.Next)
		st.Blocks = append(st.Blocks, fakeBlock{sessionID, block{
			ID: made, Label: label, Placement: "placed",
			Creator: terminalCreator, Window: windowID, Owner: appID,
		}})
		save()
		if st.FailSplitAfterCreate {
			return deny()
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{
			"anchor_block_id": blockArg,
			"block_ids":       []string{made},
		})
	case "session":
		if len(rest) >= 3 && rest[1] == "inspect" && rest[2] == anchorID {
			json.NewEncoder(os.Stdout).Encode(map[string]any{"session_id": sessionID})
			return 0
		}
		return deny()
	case "client":
		if len(rest) >= 2 && rest[1] == "ls" && slices.Contains(rest, anchorID) {
			fmt.Printf(`{"clients":[{"client_id":"client:cli00001","info":{"kind":"cli","platform":"macos"}},`+
				`{"client_id":%q,"info":{"kind":"app","platform":"macos"},"session_ids":[%q]}]}`+"\n", appID, sessionID)
			return 0
		}
		return deny()
	case "do":
		if st.RefuseActions {
			return deny()
		}
	default:
		return deny()
	}
	return 0
}

type env struct {
	t       *testing.T
	home    string
	target  *Target
	state   string
	logPath string
	bin     string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	e := &env{t: t, home: filepath.Join(dir, "home"), state: filepath.Join(dir, "state.json"), logPath: filepath.Join(dir, "log"), bin: filepath.Join(dir, "bin")}
	os.MkdirAll(e.home, 0o755)
	os.MkdirAll(e.bin, 0o755)
	self, _ := os.Executable()
	for _, name := range []string{"rex", "terminal-browser"} {
		if err := os.Symlink(self, filepath.Join(e.bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAKE_STATE", e.state)
	t.Setenv("FAKE_LOG", e.logPath)
	t.Cleanup(func() {
		if d, err := lockDir(); err == nil {
			for _, page := range []string{pageA, pageB} {
				sum := sha256.Sum256([]byte(page))
				os.Remove(filepath.Join(d, fmt.Sprintf("lavagna-%x.lock", sum[:8])))
			}
		}
	})
	e.write(fakeState{
		Blocks: []fakeBlock{{sessionID, block{ID: anchorID, Label: "shell", Placement: "placed", Creator: terminalCreator, Window: windowID, Owner: appID}}},
	})
	e.target = Capture(e.getenv(nil))
	if e.target == nil {
		t.Fatal("complete local Rex context was not captured")
	}
	return e
}

func (e *env) getenv(extra map[string]string) func(string) string {
	vars := map[string]string{
		"HOME": e.home, "REX_BIN_DIR": e.bin, "PATH": e.bin,
		"REX_SERVER": "unix:///tmp/rex%20test/server.sock", "REX_BLOCK": anchorID,
		"BROWSER": "rex-open",
	}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

func (e *env) write(st fakeState) {
	b, _ := json.Marshal(st)
	os.WriteFile(e.state, b, 0o600)
}

func (e *env) read() fakeState {
	var st fakeState
	b, _ := os.ReadFile(e.state)
	json.Unmarshal(b, &st)
	return st
}

func (e *env) calls(tool string, substr ...string) []call {
	var out []call
	f, err := os.Open(e.logPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var c call
		json.Unmarshal(sc.Bytes(), &c)
		if c.Tool == tool && strings.Contains(strings.Join(c.Args, " "), strings.Join(substr, " ")) {
			out = append(out, c)
		}
	}
	return out
}

func (e *env) open(page string, focus bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return e.target.Open(ctx, page, focus)
}

func TestCaptureOnlyForCompleteLocalRexContext(t *testing.T) {
	e := newEnv(t)
	for name, extra := range map[string]map[string]string{
		"browser override": {"BROWSER": "firefox --new-window"},
		"remote server":    {"REX_SERVER": "tcp://example.com:9000"},
		"credentialed":     {"REX_SERVER": "unix://user:pw@/tmp/s.sock"},
		"missing block":    {"REX_BLOCK": ""},
		"malformed block":  {"REX_BLOCK": "block:../../x"},
		"missing server":   {"REX_SERVER": ""},
		"relative home":    {"HOME": "home"},
	} {
		if Capture(e.getenv(extra)) != nil {
			t.Errorf("%s: captured a target", name)
		}
	}
	for name, browser := range map[string]string{
		"empty":        "",
		"blank":        "  ",
		"rex-open":     "rex-open",
		"abs rex-open": "/opt/rex/bin/rex-open",
		"rex open":     "rex open",
	} {
		if Capture(e.getenv(map[string]string{"BROWSER": browser})) == nil {
			t.Errorf("%s BROWSER=%q blocked Rex", name, browser)
		}
	}
}

func TestTargetTransportRoundTripsAndRejectsUnsafePayloads(t *testing.T) {
	e := newEnv(t)
	raw := e.target.Encode()
	if strings.Contains(raw, capA) || strings.Contains(raw, "\n") {
		t.Fatalf("payload carries a page or spans lines: %s", raw)
	}
	got, err := Decode(raw)
	if err != nil || *got != *e.target {
		t.Fatalf("round trip: %v %+v", err, got)
	}
	for name, mutate := range map[string]func(map[string]any){
		"remote server":  func(m map[string]any) { m["server"] = "tcp://example.com:9000" },
		"malformed id":   func(m map[string]any) { m["anchor"] = "block:a b" },
		"relative tool":  func(m map[string]any) { m["rex"] = "rex" },
		"relative home":  func(m map[string]any) { m["home"] = "~/x" },
		"unknown field":  func(m map[string]any) { m["cmd"] = "x" },
		"old version":    func(m map[string]any) { m["v"] = 1 },
		"relative brows": func(m map[string]any) { m["browser"] = "./terminal-browser" },
	} {
		var m map[string]any
		json.Unmarshal([]byte(raw), &m)
		mutate(m)
		b, _ := json.Marshal(m)
		if _, err := Decode(string(b)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Decode(raw[:len(raw)-1] + strings.Repeat(" ", maxPayload) + "}"); err == nil {
		t.Error("oversized payload accepted")
	}
	for _, invalid := range []string{"not json", raw + "}", raw + " {}"} {
		if _, err := Decode(invalid); err == nil {
			t.Errorf("malformed or trailing JSON accepted: %q", invalid)
		}
	}
}

func TestMissingToolsGiveSafeActionableErrors(t *testing.T) {
	e := newEnv(t)
	noRex := *e.target
	noRex.rex = ""
	noBrowser := *e.target
	noBrowser.browser = ""
	for name, tc := range map[string]struct {
		target *Target
		want   string
	}{"rex": {&noRex, "Rex CLI not found"}, "browser": {&noBrowser, "terminal-browser not found"}} {
		err := tc.target.Open(context.Background(), pageA, false)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "SECRETCAP") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(e.calls("rex", "split")) != 0 {
		t.Error("created a panel without its tools")
	}
	if Capture(e.getenv(map[string]string{"REX_BIN_DIR": "", "PATH": ""})).rex != "" {
		t.Error("found a Rex CLI that does not exist")
	}
}

func TestOpenCreatesSplitUsingLatestCLIWithoutWorkarounds(t *testing.T) {
	e := newEnv(t)
	if err := e.open(pageA, false); err != nil {
		t.Fatal(err)
	}
	splits := e.calls("rex", "split")
	if len(splits) != 1 {
		t.Fatalf("splits: %d", len(splits))
	}
	args := splits[0].Args
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--server unix:///tmp/rex%20test/server.sock --autostart=false --timeout 3s",
		"split -s " + anchorID + " -b " + anchorID,
		"--split=right --ratio 50",
		"--focus=false --shell=none --json",
		"-- " + filepath.Join(e.bin, "terminal-browser") + " open " + pageA,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("split args missing %q in %q", want, joined)
		}
	}
	for _, forbidden := range []string{"--no-merge", "/usr/bin/env", "TERMINAL_BROWSER_", "XDG_"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("split args still contain removed workaround %q: %q", forbidden, joined)
		}
	}
	if got := len(e.calls("rex", "block ls")); got != 1 {
		t.Errorf("expected exactly 1 block ls call, got %d", got)
	}
	if len(e.calls("terminal-browser")) != 0 {
		t.Errorf("expected no terminal-browser config calls, got %+v", e.calls("terminal-browser"))
	}
	if _, err := os.Stat(filepath.Join(e.home, ".local", "share", "lavagna", "rex-browser")); !os.IsNotExist(err) {
		t.Errorf("should not create per-conversation rex-browser profiles")
	}
	if len(e.calls("rex", "block focus")) != 0 {
		t.Error("an unfocused open focused")
	}
}

func TestOpenSamePageOnceAndDifferentPagesApart(t *testing.T) {
	e := newEnv(t)
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for range 6 {
		wg.Add(1)
		go func() { defer wg.Done(); failures <- e.open(pageA, false) }()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Errorf("concurrent open failed: %v", err)
		}
	}
	if err := e.open(pageA, false); err != nil {
		t.Fatal(err)
	}
	if n := len(e.calls("rex", "split")); n != 1 {
		t.Fatalf("one page created %d panels", n)
	}
	if err := e.open(pageB, false); err != nil {
		t.Fatal(err)
	}
	labels := map[string]bool{}
	for _, b := range e.read().Blocks[1:] {
		labels[b.Label] = true
	}
	if len(labels) != 2 {
		t.Fatalf("labels: %v", labels)
	}
}

func TestFocusReusesPanelSelectsAppAndRecreatesAfterClose(t *testing.T) {
	e := newEnv(t)
	if err := e.open(pageA, false); err != nil {
		t.Fatal(err)
	}
	if err := e.open(pageA, true); err != nil {
		t.Fatal(err)
	}
	if n := len(e.calls("rex", "split")); n != 1 {
		t.Fatalf("focus created a panel: %d runs", n)
	}
	// Open(false) did 1 block ls; Open(true) on existing panel must do only 1 block ls (2 total).
	if got := len(e.calls("rex", "block ls")); got != 2 {
		t.Errorf("block ls calls: %d, want 2", got)
	}
	made := e.read().Blocks[1].ID
	if got := e.calls("rex", "block focus"); len(got) != 1 || !slices.Contains(got[0].Args, made) {
		t.Errorf("block focus: %+v", got)
	}
	doCalls := e.calls("rex", "do session.select")
	if len(doCalls) != 1 || !slices.Contains(doCalls[0].Args, "session_id="+sessionID) || !slices.Contains(doCalls[0].Args, "window_id="+windowID) || !slices.Contains(doCalls[0].Args, appID) {
		t.Errorf("do session.select: %+v", doCalls)
	}

	st := e.read()
	st.RefuseActions = true
	e.write(st)
	if err := e.open(pageA, true); err == nil || !strings.Contains(err.Error(), "Remote Control") || strings.Contains(err.Error(), "SECRETCAP") {
		t.Fatalf("refused app selection needs a safe, actionable diagnostic: %v", err)
	}
	st.RefuseActions = false
	st.Blocks = st.Blocks[:1]
	e.write(st)
	if err := e.open(pageA, true); err != nil {
		t.Fatal(err)
	}
	if n := len(e.calls("rex", "split")); n != 2 {
		t.Fatalf("closed panel was not recreated: %d runs", n)
	}
}

func TestFailuresAreSafeAndCreateNothingUnrelated(t *testing.T) {
	e := newEnv(t)
	check := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s: no error", name)
			return
		}
		for _, leak := range []string{capA, "SECRETCAP", "41000", "boom"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s leaks %q: %v", name, leak, err)
			}
		}
	}

	st := e.read()
	st.Blocks = nil
	e.write(st)
	err := e.open(pageA, true)
	check("gone anchor", err)
	if err != nil && !strings.Contains(err.Error(), "pane is gone") {
		t.Errorf("gone anchor not actionable: %v", err)
	}

	gone := *e.target
	gone.anchor = "block:other001"
	check("unknown anchor", gone.Open(context.Background(), pageA, false))
	for name, page := range map[string]string{
		"remote page":             "https://example.com/SECRETCAP",
		"arbitrary loopback path": "http://127.0.0.1:41000/not-lavagna",
		"page query":              pageA + "?secret=SECRETCAP",
		"empty query":             pageA + "?",
		"encoded path":            "http://127.0.0.1:41000/s/%30" + capA[1:] + "/",
		"page fragment":           pageA + "#SECRETCAP",
		"invalid port":            "http://127.0.0.1:0/s/" + capA + "/",
	} {
		check(name, e.target.Open(context.Background(), page, false))
	}
	if n := len(e.calls("rex", "split")); n != 0 {
		t.Errorf("a failed open still created %d panels", n)
	}
}

func TestRetryAdoptsPanelCreatedBeforeFailedResponse(t *testing.T) {
	e := newEnv(t)
	st := e.read()
	st.FailSplitAfterCreate = true
	e.write(st)
	if err := e.open(pageA, false); err != nil {
		t.Fatalf("created panel was not adopted: %v", err)
	}
	st = e.read()
	st.FailSplitAfterCreate = false
	e.write(st)
	if err := e.open(pageA, false); err != nil || len(e.read().Blocks) != 2 {
		t.Fatalf("retry duplicated the panel: %v %d", err, len(e.read().Blocks))
	}
}
