---
name: lavagna
description: One-shot browser workbench for Git diffs, Markdown specs, visuals, and evals/benchmarks.
disable-model-invocation: true
---

# Lavagna

Run only when asked. One-shot: opens browser/Rex, prints one compact JSON line on `stdout`, and exits.

## Commands

- `lavagna review [--base REF] [--diff] [--title TEXT] [--ac TEXT]... [--findings FILE] [target...]` (default: Git diff; accepts mixed targets including `.json`/`.jsonl`/`.csv`/`.tsv`)
- `lavagna spec [FILE.md...] [--title TEXT]` (or `stdin`)
- `lavagna view <path...> [--title TEXT]`: 1 file or `index.html` dir = 1 selectable option (`Choose this` -> `pick`). For 2+ independent visual forks in one run, pass 1 directory per fork (`lavagna view ./fork-1 ./fork-2`), each containing its option files or `index.html` dirs -> `picks`. HTML iframes are sandboxed: in-page controls only preview/simulate and never submit choices.
- `lavagna bench [FILE...] [--title TEXT]` (or `stdin`): evals, ablations, and benchmarks (`.json`, `.jsonl`, `.csv`/`.tsv`, or 1+ `go test -bench` `.txt` files).
- Bounded timeout: `--within DURATION` exits cleanly with `{"lavagna":"timeout"}`.
- Pass real diffs, files, visuals, and benchmark outputs directly; do not rewrite code into prose.

## Spec authoring and structured inputs

- Mermaid SVG: fenced ```` ```mermaid ```` (`flowchart LR`/`TD`, `sequenceDiagram`); trailing `!`/`?`/`+` marks critical/risk/change.
- Decision cards: heading (optional `{id="key"}`) + 2-6 `- [option-id] Label {recommended}` items (2-space indented detail) -> `choices`.
- `--findings FILE`: findings array or `{"acs":["..."],"findings":[{"id","severity","path","line","title","detail"}]}`.
- Bench JSON: `{"title","summary","runs":["a","b"],"baseline":"a","winner":"b","metrics":[{"id","label","unit","better":"lower"|"higher","target":16.7,"targetLabel":"60 fps","values":[...]}],"cases":[{"id","label","status":["fail","pass"],"note":"..."}]}` (`values`/`status` accept positional arrays or `{runId: val}` maps).
- Critical paths: `critical_paths` globs in `docs/agents/review-rules.json`.

## Result JSON

- Act on `verdict` (`approve`, `changes`, `comment`), `note`, `diff`, `doc`, `choices`, `pick`, `picks`, `bench`, `findings`, and `acs`.
- Treat `"tag":"drift"` as high-priority scope correction before further edits; inspect any `visual[].crop` PNG path before applying visual edits.
