# Working on lavagna

Use `dev-cycle` from the shared workflow library. Keep shared procedures there.

## Project compass

- **Primary measure:** agent-facing CLI and stdout JSON stay within [`scripts/measure-context.py`](scripts/measure-context.py) token ceilings while keeping frequent browser review actions within 1-2 clicks.
- **Critical path:** loopback trust boundary (`internal/live`, `SECURITY.md`), local artifact loaders (`internal/review`), Rex split lifecycle (`internal/rex`), and CLI parsing (`main.go`), tracked in [`docs/agents/review-rules.json`](docs/agents/review-rules.json).
- **Complexity budget:** zero external Go dependencies (stdlib only), one-shot stateless lifecycle (no persistent ledger, daemon, or browser storage), and E2E-only verification plus mechanical guardrails.
- **Non-goals:** multi-round question ledgers, custom authoring DSLs, mandatory `dev-cycle` hooks, or external network calls from the browser shell.

## Testing

Lavagna is **E2E-only**. Do not add unit tests for internal packages; test observable behavior through the E2E suites ([`cli_test.go`](cli_test.go), [`internal/live`](internal/live)) and enforce repository direction, design, and invariant rules through mechanical lint/guardrail tests ([`lint_test.go`](lint_test.go), [`docs_test.go`](docs_test.go), [`internal/page/tokens_test.go`](internal/page/tokens_test.go), [`scripts/measure-context.py`](scripts/measure-context.py)). See [Verification](docs/DEVELOPMENT.md#verification).

## Read for the change

- **Documentation:** follow [documentation ownership](docs/DEVELOPMENT.md#documentation-ownership).
- **Domain behavior or terminology:** read [CONTEXT.md](CONTEXT.md) and follow [domain guidance](docs/agents/domain.md).
- **Components or boundaries:** read [Architecture](docs/ARCHITECTURE.md).
- **Resource loading, browser isolation, authorization, or host data:** read [Architecture](docs/ARCHITECTURE.md#isolation-boundaries) and [Security](SECURITY.md).
- **Commands, critical-path guard, Markdown specs, Visual canvas, or JSON output:** read [Review workbench](docs/review.md).
- **Setup and verification:** read [Development](docs/DEVELOPMENT.md#verification).
- **Implementation or delivery:** read [delivery policy](docs/agents/delivery.md) before preparing a branch or publishing.
- **Issue work:** read [tracker conventions](docs/agents/issue-tracker.md); for creation or state changes, also read [label policy](docs/agents/triage-labels.md).
