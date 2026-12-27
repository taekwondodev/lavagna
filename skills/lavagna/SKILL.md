---
name: lavagna
description: Open the opt-in one-shot Lavagna browser workbench for Git diffs, Markdown specs or grilling, and visual/UI review.
disable-model-invocation: true
---

# Lavagna

Invoke `lavagna` only when the user asks for it. Every command is one-shot: it opens the browser or Rex panel, blocks until `Ctrl+Enter` or cancel, prints one compact JSON line on `stdout`, and exits cleanly. Do not run a close command.

## Command selection

- **Git diff and code review:** `lavagna review [--base REF] [--goal TEXT] [--ac TEXT]... [--findings FILE]`
- **Markdown specs, ADRs, and grilling:** `lavagna spec [FILE.md...] [--goal TEXT] [--ac TEXT]...` (reads `stdin` when no file is given)
- **Visual and UI canvas:** `lavagna view <image|svg|html|dir>...`
- **Combined tabs:** pass mixed targets or `--diff` (for example `lavagna review --diff docs/spec.md ./proto/`)
- **Bounded shell timeouts:** pass `--within DURATION` (for example `--within 10m`) when the shell tool enforces a foreground timeout; `{"lavagna":"timeout"}` exits cleanly so you can re-invoke if needed.

Keep input artifact-native: read existing diffs, files, and visuals directly from disk instead of rewriting source code into custom prose.

## Authoring for `lavagna spec` (grilling and specs)

Use standard CommonMark/GFM. Two optional Markdown conventions unlock interactive UI features:

- **Native SVG diagrams:** fenced blocks tagged ```` ```flow TITLE ````, ```` ```sequence TITLE ````, or ```` ```bars TITLE ```` render inline SVG measured with the page font.
- **Clickable grilling choices:** a heading (optional `{id="key"}`) followed by 2 to 6 `- [option-id] Label {recommended}` items (with optional 2-space indented detail lines below each item) renders an interactive choice card returned under `choices`.

## Optional structured inputs

- **`--findings FILE` JSON:** accepts a findings array or `{ "goal": "...", "acs": ["..."], "findings": [{ "id": "F-1", "severity": "hard|spec|act_on|consider|smell|rule-proposal", "path": "file.go", "line": 42, "title": "...", "detail": "..." }] }`.
- **Repo `.lavagna.json`:** when the user asks to configure project direction and critical-path protection for a repository, write a small `.lavagna.json` at repo root with keys `direction` (string), `invariants` (string array), `critical_paths` (glob array), and `avoid` (string array).

## Handling the JSON result

Parse the single `stdout` JSON line (`lavagna`: `"review"`, `"cancelled"`, or `"timeout"`):

- Honor `verdict` (`approve`, `changes`, `comment`) and treat `direction: "drift"` or `"critical-path"` as high-priority course corrections before editing further.
- Act on anchored items in `diff` (`path`, `side`, `lines`, `tag`, `comment`), `doc` (`file`, `lines`, `quote`, `tag`, `comment`), `choices`, `pick`, `findings`, and `acs`.
- When `visual[].crop` contains a PNG file path, read or inspect that cropped image before applying visual edits.

Completion: the command returned a parsed JSON outcome and every user decision, direction signal, and anchored annotation is reflected in the next action or reply.
