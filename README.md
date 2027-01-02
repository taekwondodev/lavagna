# lavagna

An artifact-native browser workbench for reviewing Git diffs, Markdown specs/ADRs/grilling docs, visual/UI artifacts, and evals/benchmarks, returning one compact JSON decision batch to the invoking shell.

Zero custom LLM authoring. Zero external Go dependencies. Works in any terminal or agent harness, natively inside Rex (`terminal-browser`) or any browser.

## Install

```sh
make install
```

Building requires the Go version in [`go.mod`](go.mod). `make uninstall` removes what `make install` installed. Run `make install-skill` to symlink the opt-in user-invoked agent skill ([`skills/lavagna/SKILL.md`](skills/lavagna/SKILL.md)) into `~/.agents/skills/lavagna`. The binary embeds its browser UI and [Atkinson Hyperlegible Next fonts](internal/page/assets/fonts) (SIL OFL 1.1).

## Commands

```sh
lavagna review [flags] [target...]   # Smart default: Git diff, .md spec, visual, or mixed tabs
lavagna spec   [flags] [file.md...]  # Annotate Markdown spec / ADR / grilling doc (or stdin)
lavagna view   [flags] <path...>     # Visual & UI canvas (images, SVG, HTML, bundle dir, or 1 dir/fork)
lavagna bench  [flags] [file...]     # Evals, ablations & benchmarks (JSON, JSONL, CSV/TSV, go test -bench)
```

All commands are **one-shot**: open in Rex/browser, inspect and annotate, press `Ctrl+Enter` to emit one compact JSON line on `stdout`, and exit automatically.

### Optional flags

- `--base REF`: Git base ref or range (`main`, `HEAD~2`, `main..HEAD`).
- `--diff`: Include the Git diff tab alongside explicit spec or visual targets.
- `--ac TEXT`: Acceptance criterion for the checklist (repeatable).
- `--findings FILE`: Structured JSON findings file (`{acs, findings, consider, smell, rule_proposals}` or an array of findings).
- `--title TEXT`: Title shown in the topbar and browser tab.
- `--within DURATION`: Exit cleanly with `{"lavagna":"timeout"}` after `DURATION` (e.g. `10m`).

## Documentation

| Need | Start here |
| --- | --- |
| Workflows, shortcuts, critical-path rules, diagrams, and JSON output | [Review workbench](docs/review.md) |
| Use lavagna from a coding agent | [Lavagna skill](skills/lavagna/SKILL.md) |
| Domain vocabulary | [Domain context](CONTEXT.md) |
| Component map and isolation boundaries | [Architecture](docs/ARCHITECTURE.md) |
| Security policy and reporting | [Security](SECURITY.md) |
| Build, tests, and token measurement | [Development](docs/DEVELOPMENT.md) |
| Repository agent instructions | [AGENTS.md](AGENTS.md) |
