# Develop lavagna

Daily use starts in [Review workbench](review.md). The [component map](ARCHITECTURE.md#components) locates implementation owners; [AGENTS.md](../AGENTS.md) routes agent work to project instructions.

## Setup

Use the Go version in [`go.mod`](../go.mod). The binary uses only the Go standard library and embeds the browser UI and font assets. [`Makefile`](../Makefile) owns installation; on macOS it compiles `macos/notifier` with `swiftc` and ad-hoc signs `~/Applications/Lavagna.app`.

```sh
go test ./...
go build -o /tmp/lavagna .
```

Read [delivery policy](agents/delivery.md) before preparing a branch or publishing.

## Verification

Run `go test ./...` and build to a temporary path so verification does not overwrite the installed binary. Match additional checks to the changed boundary:

| Boundary | Checks |
| --- | --- |
| Diff parser, Compass/critical-path, findings, Markdown, visuals | `go test -v ./internal/review` |
| Lexical syntax highlighting | `go test -v ./internal/highlight` |
| Diagram grammar, font metrics, and layout | `go test -v ./internal/diagram`; `BenchmarkFlowAtTheLimit` |
| One-shot server, security, browser E2E, and frame isolation | `go test -v ./internal/live` |
| Rex panel reconciliation and routing | `go test -v ./internal/rex` |
| CLI flags, timeout, submit, and notifier routing | `go test -v .` |
| Agent-facing token budget | `uv run scripts/measure-context.py` |

Browser tests use [`internal/cdptest`](../internal/cdptest) to drive headless Chrome and skip if Chrome or Chromium is unavailable. Check for skips before claiming browser coverage. CLI tests set `BROWSER=true` and an isolated `HOME` so they never open user tabs or invoke the installed notification helper. After changing `macos/notifier`, compile it and verify notification text and click routing on macOS by hand.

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
