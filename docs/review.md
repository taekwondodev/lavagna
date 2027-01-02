# Review workbench

Lavagna is invoked on demand when a browser view beats terminal scrolling: inspecting multi-file Git diffs, annotating Markdown specs/ADRs/grilling briefs, or reviewing visual/UI artifacts.

## Commands

```sh
lavagna review                         # Git diff (working tree + untracked, or branch vs base)
lavagna review main..HEAD              # Explicit Git range
lavagna review --diff docs/spec.md     # One workbench with Changes + Document tabs
lavagna spec docs/spec.md              # Markdown inline annotation
cat brief.md | lavagna spec            # Markdown from stdin
lavagna view before.png after.png      # Visual comparison canvas
lavagna view ./prototype-dir           # Sandboxed HTML prototype + viewport presets
lavagna view ./fork-1 ./fork-2         # Multi-fork visual choices in one run
lavagna bench eval.json                # Evals, ablations & benchmarks (JSON/JSONL/CSV/TSV)
lavagna bench old.txt new.txt          # Compare go test -bench outputs
lavagna review --diff ablation.jsonl   # Changes + Benchmarks tabs in one run
```

`lavagna` requires no session environment variables and no `close` command. Press `Ctrl/⌘+Enter` (or click the send button: **Approve & send**, **Request changes & send**, or **Send comments**) to send the compact JSON batch and terminate the process cleanly. Click **Cancel review** (or press `Ctrl+C` in the terminal) to emit `{"lavagna":"cancelled"}`; when notes, choices, or decisions are staged, the button first asks **Discard N notes?** (or **Discard N items?** when choices or decisions are included) and needs a second click; Esc or clicking anywhere else keeps your work. Acceptance-criterion statuses loaded with `--findings` do not count as staged work. Pass `--within 10m` when running inside a bounded shell tool timeout to emit `{"lavagna":"timeout"}` cleanly instead of being killed.

## Guided workbench

The workbench is English-only and assumes no prior knowledge:

- Passing `--title TEXT` shows that title in the topbar alongside the repository metadata as well as in the browser tab.
- A **next-step hint** above the footer always says what to do now (for example *Read the changes. Click a line to comment, or approve and send.*).
- Hovering a diff line shows a gutter `+`; hovering a Markdown block shows `+`; hovering an image shows a crosshair with *Click to pin a comment* (HTML pages need **Pin on page** turned on first; Slider mode takes no pins).
- Shortcut hints (`kbd`) sit next to their buttons and tabs on wide windows and hide below 560px and on touch screens; icon buttons (theme, help) show their shortcut in the tooltip. `?` opens the full shortcut sheet. Below 560px the overall note folds behind **Overall note**.
- The send button is the only primary button; its label follows the verdict and shows how many items will be sent. Adding a note switches the verdict to **Request changes** unless you picked one.
- Removing a note or discarding a written draft shows a 5-second **Undo** toast. Only one draft is open at a time: opening another note, on any tab, closes the current draft with the same Undo, which brings it back on its own tab. Several removals stack, and Undo restores them newest first.
- The theme follows the system `prefers-color-scheme`; `t` switches it for the current run only. Nothing is stored in the browser.

Frequent actions stay within one or two clicks: approve with no notes (1, or `Ctrl/⌘+Enter`), comment on a line (2), comment on a range (3: line, `Shift`+line, **Add note**), comment on selected spec text (2), pick a decision option (1), pin a note on an image (2), triage a finding (1), mark an acceptance criterion (2, via **Checklist**), and jump to the next critical file (1, or `n`).

## Critical-Path Guard & Checklist

- **Zero-config critical paths:** detects the Git root and flags changed files touching dependencies, security/auth, persistence/schema, or public entrypoints/contracts. Each critical file says why on its card (for example **Security · path has "auth"** or **Public API · entry point**); **Next critical file** (`n`) jumps between them and shows where you are (*· 2 of 5*). Built-in checks other than dependency manifests skip test files.
- **Optional `docs/agents/review-rules.json` `critical_paths`:** when a repository declares a `"critical_paths"` string array in `docs/agents/review-rules.json`, each matching file shows as **Critical path** followed by the matching glob. Globs skip test files (`_test.go`, `.test.`, `.spec.`, top-level `test/` or `tests/`) unless the glob itself names tests, for example `internal/live/*_test.go`. When the file is absent, built-in heuristics still run standalone.
- **Checklist (`c`):** appears in the topbar only when acceptance criteria (`--ac` or `--findings`) or unanchored findings (no diff file, or a line outside the hunks) are present. Its label counts the criteria and findings still waiting for a decision.
- **Note tags:** tag any note with **Fix** (default, omitted in JSON), **Question**, **Remove**, or **Off scope** (`"drift"`).

## Markdown specs, diagrams, and grilling

`lavagna spec` renders standard CommonMark/GFM (headings with sticky TOC, tables, nested lists, task checkboxes, GitHub alerts, syntax-highlighted fenced code blocks) with source-line mapping on every block:

- **Highlight any text** to open the floating comment bar, or hover any block and click `+`.
- **Native Mermaid SVG diagrams:** standard fenced ```` ```mermaid ```` blocks (`flowchart LR`/`TD`, `graph LR`/`TD`, `sequenceDiagram`, plus `subgraph ... end`) render offline as crisp inline SVG measured with Atkinson Hyperlegible Next, with optional `!` (critical/problem), `?` (risk), and `+` (change) markers. Short ```` ```flow ```` and ```` ```sequence ```` blocks also work. Parse errors surface an inline diagnostic banner above the code fallback.
- **Lightweight grilling decisions:** a heading followed by 2–6 `- [option-id] Label {recommended} — detail` items becomes an interactive choice card whose selection is returned under `"choices"`.

## Visual & UI canvas

`lavagna view` accepts PNG, JPEG, WebP, GIF, SVG, HTML files, or directories (a directory with `index.html` loads as one HTML bundle; a directory without `index.html` loads its HTML files, images, SVGs, and child `index.html` bundles as options):

- Switch between **Side by side**, **Single**, **Slider** (before/after wipe), and **Flip** (`Space`).
- Switch backdrops (**Checkerboard**, **Light**, **Dark**) and responsive HTML viewport presets (`Auto`, `390px`, `768px`, `1280px`).
- Click **Choose this** on a variant to return it as `"pick"`.
- Pass 2+ option directories (`lavagna view ./fork-1 ./fork-2`, or mixed via `lavagna review`) to compare independent forks in one run: a fork bar switches between boards (with `★` on chosen forks and a **Next** jump), each with its own **Choose this** returned under `"picks"`.
- Click on an image/SVG (or enable **Pin on page** for HTML frames) to drop a numbered spatial pin. Pins on images/SVGs automatically capture a cropped PNG around the clicked point and return its host path in `"crop"`.

## Benchmarks, evals, and ablations

`lavagna bench` loads `.json`, `.jsonl`, `.csv`/`.tsv`, or one or more `go test -bench` `.txt` outputs (or reads `stdin`) into a compact comparison workbench:

- **Hero bar chart** for the active metric with an optional dashed threshold line (`target` / `targetLabel`).
- **Metric rows** that can be clicked or stepped with `↑` / `↓`, each showing an inline sparkline and directional or neutral `%` delta against the selected baseline.
- **Baseline switcher** to compare any run against another without reloading.
- **Optional Cases table** with flip/failure filters to inspect per-case status changes across runs.
- **1-click decisions:** click **Approve & send** (`Ctrl/⌘+Enter`), click **Choose** on a run to return it as `"pick"`, or click `+` on a metric/case row to attach notes returned under `"bench"`.

## Keyboard shortcuts

| Key | Action |
| --- | --- |
| `j` / `k` | Next / previous diff file |
| `↑` / `↓` | Previous / next benchmark metric |
| `n` | Next critical file |
| `s` | Toggle Unified / Side by side diff |
| `f` | Toggle sidebar (file tree / contents / visual list) |
| `c` | Toggle the Checklist (criteria and findings) |
| `/` | Focus file filter |
| `Click` / `Shift+Click` | Comment on a diff line or line range |
| `t` | Toggle Light / Dark theme for this run |
| `1` / `2` / `3` / `4` | Switch Changes / Document / Visuals / Benchmarks tab |
| `Space` | Flip to the next variant in Flip mode |
| `Ctrl/⌘+Enter` | Add the open note, or send the review and exit |
| `Esc` | Close the open note, popover, or sheet |
| `?` | Show shortcut sheet |

## Output JSON

`lavagna` prints one compact JSON line to `stdout`, omitting empty fields and the default `"fix"` tag:

```json
{"lavagna":"review","verdict":"approve"}
```

With annotations, findings, ACs, grilling choices, or visual pins:

```json
{
  "lavagna": "review",
  "verdict": "changes",
  "diff": [{"path": "main.go", "side": "new", "lines": "12-15", "comment": "Keep entrypoint thin"}],
  "doc": [{"file": "docs/spec.md", "lines": "8", "quote": "persists state", "tag": "drift", "comment": "Keep one-shot"}],
  "choices": {"storage": "oneshot"},
  "visual": [{"target": "after.png", "x": 0.5, "y": 0.4, "comment": "Align button", "crop": "/tmp/lavagna-crops-.../pin-1.png"}],
  "pick": "after.png",
  "picks": {"escape-hatch": "escape-hatch/1b.html", "feedback-ui": "feedback-ui/2d.html"},
  "bench": [{"metric": "latency_ms", "comment": "Regressed on cold cache"}],
  "findings": {"F-1": {"decision": "waive", "note": "Accepted for v2"}},
  "acs": {"AC-1": "pass"}
}
```

## Rex notifications

When invoked inside [Rex](https://www.superlogical.com/rex/docs/) (`REX_SERVER` and `REX_BLOCK` present, without an explicit non-Rex `BROWSER` override), `lavagna` opens a right-hand `terminal-browser` split without stealing focus and reports `OSC 7501` program status (`state=blocked`, `kind=question`, `app=lavagna`) on that split block. Rex handles background notifications, Dock badges, tab indicators, sounds, per-tab mute, and click-to-focus natively with no duplicate notifier app. On submit, cancel, or `--within` timeout, `lavagna` closes the split automatically so the layout stays clean and the `blocked` status clears immediately. Outside Rex, `lavagna` opens the workbench directly via `$BROWSER` or macOS `open`.
