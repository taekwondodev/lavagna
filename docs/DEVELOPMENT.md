# Develop lavagna

Daily use starts in [Review workbench](review.md). The [component map](ARCHITECTURE.md#components) locates implementation owners; [AGENTS.md](../AGENTS.md) routes agent work to project instructions.

## Setup

Use the Go version in [`go.mod`](../go.mod). The binary uses only the Go standard library and embeds the browser UI and font assets. [`Makefile`](../Makefile) owns installation.

```sh
go test ./...
go build -o /tmp/lavagna .
```

Read [delivery policy](agents/delivery.md) before preparing a branch or publishing.

## Verification

Lavagna uses an **E2E-only testing standard** paired with **mechanical lint/guardrail tests**. Do not add unit tests for internal packages; verify user-facing and security behavior at the CLI, loopback HTTP, and live browser boundaries, and enforce repository invariants mechanically (enforced by [`lint_test.go`](../lint_test.go)).

Run `go test ./...` and build to a temporary path so verification does not overwrite the installed binary. Match additional checks to the changed boundary:

| Boundary | Checks |
| --- | --- |
| CLI E2E, Git/visual/Rex boundaries, and root guardrails (`cli_test.go`, `docs_test.go`, `lint_test.go`) | `go test -v .` |
| Loopback server, security, XSS sanitization, browser E2E, layout, and frame isolation (`internal/live`) | `go test -v ./internal/live` |
| Theme contrast, design tokens, English-only copy, and stateless shell lint (`internal/page/tokens_test.go`) | `go test -v ./internal/page` |
| Mechanical repo lint rules only (`lint_test.go`) | `go test -v -run TestLint .` |
| Agent-facing token budget | `uv run scripts/measure-context.py` |

Browser tests use [`internal/cdptest`](../internal/cdptest) to drive headless Chrome and skip if Chrome or Chromium is unavailable. Check for skips before claiming browser coverage. The workbench layout suite (`internal/live/ui_test.go`) checks facts rather than pixels (overflow, covered or clipped controls, minimum text size, interaction budgets, motion) in both themes at 480, 720, and 1440px; set `LAVAGNA_UI_SHOTS=<dir>` to also write PNG screenshots for manual review. Mechanical guardrails (`lint_test.go`, `docs_test.go`, `internal/page/tokens_test.go`) run without a browser. CLI tests set `BROWSER=true` and an isolated `HOME` (or stub `rex` / `terminal-browser` binaries) so they never open user tabs or touch a live Rex session.

## Documentation ownership

| Artifact | Responsibility |
| --- | --- |
| GitHub issue | Problem, scope, acceptance criteria, and open work decisions |
| Pull request | Change explanation, review discussion, and verification |
| [`CONTEXT.md`](../CONTEXT.md) | Domain terms and meanings |
| [`AGENTS.md`](../AGENTS.md) | Repository-wide agent instructions and reading triggers |
| [`Architecture`](ARCHITECTURE.md) | Component responsibilities and boundaries |
| [`README.md`](../README.md) | Introduction, installation, and quick command reference |
| [`Review workbench`](review.md) | Commands, Compass/critical-path guard, Markdown, Visual canvas, shortcuts, and JSON schema |
| [`Security`](../SECURITY.md) | Security policy, scope, and vulnerability reporting |
| `docs/DEVELOPMENT.md` | Contributor setup, verification, and documentation ownership |
| `docs/agents/` | Project-specific tracker, labels, delivery, and domain conventions |
