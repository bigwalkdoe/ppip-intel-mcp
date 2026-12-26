# Security Policy

## Scope

`ppip-intel-mcp` is a read-only MCP server. It fetches public procurement data and exposes it to local MCP clients over stdio.

## Trust boundaries

- **Read-only upstream.** The server only performs `GET` requests against public `tenders.go.ke` / OCDS endpoints. It never mutates upstream procurement data.
- **No secrets required.** No API keys, tokens, or `.env` files are required for the public OCDS sync path. Optional auth env vars are supported for authenticated endpoints but must never be committed or logged.
- **Document fetch SSRF guard.** `get_tender_requirements` fetches documents only from allowlisted hosts (default: `tenders.go.ke`) and blocks private/loopback/link-local/resolved-IP targets before fetching. Size (25 MB) and page (50) caps apply.
- **Local cache.** SQLite is stored in the user cache directory (`~/.cache/ppip-intel-mcp/ppip.db`, WAL mode). It contains public procurement metadata published by PPIP/OCDS (including supplier names as published).
- **Input handling.** User search queries are FTS-escaped before `MATCH`. OCID/tender references are treated as identifiers and returned as cited source values.

## Reporting a vulnerability

Do not open a public issue for a suspected security vulnerability.

Report privately to the maintainer via GitHub Security Advisories for this repository (preferred), or contact the maintainer directly. Include:
- affected version/commit,
- reproduction steps or proof of concept,
- impact assessment,
- any suggested mitigation.

We will acknowledge reports, validate impact, and ship a fix before public disclosure when practical.
