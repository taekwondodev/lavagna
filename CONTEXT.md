# Domain context

Lavagna is an opt-in, one-shot browser workbench that loads real repository artifacts directly from disk or Git and returns one compact JSON review batch to the invoking shell. [Architecture](docs/ARCHITECTURE.md) owns component responsibilities and [Review workbench](docs/review.md) owns observable behavior.

| Term | Meaning |
| --- | --- |
| **Workbench** | The single-page browser UI (Light/Dark) presenting Changes (Git diff), Document (Markdown spec), and Visuals tabs for one invocation. |
| **One-shot run** | One `lavagna review`, `lavagna spec`, or `lavagna view` invocation: serves artifacts on loopback, waits for submit, cancel, or `--within` timeout, writes one JSON line to `stdout`, and exits cleanly. |
| **Compass** | The Direction & Critical-Path Guard combining the session goal, repo-level rules, and the reason each touched file sits on a critical path. The UI labels it **Overview** (one sentence plus the goal) with a **Checklist** drawer. |
| **Project config** | Optional `.lavagna.json` at repository root declaring `direction`, `invariants`, `critical_paths` globs, and `avoid` guardrails. |
| **Checklist** | The Overview drawer holding what the reader must check: acceptance criteria, findings Changes cannot anchor inline, and project rules. |
| **Direction flag** | The strongest **Off scope** (`drift`) or **Risky** (`critical-path`) tag on any note, including the overall note, returned as `direction`. |
| **Finding** | A structured review issue loaded from `--findings` JSON (`{goal, acs, findings, consider, smell, rule_proposals}` or a JSON findings array) and anchored inline to its file and line. |
| **Decision block** | An optional `- [id] label` list (2–6 items) inside standard Markdown rendered as a clickable choice card for lightweight grilling. |
| **Spatial pin** | An annotated `(x, y)` coordinate placed on an image, SVG, or HTML visual artifact, paired with an automatic cropped PNG when placed on an image/SVG. |
| **Capability** | The 64-hex secret in the loopback URL path (`/s/<cap>/`) authorizing access to the run's HTTP endpoints. |
| **Run token** | The per-run secret header (`Lavagna-Token`) required on `POST` endpoints (`submit`, `cancel`, `crop`). |
| **Frame key** | The separate per-bundle secret (`/f/<key>/`) serving sandboxed HTML visual prototypes without exposing the shell capability or run token. |
