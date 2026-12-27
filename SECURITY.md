# Security Policy

## Supported Versions

Security fixes apply to the latest revision on `main`.

## Scope

Lavagna is a local, single-user CLI bound to `127.0.0.1`. Its trust boundary is the invoking user account and local browser, not a multi-tenant host or network sandbox. Local HTML prototypes reviewed with `lavagna view` execute inside a sandboxed iframe; browser-level WebRTC egress is a known, out-of-scope limit.

## Reporting a Vulnerability

Do not report security vulnerabilities in public GitHub issues.

Use GitHub's private vulnerability reporting for [`taekwondodev/lavagna`](https://github.com/taekwondodev/lavagna/security/advisories/new) and include:

- A short description of the issue and its impact
- Steps to reproduce or a minimal proof of concept
- The commit SHA or build tested

Please avoid including secrets, personal files, or sensitive screenshots in reports.
