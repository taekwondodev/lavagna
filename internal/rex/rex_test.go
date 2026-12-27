package rex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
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
		case "close":
			if !slices.Contains(rest, anchorID) || len(rest) < 3 {
				return deny()
			}
			targetID := rest[len(rest)-1]
			idx := slices.IndexFunc(st.Blocks, func(b fakeBlock) bool { return b.ID == targetID && b.Session == sessionID })
			if idx < 0 {
				return deny()
			}
			st.Blocks = append(st.Blocks[:idx], st.Blocks[idx+1:]...)
			save()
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

func (e *env) open(page, mode string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return e.target.Open(ctx, page, mode)
}

func (e *env) close(page, blockID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return e.target.Close(ctx, page, blockID)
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

func TestStatusSequenceEncodesOSC7501Fields(t *testing.T) {
	cases := []struct {
		mode  string
		title string
		msg   string
	}{
		{"review", "Review", "Review pronta"},
		{"spec", "Spec", "Spec pronta"},
		{"view", "Visual", "Visual pronta"},
		{"other", "Review", "Review pronta"},
	}
	for _, tc := range cases {
		seq := StatusSequence(tc.mode)
		want := fmt.Sprintf("\x1b]7501;state=blocked:kind=question:app=lavagna:title=%s:msg=%s\x1b\\",
			base64.StdEncoding.EncodeToString([]byte(tc.title)),
			base64.StdEncoding.EncodeToString([]byte(tc.msg)),
		)
		if seq != want {
			t.Errorf("mode %q: got %q, want %q", tc.mode, seq, want)
		}
	}
	if ClearStatusSequence != "\x1b]7501;state=clear\x1b\\" {
		t.Errorf("unexpected ClearStatusSequence: %q", ClearStatusSequence)
	}
}

func TestValidateBrowserRejectsNonTerminalBrowser(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "terminal-browser")
	if err := os.WriteFile(good, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	nonExec := filepath.Join(dir, "sub", "terminal-browser")
	if err := os.MkdirAll(filepath.Dir(nonExec), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "sh")
	if err := os.WriteFile(other, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ValidateBrowser(good); err != nil {
		t.Fatalf("valid terminal-browser rejected: %v", err)
	}
	for name, path := range map[string]string{
		"empty":        "",
		"relative":     "terminal-browser",
		"non-exec":     nonExec,
		"other binary": other,
		"directory":    dir,
		"nul byte":     good + "\x00",
	} {
		if err := ValidateBrowser(path); err == nil {
			t.Errorf("%s (%q): accepted", name, path)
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
		_, err := tc.target.Open(context.Background(), pageA, "review")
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

func TestOpenCreatesSplitWithRexPanelStatusWrapper(t *testing.T) {
	e := newEnv(t)
	blockID, err := e.open(pageA, "spec")
	if err != nil {
		t.Fatal(err)
	}
	if blockID != "block:made0001" {
		t.Fatalf("blockID = %q, want block:made0001", blockID)
	}
	splits := e.calls("rex", "split")
	if len(splits) != 1 {
		t.Fatalf("splits: %d", len(splits))
	}
	joined := strings.Join(splits[0].Args, " ")
	self, _ := os.Executable()
	for _, want := range []string{
		"--server unix:///tmp/rex%20test/server.sock --autostart=false --timeout 3s",
		"split -s " + anchorID + " -b " + anchorID,
		"--split=right --ratio 50",
		"--focus=false --shell=none --json",
		"-- " + self + " rex-panel --mode spec --browser " + filepath.Join(e.bin, "terminal-browser") + " " + pageA,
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
}

func TestOpenSamePageOnceAndDifferentPagesApart(t *testing.T) {
	e := newEnv(t)
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for range 6 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := e.open(pageA, "review"); failures <- err }()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Errorf("concurrent open failed: %v", err)
		}
	}
	if _, err := e.open(pageA, "review"); err != nil {
		t.Fatal(err)
	}
	if n := len(e.calls("rex", "split")); n != 1 {
		t.Fatalf("one page created %d panels", n)
	}
	if _, err := e.open(pageB, "view"); err != nil {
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

func TestCloseRemovesSplitByIDOrByLabelLookup(t *testing.T) {
	e := newEnv(t)
	idA, err := e.open(pageA, "review")
	if err != nil {
		t.Fatal(err)
	}
	// Closing with known block ID must not require an extra block ls.
	if err := e.close(pageA, idA); err != nil {
		t.Fatalf("close by ID failed: %v", err)
	}
	if got := len(e.calls("rex", "block ls")); got != 1 {
		t.Errorf("block ls calls: %d, want 1", got)
	}
	if got := len(e.read().Blocks); got != 1 {
		t.Fatalf("blocks remaining: %d, want 1", got)
	}

	// Open second panel and close with empty blockID (lookup by label fallback).
	if _, err := e.open(pageB, "spec"); err != nil {
		t.Fatal(err)
	}
	if err := e.close(pageB, ""); err != nil {
		t.Fatalf("close by label failed: %v", err)
	}
	if got := len(e.read().Blocks); got != 1 {
		t.Fatalf("blocks remaining after label close: %d, want 1", got)
	}
	// Closing an already-gone panel via label lookup is a clean no-op.
	if err := e.close(pageB, ""); err != nil {
		t.Fatalf("close absent panel failed: %v", err)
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
	_, err := e.open(pageA, "review")
	check("gone anchor", err)
	if err != nil && !strings.Contains(err.Error(), "pane is gone") {
		t.Errorf("gone anchor not actionable: %v", err)
	}

	gone := *e.target
	gone.anchor = "block:other001"
	_, err = gone.Open(context.Background(), pageA, "review")
	check("unknown anchor", err)
	for name, page := range map[string]string{
		"remote page":             "https://example.com/SECRETCAP",
		"arbitrary loopback path": "http://127.0.0.1:41000/not-lavagna",
		"page query":              pageA + "?secret=SECRETCAP",
		"empty query":             pageA + "?",
		"encoded path":            "http://127.0.0.1:41000/s/%30" + capA[1:] + "/",
		"page fragment":           pageA + "#SECRETCAP",
		"empty fragment":          pageA + "#",
		"uppercase scheme":        strings.Replace(pageA, "http://", "HTTP://", 1),
		"invalid port":            "http://127.0.0.1:0/s/" + capA + "/",
	} {
		_, err := e.target.Open(context.Background(), page, "review")
		check(name, err)
	}
	closeErr := e.target.Close(context.Background(), pageA, "block:../../bad")
	check("malformed close block id", closeErr)
	if closeErr != nil && !strings.Contains(closeErr.Error(), "malformed") {
		t.Errorf("malformed close block ID error not descriptive: %v", closeErr)
	}
	if n := len(e.calls("rex", "block close")); n != 0 {
		t.Errorf("malformed close block ID still called rex block close %d times", n)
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
	id, err := e.open(pageA, "review")
	if err != nil || id != "block:made0001" {
		t.Fatalf("created panel was not adopted: id=%q err=%v", id, err)
	}
	st = e.read()
	st.FailSplitAfterCreate = false
	e.write(st)
	if _, err := e.open(pageA, "review"); err != nil || len(e.read().Blocks) != 2 {
		t.Fatalf("retry duplicated the panel: %v %d", err, len(e.read().Blocks))
	}
}
