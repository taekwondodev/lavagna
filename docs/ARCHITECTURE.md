# Architecture

Lavagna is a zero-dependency Go CLI that serves an ephemeral, loopback-only review workbench in the browser and returns one compact JSON line to `stdout`. [CONTEXT.md](../CONTEXT.md) defines domain terms, [Review workbench](review.md) describes commands and UI behavior, and [Security](../SECURITY.md) states the security policy and threat-model scope.

## Components

| Owner | Responsibility | Reference |
| --- | --- | --- |
| [`main.go`](../main.go) | Parse `review`, `spec`, `view`, `--help`, and internal `rex-click` commands | [Commands](review.md#commands) |
| [`internal/review`](../internal/review) | Load Git diffs, Direction & Critical-Path compass (`.lavagna.json` + zero-config heuristics), structured findings/ACs, GFM Markdown with source-line maps and diagrams, and bounded visual/HTML bundles | [Review workbench](review.md) |
| [`internal/highlight`](../internal/highlight) | Zero-dependency lexical syntax highlighting for diffs and Markdown code blocks | [`highlight.go`](../internal/highlight/highlight.go) |
| [`internal/diagram`](../internal/diagram) | Parse standard Mermaid (`flowchart LR`/`TD`, `sequenceDiagram`) and short `flow`/`sequence` blocks, measure labels with the embedded font, and emit static SVG for both Markdown specs and the Compass impact map | [Markdown specs](review.md#markdown-specs-diagrams-and-grilling) |
| [`internal/live`](../internal/live) | Run the one-shot loopback HTTP server, enforce capability/Origin/token checks, serve sandboxed frames, save pin crops, open Rex/browser, notify macOS, and emit compact JSON | [One-shot flow](#one-shot-flow) |
| [`internal/page`](../internal/page) | Embed `workbench.html`, `workbench.css`, `workbench.js`, and `AtkinsonHyperlegibleNext.ttf` | [`page.go`](../internal/page/page.go) |
| [`internal/rex`](../internal/rex) | Capture a local Rex destination; open, reuse, and focus a `terminal-browser` panel | [Rex](review.md#rex-and-macos-notifications) |
| [`macos/notifier`](../macos/notifier) | macOS helper app: post fixed-text notification and focus Rex or Chrome on click | [Notifications](review.md#rex-and-macos-notifications) |
| [`internal/cdptest`](../internal/cdptest) | Headless Chrome DevTools harness for browser E2E and isolation tests | [Development](DEVELOPMENT.md#verification) |

## One-shot flow

1. `review.Load` inspects positional targets, flags, Git state, optional `.lavagna.json`, and optional `--findings` JSON directly from disk without LLM authoring.
2. `live.Run` binds `127.0.0.1:0` with a random 64-hex capability path (`/s/<cap>/`) and a random per-run `Lavagna-Token`, prints the URL to `stderr`, opens the page via `$BROWSER`, Rex (`internal/rex`), or macOS `open`, and posts a macOS notification asynchronously.
3. The workbench fetches `/s/<cap>/data`, renders Diff, Spec, and/or Visual tabs, optionally uploads pin-crop PNGs to `/s/<cap>/crop` (stored in a `0700` temporary directory), and posts the decision batch to `/s/<cap>/submit` (or `/s/<cap>/cancel`).
4. `live.Run` writes exactly one compact JSON line to `stdout`, shuts down the HTTP server, and exits. Cancelled or timed-out runs delete any temporary crop directory before exiting.

## Isolation boundaries

- All Markdown, diffs, findings, and labels rendered in the shell are HTML-escaped or inserted as text nodes; unsafe link schemes (`javascript:`, `data:`) are stripped.
- HTML visual prototypes run inside `<iframe sandbox="allow-scripts">` served from a separate random `/f/<key>/` path with `frameCSP` (`connect-src 'none'`, opaque origin), isolated from the shell DOM, capability, and run token.
- Visual image/SVG assets served from `/s/<cap>/visual/<id>` carry a sandboxed CSP and are validated by extension and file signature (images) with symlinks refused.
