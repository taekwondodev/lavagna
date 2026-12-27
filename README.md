# lavagna

An opt-in, artifact-native browser workbench for reviewing Git diffs, Markdown specs/ADRs/grilling docs, and visual/UI artifacts, returning one compact JSON decision batch to the invoking shell.

Zero custom LLM authoring. Zero external Go dependencies. Works in any terminal or agent harness, natively inside Rex (`terminal-browser`) or any browser.

## Install

```sh
make install
```

Building requires the Go version in [`go.mod`](go.mod). On macOS `make install` also builds `~/Applications/Lavagna.app` for native notifications (requires Xcode Command Line Tools / `swiftc`). `make uninstall` removes what `make install` installed. The binary embeds its browser UI and [Atkinson Hyperlegible Next fonts](internal/page/assets/fonts) (SIL OFL 1.1).

## Commands

```sh
lavagna review [flags] [target...]   # Smart default: Git diff, .md spec, visual, or mixed tabs
lavagna spec   [flags] [file.md...]  # Annotate Markdown spec / ADR / grilling doc (or stdin)
lavagna view   [flags] <path...>     # Visual & UI canvas for images, SVG, HTML, or dirs
```

All commands are **one-shot**: open in Rex/browser, inspect and annotate, press `Ctrl+Enter` to emit one compact JSON line on `stdout`, and exit automatically.

### Optional flags

- `--base REF`: Git base ref or range (`main`, `HEAD~2`, `main..HEAD`).
- `--diff`: Include the Git diff tab alongside explicit spec or visual targets.
- `--goal TEXT`: 1-line session goal pinned in the Compass bar.
- `--ac TEXT`: Acceptance criterion for the checklist (repeatable).
- `--findings FILE`: Structured JSON findings file (`{goal, acs, findings, consider, smell, rule_proposals}` or an array of findings).
- `--title TEXT`: Override the workbench title.
- `--within DURATION`: Exit cleanly with `{"lavagna":"timeout"}` after `DURATION` (e.g. `10m`).

### Direction & Critical-Path Guard

On every repository, `lavagna` automatically inspects touched files, computes module blast-radius, flags dependency/security/persistence/contract boundaries, and discovers project compass docs (`CONTEXT.md`, `ARCHITECTURE.md`, `AGENTS.md`, `README.md`). Optionally add a tiny `.lavagna.json` at repo root to pin project direction, invariants, `critical_paths` globs, and `avoid` guardrails.

## Documentation

| Need | Start here |
| --- | --- |
| Workflows, shortcuts, `.lavagna.json`, diagrams, and JSON output | [Review workbench](docs/review.md) |
| Domain vocabulary | [Domain context](CONTEXT.md) |
| Component map and boundaries | [Architecture](docs/ARCHITECTURE.md) |
| Trust model and isolation | [Security](SECURITY.md) |
| Build, tests, and token measurement | [Development](docs/DEVELOPMENT.md) |
| Agent instructions | [AGENTS.md](AGENTS.md) |
