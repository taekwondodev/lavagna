package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/taekwondodev/lavagna/internal/rex"
)

var testBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "lavagna-cli-test-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	testBinary = filepath.Join(dir, "lavagna")
	cmd := exec.Command("go", "build", "-o", testBinary, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("go build failed: %v\n%s", err, out))
	}
	os.Exit(m.Run())
}

func makeTempGitRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "a.go")
	runGit("commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\nvar x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func makeFakeRexTools(t *testing.T) (tools, rexLog, panelFile string) {
	t.Helper()
	tools = t.TempDir()
	rexLog = filepath.Join(tools, "rex-calls")
	panelFile = filepath.Join(tools, "panel")
	rexScript := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
case " $* " in
  *" block ls "*)
    printf '{"blocks":[{"block_id":"block:22222222-2222-4222-8222-222222222222","placement":"placed","creator_name":"com.superlogical.terminal"}'
    if [ -f %q ]; then printf ','; cat %q; fi
    printf ']}'; exit 0 ;;
  *" block close "*)
    rm -f %q
    printf '{}'; exit 0 ;;
  *" split "*)
    label=""
    prev=""
    for arg in "$@"; do
      if [ "$prev" = "--label" ]; then label=$arg; break; fi
      prev=$arg
    done
    printf '{"block_id":"block:11111111-1111-4111-8111-111111111111","label":"%%s","placement":"placed","creator_name":"com.superlogical.terminal","owner":"client:33333333-3333-4333-8333-333333333333","window_id":"window:44444444-4444-4444-8444-444444444444"}' "$label" > %q
    printf '{"block_ids":["block:11111111-1111-4111-8111-111111111111"]}'; exit 0 ;;
esac
exit 1
`, rexLog, panelFile, panelFile, panelFile, panelFile)
	if err := os.WriteFile(filepath.Join(tools, "rex"), []byte(rexScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tools, "terminal-browser"), []byte("#!/bin/sh\nprintf 'TB:%s NO_CHROME=%s\\n' \"$*\" \"$TERMINAL_BROWSER_NO_CHROME\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tools, "rex-open"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return tools, rexLog, panelFile
}

func TestHelpIsCompactAndZeroCeremony(t *testing.T) {
	out, err := exec.Command(testBinary, "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("--help failed: %v\n%s", err, out)
	}
	s := string(out)
	for _, want := range []string{"lavagna review", "lavagna spec", "lavagna view", "lavagna bench", "--base", "--ac", "--findings", "--title"} {
		if !strings.Contains(s, want) {
			t.Fatalf("help missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "--goal") {
		t.Fatalf("help should not advertise removed --goal flag:\n%s", s)
	}
	if len(s) > 600 {
		t.Fatalf("help text too verbose (%d bytes); keep it ultra-compact:\n%s", len(s), s)
	}
}

func TestReviewTimeoutExitsCleanly(t *testing.T) {
	repo := makeTempGitRepo(t)
	cmd := exec.Command(testBinary, "review", "--within", "200ms")
	cmd.Dir = repo
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"BROWSER=true",
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("review --within failed: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != `{"lavagna":"timeout"}` {
		t.Fatalf("stdout=%q, want timeout", stdout.String())
	}
	urlRE := regexp.MustCompile(`http://127\.0\.0\.1:\d+/s/[0-9a-f]{64}/`)
	if urlRE.FindString(stderr.String()) == "" {
		t.Fatalf("stderr missing loopback capability URL: %q", stderr.String())
	}
}

func TestRexSplitLifecycleClosesOnSubmitAndDoesNotDuplicateNotifier(t *testing.T) {
	repo := makeTempGitRepo(t)
	home := t.TempDir()
	// Even if a legacy Lavagna.app helper exists on disk, lavagna must never invoke it.
	notifyLog := filepath.Join(home, "notified")
	legacyHelper := filepath.Join(home, "Applications", "Lavagna.app", "Contents", "MacOS", "lavagna-notifier")
	if err := os.MkdirAll(filepath.Dir(legacyHelper), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyHelper, []byte(fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\n", notifyLog)), 0o755); err != nil {
		t.Fatal(err)
	}

	tools, rexLog, _ := makeFakeRexTools(t)
	env := []string{
		"PATH=" + tools + ":" + os.Getenv("PATH"),
		"HOME=" + home,
		"BROWSER=rex-open",
		"REX_BIN_DIR=" + tools,
		"REX_SERVER=unix:///tmp/lavagna-rex-test.sock",
		"REX_BLOCK=block:22222222-2222-4222-8222-222222222222",
	}

	cmd := exec.Command(testBinary, "review")
	cmd.Dir = repo
	cmd.Env = env
	var stdout bytes.Buffer
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stderrR.Close()
	cmd.Stdout = &stdout
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		stderrW.Close()
		t.Fatal(err)
	}
	stderrW.Close()
	defer func() { _ = cmd.Process.Kill() }()

	urlCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stderrR)
		if sc.Scan() {
			urlCh <- sc.Text()
			return
		}
		urlCh <- ""
	}()

	var firstLine string
	select {
	case firstLine = <-urlCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out reading lavagna URL from stderr")
	}

	urlRE := regexp.MustCompile(`http://127\.0\.0\.1:\d+/s/[0-9a-f]{64}/`)
	pageURL := urlRE.FindString(firstLine)
	if pageURL == "" {
		t.Fatalf("no URL in stderr: %q", firstLine)
	}

	// Wait for Rex split creation before submitting.
	deadline := time.Now().Add(5 * time.Second)
	var calls string
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(rexLog); err == nil && strings.Contains(string(b), " split ") {
			calls = string(b)
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	wantSplit := fmt.Sprintf("rex-panel --mode review --browser %s %s", filepath.Join(tools, "terminal-browser"), pageURL)
	if !strings.Contains(calls, wantSplit) {
		t.Fatalf("rex split did not launch rex-panel wrapper:\nwant substr: %s\ngot:\n%s", wantSplit, calls)
	}

	resp, err := http.Get(pageURL + "data")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()

	origin := strings.Split(pageURL, "/s/")[0]
	req, err := http.NewRequest("POST", pageURL+"submit", strings.NewReader(`{"verdict":"approve"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Lavagna-Token", data.Token)
	postResp, err := http.DefaultClient.Do(req)
	if err != nil || postResp.StatusCode != 200 {
		t.Fatalf("submit failed: %v %v", err, postResp)
	}
	postResp.Body.Close()

	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait failed: %v", err)
	}
	if strings.TrimSpace(stdout.String()) != `{"lavagna":"review","verdict":"approve"}` {
		t.Fatalf("unexpected stdout: %q", stdout.String())
	}

	// Verify Rex split was closed on exit and legacy notifier was never invoked.
	finalCalls, err := os.ReadFile(rexLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(finalCalls), "block close -s block:22222222-2222-4222-8222-222222222222 block:11111111-1111-4111-8111-111111111111") {
		t.Fatalf("Rex split was not closed on submit:\n%s", string(finalCalls))
	}
	if _, err := os.Stat(notifyLog); !os.IsNotExist(err) {
		t.Fatalf("legacy Lavagna.app notifier should not be invoked")
	}
}

func TestRexSplitClosesOnTimeout(t *testing.T) {
	repo := makeTempGitRepo(t)
	tools, rexLog, _ := makeFakeRexTools(t)

	cmd := exec.Command(testBinary, "review", "--within", "1s")
	cmd.Dir = repo
	cmd.Env = []string{
		"PATH=" + tools + ":" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"BROWSER=rex-open",
		"REX_BIN_DIR=" + tools,
		"REX_SERVER=unix:///tmp/lavagna-rex-test.sock",
		"REX_BLOCK=block:22222222-2222-4222-8222-222222222222",
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("review --within failed: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != `{"lavagna":"timeout"}` {
		t.Fatalf("stdout=%q, want timeout", stdout.String())
	}
	calls, err := os.ReadFile(rexLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "block close -s block:22222222-2222-4222-8222-222222222222 block:11111111-1111-4111-8111-111111111111") {
		t.Fatalf("Rex split was not closed on timeout:\n%s", string(calls))
	}
}

func TestRexSplitClosesOnInterrupt(t *testing.T) {
	repo := makeTempGitRepo(t)
	tools, rexLog, _ := makeFakeRexTools(t)

	cmd := exec.Command(testBinary, "review")
	cmd.Dir = repo
	cmd.Env = []string{
		"PATH=" + tools + ":" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"BROWSER=rex-open",
		"REX_BIN_DIR=" + tools,
		"REX_SERVER=unix:///tmp/lavagna-rex-test.sock",
		"REX_BLOCK=block:22222222-2222-4222-8222-222222222222",
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(rexLog); err == nil && strings.Contains(string(b), " split ") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signal interrupt failed: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait after interrupt failed: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != `{"lavagna":"cancelled"}` {
		t.Fatalf("stdout=%q, want cancelled", stdout.String())
	}
	calls, err := os.ReadFile(rexLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "block close -s block:22222222-2222-4222-8222-222222222222 block:11111111-1111-4111-8111-111111111111") {
		t.Fatalf("Rex split was not closed on interrupt:\n%s", string(calls))
	}
}

func TestRexPanelEmitsOSC7501AndValidatesInputs(t *testing.T) {
	tools, _, _ := makeFakeRexTools(t)
	tb := filepath.Join(tools, "terminal-browser")
	otherExec := filepath.Join(tools, "not-browser")
	if err := os.WriteFile(otherExec, []byte("#!/bin/sh\nprintf 'RAN\\n'\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	page := "http://127.0.0.1:41234/s/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef/"

	defaultCmd := exec.Command(testBinary, "rex-panel", "--mode", "spec", "--browser", tb, page)
	defaultCmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := defaultCmd.Output()
	if err != nil {
		t.Fatalf("rex-panel failed: %v", err)
	}
	want := rex.StatusSequence("spec") + "TB:open " + page + " NO_CHROME=1\n"
	if string(out) != want {
		t.Fatalf("rex-panel stdout:\ngot:  %q\nwant: %q", string(out), want)
	}

	// Preserve explicit TERMINAL_BROWSER_NO_CHROME override from the environment.
	overrideCmd := exec.Command(testBinary, "rex-panel", "--mode", "review", "--browser", tb, page)
	overrideCmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TERMINAL_BROWSER_NO_CHROME=0"}
	overrideOut, err := overrideCmd.Output()
	if err != nil {
		t.Fatalf("rex-panel override failed: %v", err)
	}
	wantOverride := rex.StatusSequence("review") + "TB:open " + page + " NO_CHROME=0\n"
	if string(overrideOut) != wantOverride {
		t.Fatalf("rex-panel override stdout:\ngot:  %q\nwant: %q", string(overrideOut), wantOverride)
	}

	// Reject non-terminal-browser executables and non-loopback URLs with exit code 2 and no OSC/exec.
	for name, args := range map[string][]string{
		"non-browser":  {"rex-panel", "--mode", "review", "--browser", otherExec, page},
		"remote url":   {"rex-panel", "--mode", "review", "--browser", tb, "https://example.com/"},
		"url query":    {"rex-panel", "--mode", "review", "--browser", tb, page + "?x=1"},
		"missing args": {"rex-panel", "--mode", "review"},
	} {
		cmd := exec.Command(testBinary, args...)
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Errorf("%s: want exit code 2, got err=%v out=%q", name, err, string(out))
			continue
		}
		s := string(out)
		if !strings.Contains(s, `"lavagna":"invalid"`) || strings.Contains(s, "\x1b]7501") || strings.Contains(s, "RAN") {
			t.Errorf("%s: unexpected output %q", name, s)
		}
	}
}

func TestSecurityRejectsGitOptionInjectionAndDefaultsPipedReviewToDiff(t *testing.T) {
	repo := makeTempGitRepo(t)
	victim := filepath.Join(repo, "pwned")

	for name, args := range map[string][]string{
		"base output":      {"review", "--base", "--output=" + victim},
		"base ext-diff":    {"review", "--base", "--ext-diff"},
		"positional flag":  {"review", "--", "--output=" + victim},
	} {
		cmd := exec.Command(testBinary, args...)
		cmd.Dir = repo
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "BROWSER=true"}
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Errorf("%s: want exit code 2, got err=%v out=%q", name, err, string(out))
		}
		if !strings.Contains(string(out), `"lavagna":"invalid"`) {
			t.Errorf("%s: expected invalid JSON response, got %q", name, string(out))
		}
		if _, err := os.Stat(victim); err == nil {
			t.Fatalf("%s: git option injection created %s", name, victim)
		}
	}

	// Empty piped stdin on `lavagna review` defaults to the working-tree Git diff.
	cmd := exec.Command(testBinary, "review", "--within", "200ms")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader("")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "BROWSER=true"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("piped review failed: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != `{"lavagna":"timeout"}` {
		t.Fatalf("piped review stdout=%q, want timeout", stdout.String())
	}
}

func TestVisualValidationRejectsSpoofedImagesAndSymlinks(t *testing.T) {
	dir := t.TempDir()

	// Spoofed PNG (wrong magic bytes)
	spoof := filepath.Join(dir, "fake.png")
	if err := os.WriteFile(spoof, []byte("not a png"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Symlink inside HTML bundle
	symBundle := filepath.Join(dir, "symproto")
	if err := os.MkdirAll(symBundle, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(symBundle, "index.html"), []byte("<h1>Hi</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/hosts", filepath.Join(symBundle, "leak.txt")); err != nil {
		t.Fatal(err)
	}

	// Symlink directory target
	realDir := filepath.Join(dir, "imgs")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "a.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), 0o644); err != nil {
		t.Fatal(err)
	}
	symDir := filepath.Join(dir, "imgs-link")
	if err := os.Symlink(realDir, symDir); err != nil {
		t.Fatal(err)
	}

	for name, target := range map[string]string{
		"spoofed png":     spoof,
		"bundle symlink":  symBundle,
		"symlink dir":     symDir,
	} {
		cmd := exec.Command(testBinary, "view", target)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "BROWSER=true"}
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Errorf("%s: want exit code 2, got err=%v out=%q", name, err, string(out))
		}
		if !strings.Contains(string(out), `"lavagna":"invalid"`) {
			t.Errorf("%s: expected invalid JSON response, got %q", name, string(out))
		}
	}
}

func TestRexIgnoresUntrustedContextAndRedactsErrors(t *testing.T) {
	repo := makeTempGitRepo(t)
	tools, rexLog, _ := makeFakeRexTools(t)

	for name, extra := range map[string]map[string]string{
		"remote server":    {"REX_SERVER": "tcp://example.com:9000"},
		"credentialed":     {"REX_SERVER": "unix://user:pw@/tmp/s.sock"},
		"malformed block":  {"REX_BLOCK": "block:../../x"},
		"browser override": {"BROWSER": "true"},
	} {
		envMap := map[string]string{
			"PATH":        tools + ":" + os.Getenv("PATH"),
			"HOME":        t.TempDir(),
			"BROWSER":     "rex-open",
			"REX_BIN_DIR": tools,
			"REX_SERVER":  "unix:///tmp/lavagna-rex-test.sock",
			"REX_BLOCK":   "block:22222222-2222-4222-8222-222222222222",
		}
		for k, v := range extra {
			envMap[k] = v
		}
		var env []string
		for k, v := range envMap {
			env = append(env, k+"="+v)
		}
		cmd := exec.Command(testBinary, "review", "--within", "200ms")
		cmd.Dir = repo
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: unexpected error %v\n%s", name, err, string(out))
		}
	}
	if _, err := os.Stat(rexLog); !os.IsNotExist(err) {
		b, _ := os.ReadFile(rexLog)
		t.Fatalf("untrusted Rex context should never invoke rex, got calls:\n%s", string(b))
	}

	// Failing rex CLI stderr must emit a redacted warning and never leak raw stderr.
	badTools := t.TempDir()
	rexCalled := filepath.Join(badTools, "rex-called")
	if err := os.WriteFile(filepath.Join(badTools, "rex"), []byte(fmt.Sprintf("#!/bin/sh\necho called >> %q\necho 'boom SECRET_REX_STDERR_LEAK' >&2\nexit 1\n", rexCalled)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badTools, "terminal-browser"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badTools, "rex-open"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(testBinary, "review")
	cmd.Dir = repo
	cmd.Env = []string{
		"PATH=" + badTools + ":" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"BROWSER=rex-open",
		"REX_BIN_DIR=" + badTools,
		"REX_SERVER=unix:///tmp/lavagna-rex-test.sock",
		"REX_BLOCK=block:22222222-2222-4222-8222-222222222222",
	}
	var stdout bytes.Buffer
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stderrR.Close()
	cmd.Stdout = &stdout
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		stderrW.Close()
		t.Fatal(err)
	}
	stderrW.Close()
	defer func() { _ = cmd.Process.Kill() }()

	warnCh := make(chan string, 1)
	allErrCh := make(chan string, 1)
	go func() {
		var lines []string
		sc := bufio.NewScanner(stderrR)
		sent := false
		for sc.Scan() {
			line := sc.Text()
			lines = append(lines, line)
			if !sent && strings.Contains(line, "cannot open the Rex panel") {
				warnCh <- line
				sent = true
			}
		}
		if !sent {
			warnCh <- ""
		}
		allErrCh <- strings.Join(lines, "\n")
	}()

	var warnLine string
	select {
	case warnLine = <-warnCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for redacted Rex failure warning on stderr")
	}
	if warnLine == "" {
		t.Fatalf("expected redacted Rex failure warning on stderr, got:\n%s", <-allErrCh)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signal interrupt failed: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("review with failing rex errored: %v\nstdout=%s", err, stdout.String())
	}
	stderrText := <-allErrCh
	if _, err := os.Stat(rexCalled); err != nil {
		t.Fatalf("failing rex stub was never invoked: %v", err)
	}
	if strings.Contains(stderrText, "SECRET_REX_STDERR_LEAK") || strings.Contains(stdout.String(), "SECRET_REX_STDERR_LEAK") {
		t.Fatalf("failing rex stderr leaked into lavagna output:\nstdout=%s\nstderr=%s", stdout.String(), stderrText)
	}
}

func TestMultiForkVisualCLIAndSymlinkRejection(t *testing.T) {
	dir := t.TempDir()
	fork1 := filepath.Join(dir, "1-escape-hatch")
	fork2 := filepath.Join(dir, "2-feedback-ui")
	bundleOpt := filepath.Join(fork1, "1c-bundle")
	for _, d := range []string{fork1, fork2, bundleOpt} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, body := range map[string]string{
		filepath.Join(fork1, "1a.html"):       "<!doctype html><html><body>1A</body></html>",
		filepath.Join(fork1, "1b.html"):       "<!doctype html><html><body>1B</body></html>",
		filepath.Join(bundleOpt, "index.html"): "<!doctype html><html><body>1C Bundle</body></html>",
		filepath.Join(fork2, "2a.html"):       "<!doctype html><html><body>2A</body></html>",
		filepath.Join(fork2, "2b.html"):       "<!doctype html><html><body>2B</body></html>",
	} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Symlink inside a visual directory must be rejected.
	symDir := filepath.Join(dir, "bad-fork")
	if err := os.MkdirAll(symDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(fork1, "1a.html"), filepath.Join(symDir, "link.html")); err != nil {
		t.Fatal(err)
	}
	symCmd := exec.Command(testBinary, "view", symDir)
	symCmd.Dir = dir
	symCmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "BROWSER=true"}
	if out, err := symCmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "symlinks are not allowed") {
		t.Fatalf("expected symlink rejection inside visual dir, err=%v out=%s", err, string(out))
	}

	// Run real multi-fork `lavagna view ./1-escape-hatch ./2-feedback-ui`.
	cmd := exec.Command(testBinary, "view", "./1-escape-hatch", "./2-feedback-ui")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "BROWSER=true"}
	var stdout bytes.Buffer
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stderrR.Close()
	cmd.Stdout = &stdout
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		stderrW.Close()
		t.Fatal(err)
	}
	stderrW.Close()
	defer func() { _ = cmd.Process.Kill() }()

	urlCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stderrR)
		for sc.Scan() {
			if idx := strings.Index(sc.Text(), "http://127.0.0.1:"); idx >= 0 {
				urlCh <- strings.TrimSpace(sc.Text()[idx:])
				return
			}
		}
		urlCh <- ""
	}()

	var pageURL string
	select {
	case pageURL = <-urlCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for lavagna URL")
	}
	if pageURL == "" {
		t.Fatal("lavagna did not emit a loopback URL")
	}

	resp, err := http.Get(pageURL + "data")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Token   string `json:"token"`
		Payload struct {
			Visuals []struct {
				Name  string `json:"name"`
				Path  string `json:"path"`
				Group string `json:"group"`
			} `json:"visuals"`
		} `json:"payload"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(data.Payload.Visuals) != 5 {
		t.Fatalf("expected 5 visual items (3 in fork1 + 2 in fork2), got %+v", data.Payload.Visuals)
	}
	if data.Payload.Visuals[0].Group != "1-escape-hatch" || data.Payload.Visuals[2].Name != "1c-bundle" || data.Payload.Visuals[3].Group != "2-feedback-ui" {
		t.Fatalf("unexpected grouped visual items: %+v", data.Payload.Visuals)
	}

	origin := strings.Split(pageURL, "/s/")[0]
	body := `{"verdict":"approve","picks":{"1-escape-hatch":"1-escape-hatch/1b.html","2-feedback-ui":"2-feedback-ui/2b.html"}}`
	req, _ := http.NewRequest("POST", pageURL+"submit", strings.NewReader(body))
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Lavagna-Token", data.Token)
	subResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	subResp.Body.Close()
	if subResp.StatusCode != http.StatusOK {
		t.Fatalf("submit status=%d, want 200", subResp.StatusCode)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("lavagna view failed: %v\nstdout=%s", err, stdout.String())
	}

	var got map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &got); err != nil {
		t.Fatalf("invalid stdout JSON %q: %v", stdout.String(), err)
	}
	if _, hasPick := got["pick"]; hasPick {
		t.Fatalf("expected single pick omitted in multi-fork output, got %s", stdout.String())
	}
	picks, ok := got["picks"].(map[string]any)
	if !ok || picks["1-escape-hatch"] != "1-escape-hatch/1b.html" || picks["2-feedback-ui"] != "2-feedback-ui/2b.html" {
		t.Fatalf("unexpected multi-fork picks JSON: %s", stdout.String())
	}
}

func startLavagnaData(t *testing.T, dir string, stdin string, args ...string) (string, string, map[string]any, *exec.Cmd, *bytes.Buffer) {
	t.Helper()
	cmd := exec.Command(testBinary, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "BROWSER=true"}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout bytes.Buffer
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stderrR.Close() })
	cmd.Stdout = &stdout
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		_ = stderrW.Close()
		t.Fatal(err)
	}
	_ = stderrW.Close()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	urlCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stderrR)
		for sc.Scan() {
			if idx := strings.Index(sc.Text(), "http://127.0.0.1:"); idx >= 0 {
				urlCh <- strings.TrimSpace(sc.Text()[idx:])
				return
			}
		}
		urlCh <- ""
	}()

	var pageURL string
	select {
	case pageURL = <-urlCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for lavagna URL")
	}
	if pageURL == "" {
		t.Fatalf("lavagna did not emit a loopback URL for %v", args)
	}
	resp, err := http.Get(pageURL + "data")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var data struct {
		Token   string         `json:"token"`
		Payload map[string]any `json:"payload"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		t.Fatal(err)
	}
	return pageURL, data.Token, data.Payload, cmd, &stdout
}

func submitLavagna(t *testing.T, pageURL, token, body string, cmd *exec.Cmd, stdout *bytes.Buffer) map[string]any {
	t.Helper()
	origin := strings.Split(pageURL, "/s/")[0]
	req, err := http.NewRequest("POST", pageURL+"submit", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Lavagna-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("submit status=%d, want 200", resp.StatusCode)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("command failed: %v\nstdout=%s", err, stdout.String())
	}
	var got map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &got); err != nil {
		t.Fatalf("invalid stdout JSON %q: %v", stdout.String(), err)
	}
	return got
}

func TestBenchCanonicalJSONAndSubmit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "eval.json")
	spec := `{
		"title": "Renderer Bench",
		"runs": ["base", "v2"],
		"winner": "v2",
		"metrics": [
			{"id": "scroll_ms", "label": "Scroll", "unit": "ms", "better": "down", "target": 16.7, "target_label": "60 fps", "values": [24.2, 12.1]}
		],
		"cases": [
			{"id": "long-list", "status": ["fail", "pass"], "note": "10k rows"}
		]
	}`
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	pageURL, token, payload, cmd, stdout := startLavagnaData(t, dir, "", "bench", path)
	bench := payload["bench"].(map[string]any)
	if bench["source"] != "json" || bench["baseline"] != "base" || bench["compare"] != "v2" {
		t.Fatalf("unexpected bench header: %+v", bench)
	}
	metrics := bench["metrics"].([]any)
	m0 := metrics[0].(map[string]any)
	if m0["better"] != "lower" || m0["targetLabel"] != "60 fps" {
		t.Fatalf("unexpected metric: %+v", m0)
	}
	cases := bench["cases"].([]any)
	c0 := cases[0].(map[string]any)
	st := c0["status"].(map[string]any)
	if st["base"] != "fail" || st["v2"] != "pass" {
		t.Fatalf("unexpected case status: %+v", c0)
	}

	got := submitLavagna(t, pageURL, token, `{
		"verdict": "approve",
		"pick": "v2",
		"bench": [
			{"metric": "scroll_ms", "run": "v2", "tag": "fix", "comment": "check jank on Safari"},
			{"case": "long-list", "tag": "question", "comment": "test 50k rows?"}
		]
	}`, cmd, stdout)
	if got["pick"] != "v2" {
		t.Fatalf("expected pick=v2, got %+v", got)
	}
	comments := got["bench"].([]any)
	if len(comments) != 2 {
		t.Fatalf("expected 2 bench comments, got %+v", comments)
	}
	first := comments[0].(map[string]any)
	if _, hasTag := first["tag"]; hasTag {
		t.Fatalf("expected default fix tag omitted, got %+v", first)
	}
	second := comments[1].(map[string]any)
	if second["tag"] != "question" {
		t.Fatalf("expected question tag preserved, got %+v", second)
	}
}

func TestBenchMapMetricsInlineRunsAndVersionAutoBaseline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "versions.json")
	spec := `{
		"runs": [
			{"id": "2.10", "scroll_ms": 22.0},
			{"id": "2.16", "scroll_ms": 17.8},
			{"id": "2.17", "scroll_ms": 14.1}
		],
		"metrics": {
			"scroll_ms": {"label": "Scroll", "unit": "ms", "better": "lower", "target": 16.7, "target_label": "60 fps, 16.7 ms"}
		}
	}`
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	pageURL, token, payload, cmd, stdout := startLavagnaData(t, dir, "", "bench", path)
	bench := payload["bench"].(map[string]any)
	if bench["baseline"] != "2.16" || bench["compare"] != "2.17" {
		t.Fatalf("expected baseline=2.16 compare=2.17, got %+v", bench)
	}
	m0 := bench["metrics"].([]any)[0].(map[string]any)
	vals := m0["values"].(map[string]any)
	if vals["2.10"] != 22.0 || vals["2.16"] != 17.8 || vals["2.17"] != 14.1 {
		t.Fatalf("unexpected inline values: %+v", vals)
	}
	submitLavagna(t, pageURL, token, `{"verdict":"approve"}`, cmd, stdout)
}

func TestBenchGoBenchMultiFileAndStdin(t *testing.T) {
	dir := t.TempDir()
	oldTxt := filepath.Join(dir, "old.txt")
	newTxt := filepath.Join(dir, "new.txt")
	oldBody := "BenchmarkParse-8 1000 1200 ns/op 512 B/op 4 allocs/op\nBenchmarkParse-8 1000 1000 ns/op 512 B/op 4 allocs/op\n"
	newBody := "BenchmarkParse-8 1000 800 ns/op 256 B/op 2 allocs/op\n"
	if err := os.WriteFile(oldTxt, []byte(oldBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newTxt, []byte(newBody), 0o644); err != nil {
		t.Fatal(err)
	}
	pageURL, token, payload, cmd, stdout := startLavagnaData(t, dir, "", "bench", oldTxt, newTxt)
	bench := payload["bench"].(map[string]any)
	if bench["source"] != "go-bench" || bench["baseline"] != "old" || bench["compare"] != "new" {
		t.Fatalf("unexpected go-bench multi-file payload: %+v", bench)
	}
	m0 := bench["metrics"].([]any)[0].(map[string]any)
	vals := m0["values"].(map[string]any)
	if m0["better"] != "lower" || vals["old"] != float64(1100) || vals["new"] != float64(800) {
		t.Fatalf("unexpected averaged go-bench metric: %+v", m0)
	}
	submitLavagna(t, pageURL, token, `{"verdict":"approve"}`, cmd, stdout)

	// Piped stdin go-bench with sub-benchmarks
	stdinData := "BenchmarkSort/quick-8 1000 500 ns/op\nBenchmarkSort/radix-8 1000 300 ns/op\n"
	p2, t2, pay2, c2, o2 := startLavagnaData(t, dir, stdinData, "bench")
	b2 := pay2["bench"].(map[string]any)
	if b2["source"] != "go-bench" || len(b2["runs"].([]any)) != 2 {
		t.Fatalf("unexpected stdin go-bench payload: %+v", b2)
	}
	submitLavagna(t, p2, t2, `{"verdict":"approve"}`, c2, o2)
}

func TestBenchCSVAmbiguousAndJSONLAblation(t *testing.T) {
	dir := t.TempDir()
	// Full hyperfine --export-csv gets unit="s" and better="lower".
	hfPath := filepath.Join(dir, "hyperfine.csv")
	hfBody := "command,mean,stddev,median,user,system,min,max\nold,1.50,0.10,1.48,1.20,0.10,1.40,1.70\nnew,1.10,0.05,1.09,0.90,0.08,1.05,1.20\n"
	if err := os.WriteFile(hfPath, []byte(hfBody), 0o644); err != nil {
		t.Fatal(err)
	}
	pageURL, token, payload, cmd, stdout := startLavagnaData(t, dir, "", "bench", hfPath)
	bench := payload["bench"].(map[string]any)
	if bench["source"] != "csv" {
		t.Fatalf("expected source=csv, got %+v", bench)
	}
	for _, raw := range bench["metrics"].([]any) {
		m := raw.(map[string]any)
		if m["unit"] != "s" || m["better"] != "lower" {
			t.Fatalf("hyperfine metric %q expected unit=s better=lower, got %+v", m["id"], m)
		}
	}
	submitLavagna(t, pageURL, token, `{"verdict":"approve"}`, cmd, stdout)

	// Generic CSV with mean, score, NaN/Inf, and numeric error column.
	genPath := filepath.Join(dir, "generic.csv")
	genBody := "variant,mean,score,error,bad\nold,0.72,42,0.05,NaN\nnew,0.81,44,0.02,Inf\n"
	if err := os.WriteFile(genPath, []byte(genBody), 0o644); err != nil {
		t.Fatal(err)
	}
	gp, gt, gpay, gc, goBuf := startLavagnaData(t, dir, "", "bench", genPath)
	gbench := gpay["bench"].(map[string]any)
	var gotMean, gotScore, gotError bool
	for _, raw := range gbench["metrics"].([]any) {
		m := raw.(map[string]any)
		switch m["id"] {
		case "mean":
			gotMean = true
			if b, ok := m["better"].(string); ok && b != "" {
				t.Fatalf("generic mean must leave better empty, got %q", b)
			}
		case "score":
			gotScore = true
			if b, ok := m["better"].(string); ok && b != "" {
				t.Fatalf("ambiguous score must leave better empty, got %q", b)
			}
		case "error":
			gotError = true
			if m["better"] != "lower" {
				t.Fatalf("numeric error column must be kept with better=lower, got %+v", m)
			}
		case "bad":
			t.Fatalf("NaN/Inf-only column must be skipped, got %+v", m)
		}
	}
	if !gotMean || !gotScore || !gotError {
		t.Fatalf("missing expected generic CSV metrics: %+v", gbench["metrics"])
	}
	submitLavagna(t, gp, gt, `{"verdict":"approve"}`, gc, goBuf)

	// JSON case with boolean status array.
	boolCasePath := filepath.Join(dir, "bool-cases.json")
	boolCaseBody := `{
		"runs": ["a", "b"],
		"metrics": [{"id": "pass_rate", "name": "Pass rate", "unit": "%", "values": [50, 100]}],
		"cases": [{"id": "c1", "status": [false, true]}]
	}`
	if err := os.WriteFile(boolCasePath, []byte(boolCaseBody), 0o644); err != nil {
		t.Fatal(err)
	}
	bp, bt, bpay, bc, boBuf := startLavagnaData(t, dir, "", "bench", boolCasePath)
	bb := bpay["bench"].(map[string]any)
	bm0 := bb["metrics"].([]any)[0].(map[string]any)
	if bm0["label"] != "Pass rate" {
		t.Fatalf("expected metric label from name='Pass rate', got %+v", bm0)
	}
	bst := bb["cases"].([]any)[0].(map[string]any)["status"].(map[string]any)
	if bst["a"] != "fail" || bst["b"] != "pass" {
		t.Fatalf("expected boolean status mapped to fail/pass, got %+v", bst)
	}
	submitLavagna(t, bp, bt, `{"verdict":"approve"}`, bc, boBuf)

	jlPath := filepath.Join(dir, "ablation.jsonl")
	jlBody := strings.Join([]string{
		`{"task":"t1","variant":"base","pass":true,"tokens":100,"note":"ok"}`,
		`{"task":"t2","variant":"base","pass":false,"tokens":200,"note":"timeout"}`,
		`{"task":"t1","variant":"fast","pass":true,"tokens":80}`,
		`{"task":"t2","variant":"fast","pass":true,"tokens":120}`,
	}, "\n")
	if err := os.WriteFile(jlPath, []byte(jlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	p2, t2, pay2, c2, o2 := startLavagnaData(t, dir, "", "bench", jlPath)
	b2 := pay2["bench"].(map[string]any)
	if b2["source"] != "jsonl" {
		t.Fatalf("expected source=jsonl, got %+v", b2)
	}
	var gotPassRate, gotTokens bool
	for _, raw := range b2["metrics"].([]any) {
		m := raw.(map[string]any)
		vals := m["values"].(map[string]any)
		if m["id"] == "pass_rate" && m["better"] == "higher" && vals["base"] == float64(50) && vals["fast"] == float64(100) {
			gotPassRate = true
		}
		if m["id"] == "tokens" && m["better"] == "lower" && vals["base"] == float64(150) && vals["fast"] == float64(100) {
			gotTokens = true
		}
	}
	if !gotPassRate || !gotTokens {
		t.Fatalf("unexpected jsonl metrics: %+v", b2["metrics"])
	}
	cases := b2["cases"].([]any)
	if len(cases) != 2 {
		t.Fatalf("expected 2 cases, got %+v", cases)
	}
	t2Case := cases[1].(map[string]any)
	if t2Case["note"].(map[string]any)["base"] != "timeout" {
		t.Fatalf("expected note timeout on t2 base, got %+v", t2Case)
	}
	submitLavagna(t, p2, t2, `{"verdict":"approve"}`, c2, o2)
}

func TestBenchMixedReviewAndTxtRegression(t *testing.T) {
	repo := makeTempGitRepo(t)
	evalPath := filepath.Join(repo, "eval.json")
	if err := os.WriteFile(evalPath, []byte(`{"runs":["a","b"],"metrics":[{"id":"latency_ms","unit":"ms","values":[10,8]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	pageURL, token, payload, cmd, stdout := startLavagnaData(t, repo, "", "review", "--diff", evalPath)
	if payload["diff"] == nil || payload["bench"] == nil {
		t.Fatalf("expected both diff and bench in mixed review, got keys=%v", payload)
	}
	submitLavagna(t, pageURL, token, `{"verdict":"approve"}`, cmd, stdout)

	// notes.txt must still route to Docs in `lavagna review` mode.
	notesPath := filepath.Join(repo, "notes.txt")
	if err := os.WriteFile(notesPath, []byte("plain review note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p2, t2, pay2, c2, o2 := startLavagnaData(t, repo, "", "review", notesPath)
	if pay2["docs"] == nil || pay2["bench"] != nil {
		t.Fatalf("expected notes.txt to load as docs (not bench), got docs=%v bench=%v", pay2["docs"], pay2["bench"])
	}
	submitLavagna(t, p2, t2, `{"verdict":"approve"}`, c2, o2)
}

func TestBenchInvalidInputsReturnExit2(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	realFile := filepath.Join(dir, "real.json")
	if err := os.WriteFile(realFile, []byte(`{"runs":["a","b"],"metrics":[{"id":"m","values":[1,2]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	symFile := filepath.Join(dir, "link.json")
	if err := os.Symlink(realFile, symFile); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"no args":      {"bench"},
		"broken json":  {"bench", broken},
		"symlink file": {"bench", symFile},
	} {
		cmd := exec.Command(testBinary, args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "BROWSER=true"}
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Errorf("%s: want exit code 2, got err=%v out=%q", name, err, string(out))
			continue
		}
		if !strings.Contains(string(out), `"lavagna":"invalid"`) {
			t.Errorf("%s: expected invalid JSON response, got %q", name, string(out))
		}
	}
}

func TestBenchClosingPassEdgeCases(t *testing.T) {
	dir := t.TempDir()

	// (a) Map-keyed values and status in canonical JSON.
	mapPath := filepath.Join(dir, "map.json")
	mapBody := `{
		"runs": ["base", "v2"],
		"metrics": [{"id": "lat", "unit": "ms", "values": {"base": 20, "v2": 10}}],
		"cases": [{"id": "c1", "status": {"base": "fail", "v2": "pass"}}]
	}`
	if err := os.WriteFile(mapPath, []byte(mapBody), 0o644); err != nil {
		t.Fatal(err)
	}
	p, tok, pay, cmd, out := startLavagnaData(t, dir, "", "bench", mapPath)
	mb := pay["bench"].(map[string]any)
	mVals := mb["metrics"].([]any)[0].(map[string]any)["values"].(map[string]any)
	cStat := mb["cases"].([]any)[0].(map[string]any)["status"].(map[string]any)
	if mVals["base"] != float64(20) || mVals["v2"] != float64(10) || cStat["base"] != "fail" || cStat["v2"] != "pass" {
		t.Fatalf("unexpected map-keyed JSON payload: %+v", mb)
	}
	submitLavagna(t, p, tok, `{"verdict":"approve"}`, cmd, out)

	// (b) TSV file.
	tsvPath := filepath.Join(dir, "eval.tsv")
	tsvBody := "variant\tcost\nold\t$1.50\nnew\t$0.90\n"
	if err := os.WriteFile(tsvPath, []byte(tsvBody), 0o644); err != nil {
		t.Fatal(err)
	}
	p, tok, pay, cmd, out = startLavagnaData(t, dir, "", "bench", tsvPath)
	tb := pay["bench"].(map[string]any)
	tm := tb["metrics"].([]any)[0].(map[string]any)
	if tm["unit"] != "$" || tm["better"] != "lower" {
		t.Fatalf("expected cell-detected $ unit with better=lower, got %+v", tm)
	}
	submitLavagna(t, p, tok, `{"verdict":"approve"}`, cmd, out)

	// (c) Single-file go test -bench.
	singleGoPath := filepath.Join(dir, "single.txt")
	singleGoBody := "BenchmarkAlpha-8 1000 400 ns/op 64 B/op\nBenchmarkBeta-8 1000 200 ns/op 32 B/op\n"
	if err := os.WriteFile(singleGoPath, []byte(singleGoBody), 0o644); err != nil {
		t.Fatal(err)
	}
	p, tok, pay, cmd, out = startLavagnaData(t, dir, "", "bench", singleGoPath)
	sgb := pay["bench"].(map[string]any)
	if sgb["source"] != "go-bench" || len(sgb["runs"].([]any)) != 2 || len(sgb["metrics"].([]any)) != 2 {
		t.Fatalf("unexpected single-file go-bench payload: %+v", sgb)
	}
	submitLavagna(t, p, tok, `{"verdict":"approve"}`, cmd, out)

	// (e) JSONL with "status": "error" counting in pass_rate denominator (50%, not 100%),
	//     and numeric "pass" column kept as a metric.
	errJL := filepath.Join(dir, "err.jsonl")
	errBody := strings.Join([]string{
		`{"task":"t1","variant":"v1","status":"pass"}`,
		`{"task":"t2","variant":"v1","status":"error"}`,
		`{"task":"t3","variant":"v1","status":"skip"}`,
	}, "\n")
	if err := os.WriteFile(errJL, []byte(errBody), 0o644); err != nil {
		t.Fatal(err)
	}
	p, tok, pay, cmd, out = startLavagnaData(t, dir, "", "bench", errJL)
	eb := pay["bench"].(map[string]any)
	em := eb["metrics"].([]any)[0].(map[string]any)
	if em["id"] != "pass_rate" || em["values"].(map[string]any)["v1"] != float64(50) {
		t.Fatalf("expected error counted in pass_rate denominator (50%%) and skip excluded, got %+v", em)
	}
	submitLavagna(t, p, tok, `{"verdict":"approve"}`, cmd, out)

	numPassCSV := filepath.Join(dir, "numpass.csv")
	numPassBody := "variant,pass\nold,0.82\nnew,0.91\n"
	if err := os.WriteFile(numPassCSV, []byte(numPassBody), 0o644); err != nil {
		t.Fatal(err)
	}
	p, tok, pay, cmd, out = startLavagnaData(t, dir, "", "bench", numPassCSV)
	nb := pay["bench"].(map[string]any)
	nm := nb["metrics"].([]any)[0].(map[string]any)
	if nm["id"] != "pass" || nm["values"].(map[string]any)["old"] != 0.82 {
		t.Fatalf("numeric pass column must stay a metric, got %+v", nm)
	}
	submitLavagna(t, p, tok, `{"verdict":"approve"}`, cmd, out)

	// (f) Duplicate CSV header units Memory (MB),Memory (KB) get distinct metric IDs.
	dupCSV := filepath.Join(dir, "dup.csv")
	dupBody := "variant,Memory (MB),Memory (KB)\nold,120,2048\nnew,100,1024\n"
	if err := os.WriteFile(dupCSV, []byte(dupBody), 0o644); err != nil {
		t.Fatal(err)
	}
	p, tok, pay, cmd, out = startLavagnaData(t, dir, "", "bench", dupCSV)
	db := pay["bench"].(map[string]any)
	dMetrics := db["metrics"].([]any)
	if len(dMetrics) != 2 {
		t.Fatalf("expected 2 metrics, got %+v", dMetrics)
	}
	id0 := dMetrics[0].(map[string]any)["id"].(string)
	id1 := dMetrics[1].(map[string]any)["id"].(string)
	if id0 == id1 || id0 == "" || id1 == "" {
		t.Fatalf("expected distinct non-empty metric IDs, got %q and %q", id0, id1)
	}
	submitLavagna(t, p, tok, `{"verdict":"approve"}`, cmd, out)

	// (g) Single-line JSONL piped via stdin.
	p, tok, pay, cmd, out = startLavagnaData(t, dir, `{"variant":"v1","latency_ms":12.5}`+"\n", "bench")
	slb := pay["bench"].(map[string]any)
	if slb["source"] != "jsonl" || len(slb["runs"].([]any)) != 1 || len(slb["metrics"].([]any)) != 1 {
		t.Fatalf("unexpected single-line JSONL stdin payload: %+v", slb)
	}
	submitLavagna(t, p, tok, `{"verdict":"approve"}`, cmd, out)
}
