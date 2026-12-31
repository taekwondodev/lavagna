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
	for _, want := range []string{"lavagna review", "lavagna spec", "lavagna view", "--base", "--ac", "--findings", "--title"} {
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
