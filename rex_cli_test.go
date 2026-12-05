package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRexRoundRoutesThePageAndNotificationWithoutChangingFeedback(t *testing.T) {
	for _, override := range []bool{false, true} {
		t.Run(fmt.Sprintf("browser_override=%v", override), func(t *testing.T) {
			environ := env(t, "LAVAGNA_SESSION=rex-round")
			tools := t.TempDir()
			log := filepath.Join(tools, "rex-calls")
			panelFile := filepath.Join(tools, "panel")
			writeFiles(t, tools, map[string]string{
				"rex": fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
case " $* " in
  *" block ls "*)
    printf '{"blocks":[{"block_id":"block:22222222-2222-4222-8222-222222222222","placement":"placed","creator_name":"com.superlogical.terminal"}'
    if [ -f %q ]; then printf ','; cat %q; fi
    printf ']}'; exit 0 ;;
  *" block focus "*|*" do session.select "*)
    printf '{}'; exit 0 ;;
  *" session inspect "*)
    printf '{"session_id":"session:11111111-1111-4111-8111-111111111111"}'; exit 0 ;;
  *" client ls "*)
    printf '{"clients":[{"client_id":"client:33333333-3333-4333-8333-333333333333","info":{"kind":"app","platform":"macos"},"session_ids":["session:11111111-1111-4111-8111-111111111111"]}]}'; exit 0 ;;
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
`, log, panelFile, panelFile, panelFile),
				"terminal-browser": "#!/bin/sh\nexit 0\n",
				"open":             fmt.Sprintf("#!/bin/sh\nprintf 'FALLBACK\\n' >> %q\n", log),
			})
			for _, name := range []string{"rex", "terminal-browser", "open"} {
				if err := os.Chmod(filepath.Join(tools, name), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			browser := "BROWSER=rex-open"
			if override {
				browser = "BROWSER=true"
			}
			environ = append(environ, browser, "PATH="+tools+":"+os.Getenv("PATH"), "REX_BIN_DIR="+tools,
				"REX_SERVER=unix:///tmp/lavagna-rex-test.sock",
				"REX_BLOCK=block:22222222-2222-4222-8222-222222222222")
			read := fakeNotifier(t, environ, 0)
			c := startRound(t, environ, decision)
			c.page()
			deadline := time.Now().Add(5 * time.Second)
			for len(read()) == 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			lines := read()
			if len(lines) != 1 {
				t.Fatalf("notifications: %q", lines)
			}
			if override {
				if want := "2|first " + c.url; lines[0] != want {
					t.Fatalf("override notification: %q, want %q", lines[0], want)
				}
				if calls, _ := os.ReadFile(log); len(calls) != 0 {
					t.Fatalf("BROWSER override consulted Rex: %s", calls)
				}
			} else {
				prefix := "4|first " + c.url + " --rex "
				payload, ok := strings.CutPrefix(lines[0], prefix)
				if !ok || !json.Valid([]byte(payload)) || strings.Contains(payload, c.url) {
					t.Fatalf("notification lacks opaque Rex destination: %q", lines[0])
				}
				for time.Now().Before(deadline) {
					calls, _ := os.ReadFile(log)
					if strings.Contains(string(calls), " split ") {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				calls, _ := os.ReadFile(log)
				if !strings.Contains(string(calls), " split ") {
					t.Fatalf("Rex did not open the page: %s", calls)
				}
				click := exec.Command(binary, "rex-click", c.url, payload)
				click.Env = environ
				if out, err := click.CombinedOutput(); err != nil || len(out) != 0 {
					t.Fatalf("notification callback: %v, %s", err, out)
				}
				bad := exec.Command(binary, "rex-click", c.url, "not-json")
				bad.Env = environ
				out, err := bad.CombinedOutput()
				if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 ||
					!strings.Contains(string(out), "cannot show the Rex panel") || strings.Contains(string(out), c.url) {
					t.Fatalf("invalid callback must fail safely: %v, %s", err, out)
				}
				calls, _ = os.ReadFile(log)
				if !strings.Contains(string(calls), " block focus ") || !strings.Contains(string(calls), " do session.select ") ||
					strings.Count(string(calls), " split ") != 1 || strings.Contains(string(calls), "FALLBACK") {
					t.Fatalf("callback must focus without duplicate creation or browser fallback: %s", calls)
				}
			}
			got := c.answer("s-0123456789abcdef", `{"storage":{"choice":"file"}}`)
			want := `{"lavagna":"feedback","round":"r1","submission":"s-0123456789abcdef","questions":{"storage":{"choice":"file"}}}`
			if got != want {
				t.Fatalf("feedback: %s, want %s", got, want)
			}
		})
	}
}
