package rex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxPayload      = 16 * 1024
	wireVersion     = 2
	terminalCreator = "com.superlogical.terminal"
)

var idPattern = regexp.MustCompile(`^(session|block|window|client):[0-9a-zA-Z-]{8,64}$`)

type Target struct {
	rex     string
	browser string
	server  string
	anchor  string
	home    string
}

type wire struct {
	V       int    `json:"v"`
	Rex     string `json:"rex"`
	Browser string `json:"browser"`
	Server  string `json:"server"`
	Anchor  string `json:"anchor"`
	Home    string `json:"home"`
}

func isCustomBrowser(browser string) bool {
	fields := strings.Fields(browser)
	if len(fields) == 0 {
		return false
	}
	if len(fields) == 1 && filepath.Base(fields[0]) == "rex-open" {
		return false
	}
	if len(fields) == 2 && filepath.Base(fields[0]) == "rex" && fields[1] == "open" {
		return false
	}
	return true
}

func Capture(getenv func(string) string) *Target {
	if isCustomBrowser(getenv("BROWSER")) {
		return nil
	}
	t := &Target{
		server: getenv("REX_SERVER"),
		anchor: getenv("REX_BLOCK"),
		home:   getenv("HOME"),
	}
	if dir := getenv("REX_BIN_DIR"); dir != "" {
		t.rex = executable(filepath.Join(dir, "rex"))
	}
	if t.rex == "" {
		t.rex = lookPath(getenv("PATH"), "rex")
	}
	t.browser = lookPath(getenv("PATH"), "terminal-browser")
	if t.validate() != nil {
		return nil
	}
	return t
}

func executable(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return ""
	}
	return path
}

func lookPath(path, name string) string {
	for _, dir := range filepath.SplitList(path) {
		if p, err := filepath.Abs(filepath.Join(dir, name)); err == nil && filepath.IsAbs(dir) {
			if found := executable(p); found != "" {
				return found
			}
		}
	}
	return ""
}

func (t *Target) validate() error {
	for _, tool := range []string{t.rex, t.browser} {
		if tool != "" && (!filepath.IsAbs(tool) || strings.ContainsRune(tool, 0)) {
			return errors.New("tool path is not absolute")
		}
	}
	if !filepath.IsAbs(t.home) || strings.ContainsRune(t.home, 0) {
		return errors.New("home is not absolute")
	}
	if !strings.HasPrefix(t.anchor, "block:") || !idPattern.MatchString(t.anchor) {
		return errors.New("malformed Rex block id")
	}
	u, err := url.Parse(t.server)
	if err != nil || u.Scheme != "unix" || u.Host != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		!filepath.IsAbs(u.Path) || strings.ContainsRune(u.Path, 0) {
		return errors.New("Rex server is not a local unix endpoint")
	}
	return nil
}

func (t *Target) Encode() string {
	b, _ := json.Marshal(wire{wireVersion, t.rex, t.browser, t.server, t.anchor, t.home})
	return string(b)
}

func Decode(raw string) (*Target, error) {
	if len(raw) > maxPayload {
		return nil, errors.New("rex target is too large")
	}
	var w wire
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil || w.V != wireVersion || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("rex target is malformed")
	}
	t := &Target{w.Rex, w.Browser, w.Server, w.Anchor, w.Home}
	if err := t.validate(); err != nil {
		return nil, fmt.Errorf("rex target is invalid: %w", err)
	}
	return t, nil
}

type block struct {
	ID        string `json:"block_id"`
	Label     string `json:"label"`
	Placement string `json:"placement"`
	Creator   string `json:"creator_name"`
	Window    string `json:"window_id"`
	Owner     string `json:"owner"`
}

func (t *Target) Open(ctx context.Context, page string, focus bool) error {
	if err := loopback(page); err != nil {
		return err
	}
	if t.rex == "" {
		return errors.New("Rex CLI not found; install Rex or set REX_BIN_DIR")
	}
	sum := sha256.Sum256([]byte(page))
	label := "lavagna-" + hex.EncodeToString(sum[:8])
	dir, err := lockDir()
	if err != nil {
		return fmt.Errorf("cannot prepare the Rex lock directory: %w", err)
	}
	unlock, err := lock(ctx, filepath.Join(dir, label+".lock"))
	if err != nil {
		return err
	}
	defer unlock()

	blocks, err := t.listBlocks(ctx)
	if err != nil {
		return err
	}
	panel, found := findPanel(blocks, label)
	if !found {
		panel, err = t.create(ctx, blocks, label, page)
		if err != nil {
			return err
		}
	}
	if !focus {
		return nil
	}
	if panel.Window == "" {
		blocks, err = t.listBlocks(ctx)
		if err != nil {
			return err
		}
		panel, found = findPanel(blocks, label)
		if !found {
			return errors.New("the Rex panel closed while selecting it; retry the notification")
		}
	}
	return t.focus(ctx, panel)
}

var pagePath = regexp.MustCompile(`^/s/[0-9a-f]{64}/$`)

func loopback(page string) error {
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" ||
		!pagePath.MatchString(u.Path) {
		return errors.New("not a lavagna loopback page")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return errors.New("not a lavagna loopback page")
	}
	return nil
}

func lockDir() (string, error) {
	dir := filepath.Join("/tmp", fmt.Sprintf("lavagna-rex-%d", os.Getuid()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("unsafe Rex lock directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func lock(ctx context.Context, path string) (func(), error) {
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, fmt.Errorf("cannot lock the Rex panel: %w", err)
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			fi, err1 := f.Stat()
			pi, err2 := os.Stat(path)
			if err1 == nil && err2 == nil && os.SameFile(fi, pi) {
				return func() {
					syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
					f.Close()
				}, nil
			}
			syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			f.Close()
			continue
		}
		f.Close()
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("cannot lock the Rex panel: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("timed out waiting for another Rex panel operation")
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (t *Target) run(ctx context.Context, result any, args ...string) error {
	base := []string{"--server", t.server, "--autostart=false", "--timeout", "3s"}
	cmd := exec.CommandContext(ctx, t.rex, append(base, args...)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("Rex timed out; is the server responding?")
		}
		return errors.New("Rex is unavailable or refused the request (is the session still open?)")
	}
	if result != nil {
		if err := json.Unmarshal(out.Bytes(), result); err != nil {
			return errors.New("Rex returned an unreadable reply")
		}
	}
	return nil
}

func (t *Target) listBlocks(ctx context.Context) ([]block, error) {
	var res struct {
		Blocks []block `json:"blocks"`
	}
	if err := t.run(ctx, &res, "block", "ls", "-s", t.anchor, "--json"); err != nil {
		return nil, err
	}
	return res.Blocks, nil
}

func findPanel(blocks []block, label string) (block, bool) {
	var match []block
	for _, b := range blocks {
		if b.Label == label && b.Placement == "placed" && b.Creator == terminalCreator {
			match = append(match, b)
		}
	}
	if len(match) == 0 {
		return block{}, false
	}
	slices.SortFunc(match, func(a, b block) int { return strings.Compare(a.ID, b.ID) })
	return match[0], true
}

func (t *Target) create(ctx context.Context, blocks []block, label, page string) (block, error) {
	if t.browser == "" {
		return block{}, errors.New("terminal-browser not found; install it to open Lavagna inside Rex")
	}
	if !slices.ContainsFunc(blocks, func(b block) bool { return b.ID == t.anchor && b.Placement == "placed" }) {
		return block{}, errors.New("the agent's Rex pane is gone; start lavagna again from the agent's current pane")
	}
	var splitRes struct {
		BlockIDs []string `json:"block_ids"`
	}
	splitErr := t.run(ctx, &splitRes,
		"split", "-s", t.anchor, "-b", t.anchor,
		"--split=right", "--ratio", "50",
		"--label", label, "--focus=false", "--shell=none", "--json",
		"--", t.browser, "open", page,
	)
	if splitErr == nil && len(splitRes.BlockIDs) > 0 {
		return block{ID: splitRes.BlockIDs[0], Label: label, Placement: "placed", Creator: terminalCreator}, nil
	}
	after, err := t.listBlocks(ctx)
	if err == nil {
		if panel, ok := findPanel(after, label); ok {
			return panel, nil
		}
	}
	if err != nil {
		return block{}, err
	}
	if splitErr != nil {
		return block{}, splitErr
	}
	return block{}, errors.New("Rex did not place the Lavagna panel")
}

type client struct {
	ID   string `json:"client_id"`
	Info struct {
		Kind     string `json:"kind"`
		Platform string `json:"platform"`
	} `json:"info"`
	Sessions []string `json:"session_ids"`
}

func (t *Target) focus(ctx context.Context, panel block) error {
	if err := t.run(ctx, nil, "block", "focus", "-s", t.anchor, panel.ID); err != nil {
		return err
	}
	var sess struct {
		ID string `json:"session_id"`
	}
	if err := t.run(ctx, &sess, "session", "inspect", t.anchor, "--json"); err != nil || sess.ID == "" {
		return errors.New("cannot identify the Rex session; retry from a live session")
	}
	var res struct {
		Clients []client `json:"clients"`
	}
	if err := t.run(ctx, &res, "client", "ls", "-s", t.anchor, "--json"); err != nil {
		return err
	}
	suitable := func(c client) bool {
		return c.Info.Kind == "app" && c.Info.Platform == "macos"
	}
	var chosen string
	for _, c := range res.Clients {
		if suitable(c) && c.ID == panel.Owner {
			chosen = c.ID
			break
		}
		if chosen == "" && suitable(c) && (len(c.Sessions) == 0 || slices.Contains(c.Sessions, sess.ID)) {
			chosen = c.ID
		}
	}
	if chosen == "" {
		return errors.New("no Rex app is connected to show the panel")
	}
	doArgs := []string{"-C", chosen, "do", "session.select", "session_id=" + sess.ID}
	if panel.Window != "" {
		doArgs = append(doArgs, "window_id="+panel.Window)
	}
	if err := t.run(ctx, nil, doArgs...); err != nil {
		return errors.New("cannot select the Rex window; check Remote Control in Rex Settings > Rex Server and retry from a live session")
	}
	return nil
}
