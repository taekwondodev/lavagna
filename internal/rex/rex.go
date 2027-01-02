package rex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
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
	terminalCreator = "com.superlogical.terminal"

	// ClearStatusSequence clears OSC 7501 program status on the current terminal block.
	ClearStatusSequence = "\x1b]7501;state=clear\x1b\\"
)

var (
	idPattern = regexp.MustCompile(`^(session|block|window|client):[0-9a-zA-Z-]{8,64}$`)
	pagePath  = regexp.MustCompile(`^/s/[0-9a-f]{64}/$`)
)

// Target represents a validated local Rex destination captured from the environment.
type Target struct {
	rex     string
	browser string
	self    string
	server  string
	anchor  string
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

// Capture inspects the environment for a complete local Rex context.
func Capture(getenv func(string) string) *Target {
	if isCustomBrowser(getenv("BROWSER")) {
		return nil
	}
	t := &Target{
		server: getenv("REX_SERVER"),
		anchor: getenv("REX_BLOCK"),
		self:   selfExecutable(),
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

func selfExecutable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return executable(exe)
}

func executable(path string) string {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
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
	for _, tool := range []string{t.rex, t.browser, t.self} {
		if tool != "" && (!filepath.IsAbs(tool) || strings.ContainsRune(tool, 0)) {
			return errors.New("tool path is not absolute")
		}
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

// ValidateLoopback verifies that page is a lavagna loopback capability URL.
func ValidateLoopback(page string) error {
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" ||
		!pagePath.MatchString(u.Path) || u.String() != page {
		return errors.New("not a lavagna loopback page")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return errors.New("not a lavagna loopback page")
	}
	return nil
}

// ValidateBrowser verifies that path is an executable named terminal-browser.
func ValidateBrowser(path string) error {
	if executable(path) == "" || filepath.Base(path) != "terminal-browser" {
		return errors.New("not a valid terminal-browser executable")
	}
	return nil
}

// NormalizeMode normalizes a workbench mode into review, spec, view, or bench.
func NormalizeMode(mode string) string {
	switch mode {
	case "spec", "view", "bench":
		return mode
	default:
		return "review"
	}
}

// StatusSequence returns the OSC 7501 Program Status escape sequence marking
// the Rex split block as blocked waiting for user review input.
func StatusSequence(mode string) string {
	var title, msg string
	switch NormalizeMode(mode) {
	case "spec":
		title, msg = "Spec", "Spec pronta"
	case "view":
		title, msg = "Visual", "Visual pronta"
	case "bench":
		title, msg = "Bench", "Bench pronto"
	default:
		title, msg = "Review", "Review pronta"
	}
	encTitle := base64.StdEncoding.EncodeToString([]byte(title))
	encMsg := base64.StdEncoding.EncodeToString([]byte(msg))
	return fmt.Sprintf("\x1b]7501;state=blocked:kind=question:app=lavagna:title=%s:msg=%s\x1b\\", encTitle, encMsg)
}

type block struct {
	ID        string `json:"block_id"`
	Label     string `json:"label"`
	Placement string `json:"placement"`
	Creator   string `json:"creator_name"`
	Window    string `json:"window_id"`
	Owner     string `json:"owner"`
}

func panelLabel(page string) string {
	sum := sha256.Sum256([]byte(page))
	return "lavagna-" + hex.EncodeToString(sum[:8])
}

// Open opens or adopts the unfocused Rex split panel for page and returns its block ID.
func (t *Target) Open(ctx context.Context, page, mode string) (string, error) {
	if err := ValidateLoopback(page); err != nil {
		return "", err
	}
	if t.rex == "" {
		return "", errors.New("Rex CLI not found; install Rex or set REX_BIN_DIR")
	}
	label := panelLabel(page)
	dir, err := lockDir()
	if err != nil {
		return "", fmt.Errorf("cannot prepare the Rex lock directory: %w", err)
	}
	unlock, err := lock(ctx, filepath.Join(dir, label+".lock"))
	if err != nil {
		return "", err
	}
	defer unlock()

	blocks, err := t.listBlocks(ctx)
	if err != nil {
		return "", err
	}
	panel, found := findPanel(blocks, label)
	if !found {
		panel, err = t.create(ctx, blocks, label, page, mode)
		if err != nil {
			return "", err
		}
	}
	return panel.ID, nil
}

// Close closes the Rex split panel opened for page, releasing its block and OSC 7501 status.
// If blockID is empty, it looks up the panel by page label to handle panels created mid-cancellation.
func (t *Target) Close(ctx context.Context, page, blockID string) error {
	if err := ValidateLoopback(page); err != nil {
		return err
	}
	if t.rex == "" {
		return nil
	}
	if blockID != "" && (!strings.HasPrefix(blockID, "block:") || !idPattern.MatchString(blockID)) {
		return errors.New("malformed Rex block id")
	}
	label := panelLabel(page)
	dir, err := lockDir()
	if err != nil {
		return fmt.Errorf("cannot prepare the Rex lock directory: %w", err)
	}
	unlock, err := lock(ctx, filepath.Join(dir, label+".lock"))
	if err != nil {
		return err
	}
	defer unlock()

	if blockID == "" {
		blocks, err := t.listBlocks(ctx)
		if err != nil {
			return err
		}
		panel, found := findPanel(blocks, label)
		if !found {
			return nil
		}
		blockID = panel.ID
	}
	return t.run(ctx, nil, "block", "close", "-s", t.anchor, blockID)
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

func (t *Target) create(ctx context.Context, blocks []block, label, page, mode string) (block, error) {
	if t.browser == "" {
		return block{}, errors.New("terminal-browser not found; install it to open Lavagna inside Rex")
	}
	if !slices.ContainsFunc(blocks, func(b block) bool { return b.ID == t.anchor && b.Placement == "placed" }) {
		return block{}, errors.New("the agent's Rex pane is gone; start lavagna again from the agent's current pane")
	}
	cmdArgs := []string{t.browser, "open", page}
	if t.self != "" {
		cmdArgs = []string{t.self, "rex-panel", "--mode", NormalizeMode(mode), "--browser", t.browser, page}
	}
	splitArgs := append([]string{
		"split", "-s", t.anchor, "-b", t.anchor,
		"--split=right", "--ratio", "50",
		"--label", label, "--focus=false", "--shell=none", "--json",
		"--",
	}, cmdArgs...)

	var splitRes struct {
		BlockIDs []string `json:"block_ids"`
	}
	splitErr := t.run(ctx, &splitRes, splitArgs...)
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
