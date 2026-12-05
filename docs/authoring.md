# Authoring questions

Write question content in `round.md`, then use [Browser rounds](rounds.md) to present it and continue the phase. `lavagna round --help` gives a minimal example; `lavagna round --help grammar` is the complete syntax reference. Read [Security](../SECURITY.md) before including sensitive excerpts or scripted prototypes.

## Author questions

A level-1 title starts a question and requires an id. Several questions can be sent in one call. A title with no body plans a question; a later call supplies its complete contents with the same id.

```markdown
# What should happen if a session crashes? {id="crash"}
A short lead explaining the problem.

## Capire
The save truncates the file before writing a replacement.

::: excerpt internal/store/store.go:40-46 45!1
`os.WriteFile` truncates before writing.
:::

## Confrontare
Compare the alternatives and their tradeoffs.

## Decidere
- [atomic] Write a temporary file, then rename {recommended}
  The file is always old or new; one fsync per save.
  => The old file stays intact until rename.
- [journal] Append records and recover the last valid record

A few lines, and the format does not change.

# What should be retained? {id="retention" after="crash"}
```

Use stable ids so later calls can address the same question. `after` names known questions without cycles. A complete question needs `## Decidere` with 2–6 options; Capire and Confrontare are optional and precede it. A free-text answer is always available without authored syntax. Use `{recommended}` on at most one option and an indented `=> consequence` for its effect; a paragraph after the options explains the recommendation. The option id `now` is reserved for diagram states.

The shell displays the title, lead and Decidere as 03, as text with `` `code` `` and `**bold**`. Capire and Confrontare become 01 and 02 in the content frame. Empty chapters are hidden; a question with neither has no frame.

02 starts with one Anteprima chip per option and the effect line of the variant shown. A chip preview takes precedence over the selected option, then the recommended option is the fallback. A free-text answer shows the recommended variant with a note that the agent draws it next turn. Previewing does not change the answer.

## Include code excerpts

`::: excerpt path:start-end 45!1` includes repository lines and marks line 45 as a problem with badge 1. Separate multiple marks with spaces and close the block with `:::`. Paths resolve from the working directory's Git root; the excerpt must be a regular file within that root.

Excerpts use a dark background and lexical syntax colouring selected by extension or filename. [`highlight.go`](../internal/round/highlight.go) owns the supported language list; other files remain uncoloured. Colouring starts at the excerpt's first line, so a range beginning inside a block comment or multi-line string is coloured as code. Include enough context to avoid misleading highlighting.

## Include prototypes

A raw HTML block starts with a line beginning with a tag and runs until the first blank line, rendering inside `.raw > .raw-stage`. Give a screen its native width: a block wider than the column is fitted and shows its width and scale. Below 85 % it offers Espandi. [Page controls](rounds.md#answer-on-the-page) describes expansion and narrow layouts.

For directory input, each question owns resources under `DIR/<id>/`; there are no shared root resources. References use `<id>/file`. Only that question's `.js` and `.css` run in its frame. Switching questions destroys the frame, so prototype-local state starts over on return; the shell retains the answer.

Scripts and CSS can follow the choice through the frame's `<html>` attributes:

| Attribute | Value |
| --- | --- |
| `data-option` | Selected option id; absent when none |
| `data-free` | `true` when a free-text answer exists |
| `data-variant` | Option currently shown in 02 |

`document` receives `lavagna:option` with `detail: {option, free, variant}` on load and each change. Use that API rather than reading the shell. The [frame boundary](../SECURITY.md#shell-and-content-boundary) defines what is exposed and the risk of exposing an unsent choice.

## Draw diagrams

Use `::: sequence TITLE`, `::: flow TITLE` or `::: bars TITLE` in Capire or Confrontare, closed by `:::`. Lavagna generates static SVG with the page font, wrapping, layout and legend automatically. See `lavagna round --help grammar` for syntax examples, variant tags (`[now a]`, `[-a]`), markers (`!n`, `?n`, `+n`) and limits.

In Capire, a diagram renders `now` in 01; a diagram with variant tags also repeats in 02 for the active variant (creating 02 if needed). In Confrontare, a diagram appears only in 02. When no option is `{recommended}`, 02 falls back to `now` until an option is previewed or chosen.

## Input limits and errors

Exact size bounds, unsupported Markdown constructs (fenced code blocks, blockquotes, `---`, `*`/`+`/`1)` lists, nested lists, 4-space indents, `####` headings, `{ref}`, `data-ref`), and directory resource rules live in `lavagna round --help grammar`.

Invalid input is reported with source line numbers before the page changes. Fix the errors and retry. The [continued-call guide](rounds.md#continue-a-phase) explains replacement, replies, settling and recaps without resending unchanged questions.
