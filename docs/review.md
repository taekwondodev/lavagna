# Review workbench

Lavagna is invoked on demand when a browser view beats terminal scrolling: inspecting multi-file Git diffs, annotating Markdown specs/ADRs/grilling briefs, or reviewing visual/UI artifacts.

## Commands

```sh
lavagna review                         # Git diff (working tree + untracked, or branch vs base)
lavagna review main..HEAD              # Explicit Git range
lavagna review --diff docs/spec.md     # Unified tabs: Diff + Spec
lavagna spec docs/spec.md              # Markdown inline annotation
cat brief.md | lavagna spec            # Markdown from stdin
lavagna view before.png after.png      # Visual comparison canvas
lavagna view ./prototype-dir           # Sandboxed HTML prototype + viewport presets
```

`lavagna` requires no session environment variables and no `close` command. Press `Ctrl+Enter` (or click **Invia all’agente**) to send the compact JSON batch and terminate the process cleanly. Press **Annulla** (or `Ctrl+C` in the terminal) to emit `{"lavagna":"cancelled"}`. Pass `--within 10m` when running inside a bounded shell tool timeout to emit `{"lavagna":"timeout"}` cleanly instead of being killed.

## Direction & Critical-Path Guard

The top **Compass** bar helps prevent session-to-session direction drift and accidental critical-path regressions:

- **Zero-config:** detects the Git root, scans standard docs (`CONTEXT.md`, `ARCHITECTURE.md`, `docs/ARCHITECTURE.md`, `AGENTS.md`, `README.md`), computes module blast radius, highlights changes touching dependencies, security/auth, persistence/schema, or public entrypoints/contracts, and renders an automatic SVG **Impact & Critical-Path map** inside the Compass drawer at zero LLM token cost.
- **Optional `.lavagna.json` at repo root:**

```json
{
  "direction": "Keep lavagna lean, zero-dep, and one-shot",
  "invariants": ["Zero external Go dependencies", "Loopback-only trust boundary"],
  "critical_paths": ["main.go", "internal/live/**", "SECURITY.md"],
  "avoid": ["Do not re-introduce multi-round state or custom DSLs"]
}
```

- **1-click route flag:** mark the run `In rotta`, `Drift`, or `Critical path`, and tag any inline comment with `Fix`, `Drift`, `Critical Path`, `Domanda`, or `Rimuovi`.

## Markdown specs, diagrams, and grilling

`lavagna spec` renders standard CommonMark/GFM (headings with sticky TOC, tables, nested lists, task checkboxes, GitHub alerts, syntax-highlighted fenced code blocks) with source-line mapping on every block:

- **Highlight any text** to open the floating comment bar, or hover any block and click `+`.
- **Native Mermaid SVG diagrams:** standard fenced ```` ```mermaid ```` blocks (`flowchart LR`/`TD`, `graph LR`/`TD`, `sequenceDiagram`, plus `subgraph ... end`) render offline as crisp inline SVG measured with Atkinson Hyperlegible Next, with optional `!` (critical/problem), `?` (risk), and `+` (change) markers. Short ```` ```flow ```` and ```` ```sequence ```` blocks also work. Parse errors surface an inline diagnostic banner above the code fallback.
- **Lightweight grilling decisions:** a heading followed by 2–6 `- [option-id] Label {recommended} — detail` items becomes an interactive choice card whose selection is returned under `"choices"`.

## Visual & UI canvas

`lavagna view` accepts PNG, JPEG, WebP, GIF, SVG, HTML files, or directories (with `index.html` or image sets):

- Switch between **Fianco a fianco**, **Singola**, **Slider** (before/after wipe), and **Alterna** (`Space`).
- Switch backdrops (**Scacchiera**, **Chiaro**, **Scuro**) and responsive HTML viewport presets (`Auto`, `390px`, `768px`, `1280px`).
- Click on an image/SVG (or enable **Posiziona pin su HTML** for HTML frames) to drop a numbered spatial pin. Pins on images/SVGs automatically capture a cropped PNG around the clicked point and return its host path in `"crop"`.

## Keyboard shortcuts

| Key | Action |
| --- | --- |
| `j` / `k` | Next / previous diff file |
| `s` | Toggle Unified / Side-by-side diff |
| `f` | Toggle sidebar (file tree / TOC / visual list) |
| `c` | Toggle Compass details (invariants, ACs, findings) |
| `/` | Focus file filter |
| `Click` / `Shift+Click` | Comment on a diff line or line range |
| `t` | Toggle Light / Dark theme |
| `1` / `2` / `3` | Switch Diff / Spec / Visual tab |
| `Space` | Flip variant in Visual Toggle mode |
| `Ctrl+Enter` | Submit review and exit |
| `?` | Show shortcut sheet |

## Output JSON

`lavagna` prints one compact JSON line to `stdout`, omitting empty fields and default tags (`"fix"`, `"on-track"`):

```json
{"lavagna":"review","verdict":"approve"}
```

With annotations, findings, ACs, grilling choices, or visual pins:

```json
{
  "lavagna": "review",
  "verdict": "changes",
  "direction": "critical-path",
  "diff": [{"path": "main.go", "side": "new", "lines": "12-15", "tag": "critical-path", "comment": "Keep entrypoint thin"}],
  "doc": [{"file": "docs/spec.md", "lines": "8", "quote": "persists state", "tag": "drift", "comment": "Keep one-shot"}],
  "choices": {"storage": "oneshot"},
  "visual": [{"target": "after.png", "x": 0.5, "y": 0.4, "comment": "Align button", "crop": "/tmp/lavagna-crops-.../pin-1.png"}],
  "pick": "after.png",
  "findings": {"F-1": {"decision": "waive", "note": "Accepted for v2"}},
  "acs": {"AC-1": "pass"}
}
```

## Rex notifications

When invoked inside [Rex](https://www.superlogical.com/rex/docs/) (`REX_SERVER` and `REX_BLOCK` present, without an explicit non-Rex `BROWSER` override), `lavagna` opens a right-hand `terminal-browser` split without stealing focus and reports `OSC 7501` program status (`state=blocked`, `kind=question`, `app=lavagna`) on that split block. Rex handles background notifications, Dock badges, tab indicators, sounds, per-tab mute, and click-to-focus natively with no duplicate notifier app. On submit, cancel, or `--within` timeout, `lavagna` closes the split automatically so the layout stays clean and the `blocked` status clears immediately. Outside Rex, `lavagna` opens the workbench directly via `$BROWSER` or macOS `open`.
