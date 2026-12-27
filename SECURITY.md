# Security

Lavagna is a local, single-user CLI for browser-assisted code, spec, and visual review. Its trust boundary is the invoking user account on a personal machine, not a multi-tenant service or sandbox for untrusted hostile applications.

## Trusted base

- The local user account (and administrator accounts) is the security boundary.
- The installed `lavagna` binary, its embedded workbench UI, the local browser (including Rex / `terminal-browser`), and the invoking agent are trusted parts of the workflow.
- Local HTML prototypes reviewed via `lavagna view` execute their scripts inside a sandboxed iframe without an extra confirmation prompt.

## Loopback server and request authorization

- Lavagna binds only `127.0.0.1` on an ephemeral port and serves the shell at `/s/<64-hex-cap>/`.
- Every HTTP request checks `Host` against the bound loopback address and sets `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, and `Referrer-Policy: no-referrer`.
- All state-changing endpoints (`POST /s/<cap>/submit`, `cancel`, `crop`) require an exact `Origin` match and the per-run `Lavagna-Token` header verified in constant time.

## Shell and content boundary

- **Shell UI (`workbench.html`):** strict CSP (`script-src 'self'; connect-src 'self'; form-action 'none'; frame-ancestors 'none'`). Diff code, Markdown prose, findings, and labels are strictly HTML-escaped; Markdown links allow only `http://`, `https://`, `#`, `/`, and scheme-less relative URLs.
- **Visual images & SVGs:** validated by file signature (PNG, JPEG, WebP, GIF) or `.svg` extension, bounded to 16 MiB per file, symlinks rejected, and served with a sandboxed CSP.
- **HTML prototypes:** a standalone `.html` file serves only that file; a directory target containing `index.html` loads regular files inside that directory (bounded to 64 files and 16 MiB, symlinks rejected, `node_modules` and dot-directories skipped). Prototypes render inside `<iframe sandbox="allow-scripts">` from a separate random `/f/<key>/` path with `sandbox allow-scripts; default-src 'none'; ...; connect-src 'none'; frame-ancestors 'self'`. Prototype scripts run in an opaque origin and cannot access the shell DOM, capability URL, or run token.
- **Pin crops:** `POST /s/<cap>/crop` accepts only PNG bytes (verified by `http.DetectContentType`, <= 10 MiB, max 16 crops per run), writes files with `0700`/`0600` permissions in an ephemeral temp directory, and resolves only server-issued crop IDs to host paths on submit. Unreferenced crops (e.g. from deleted pins), cancelled runs, and timed-out runs remove the unused files or temp directory.

## Accepted residual risk: WebRTC in sandboxed frames

Chrome permits WebRTC UDP/STUN traffic inside sandboxed iframes despite `connect-src 'none'`. As accepted by the maintainer on 2026-10-05, lavagna does not claim to network-isolate prototype scripts against WebRTC egress.

## macOS notification helper

`~/Applications/Lavagna.app` receives only the notification kind, the loopback `/s/<64-hex-cap>/` URL, and an optional opaque Rex destination—never diff content, specs, or comments. Notification text is fixed ("Lavagna pronta"). Clicks inside Rex invoke the install-time `lavagna rex-click` binary with validated arguments (never shell source); clicks outside Rex focus the Chrome tab or open the default browser.

## Reporting

Report security issues in the repository's [GitHub issue tracker](https://github.com/taekwondodev/lavagna/issues) without including sensitive code, screenshots, or capability URLs.
