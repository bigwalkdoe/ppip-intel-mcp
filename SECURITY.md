# SECURITY — ppip-intel-mcp

## Trust boundaries
- **Read-only upstream.** The server only performs `GET` against public `tenders.go.ke` / OCDS endpoints. It never mutates upstream procurement data and never sends credentials.
- **No secrets.** No API keys, tokens, or `.env` files are required or committed. Do not add secrets to this repo.
- **Document fetch SSRF guard.** `get_tender_requirements` only fetches PDF/DOCX from hosts on an allowlist (default: `tenders.go.ke`) and blocks private/loopback/link-local/resolved IP ranges before fetching. Size (25 MB) and page (50) caps apply.
- **Local cache.** SQLite lives in the user cache directory (`~/.cache/ppip-intel-mcp/ppip.db`), WAL mode, single writer. It contains only public procurement metadata — no personal data beyond supplier names that PPIP itself publishes.
- **Input sanitation.** User search queries are FTS-escaped before `MATCH`; tender/OCID values are echoed back exactly as sourced from upstream (deterministic citations).

## Reporting
If you find a security issue, do not open a public issue. Contact the maintainer directly or use the repository's security advisory process. See `SECURITY.md` in sibling repos (e.g. `flashport-mcp`) for the disclosure convention used in this workspace.
