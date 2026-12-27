package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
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

func TestHelpIsCompactAndZeroCeremony(t *testing.T) {
	out, err := exec.Command(testBinary, "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("--help failed: %v\n%s", err, out)
	}
	s := string(out)
	for _, want := range []string{"lavagna review", "lavagna spec", "lavagna view", "--base", "--goal", "--findings"} {
		if !strings.Contains(s, want) {
			t.Fatalf("help missing %q:\n%s", want, s)
		}
	}
	if len(s) > 900 {
		t.Fatalf("help text too verbose (%d bytes); keep it ultra-compact:\n%s", len(s), s)
	}
}

func TestReviewTimeoutAndRexNotificationRouting(t *testing.T) {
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
	_ = os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644)
	runGit("add", "a.go")
	runGit("commit", "-m", "init")
	_ = os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\nvar x = 1\n"), 0o644)

	home := t.TempDir()
	notifyLog := filepath.Join(home, "notified")
	helper := filepath.Join(home, "Applications", "Lavagna.app", "Contents", "MacOS", "lavagna-notifier")
	_ = os.MkdirAll(filepath.Dir(helper), 0o755)
	_ = os.WriteFile(helper, []byte(fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\n", notifyLog)), 0o755)

	cmd := exec.Command(testBinary, "review", "--within", "350ms")
	cmd.Dir = repo
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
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
	pageURL := urlRE.FindString(stderr.String())
	if pageURL == "" {
		t.Fatalf("stderr missing loopback capability URL: %q", stderr.String())
	}
	// Verify notification helper received the exact URL
	deadline := time.Now().Add(2 * time.Second)
	var notified string
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(notifyLog); err == nil && len(b) > 0 {
			notified = strings.TrimSpace(string(b))
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if notified != "first "+pageURL {
		t.Fatalf("notification=%q, want %q", notified, "first "+pageURL)
	}
}

func TestReviewSubmitOverHTTP(t *testing.T) {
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
	_ = os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644)
	runGit("add", "a.go")
	runGit("commit", "-m", "init")
	_ = os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\nvar x = 1\n"), 0o644)

	cmd := exec.Command(testBinary, "review")
	cmd.Dir = repo
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"BROWSER=true",
	}
	var stdout bytes.Buffer
	stderrR, stderrW, _ := os.Pipe()
	cmd.Stdout = &stdout
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()

	urlRE := regexp.MustCompile(`http://127\.0\.0\.1:\d+/s/[0-9a-f]{64}/`)
	buf := make([]byte, 1024)
	n, _ := stderrR.Read(buf)
	pageURL := urlRE.FindString(string(buf[:n]))
	if pageURL == "" {
		t.Fatalf("no URL in stderr: %q", string(buf[:n]))
	}

	resp, err := http.Get(pageURL + "data")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&data)
	resp.Body.Close()

	origin := strings.Split(pageURL, "/s/")[0]
	req, _ := http.NewRequest("POST", pageURL+"submit", strings.NewReader(`{"verdict":"approve"}`))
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
}
