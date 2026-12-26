# Changelog

## v0.1.1 - 2026-12-26

- Relicense project as Apache-2.0 (community/open-source) for MCP directory compatibility.
- README/metadata updates for Glama listing.

## v0.1.0 - 2026-12-26

- Initial MVP release of `ppip-intel-mcp`.
- MCP stdio server with 6 tools: `search_active_tenders`, `benchmark_award_prices`, `profile_procuring_entity`, `profile_competitor`, `get_tender_requirements`, `sync_ppip_index`.
- Public OCDS sync (`/api/ocds/tenders?fy=YYYY-YYYY`, no PPIP registration required) into local SQLite + FTS5 cache.
- Citation-first outputs (`ocid`, `tender_ref`), EAT deadline normalization, and read-only upstream access with backoff.
- PDF tender requirement extraction (pdfcpu) with allowlist/SSRF/size/page guards.
- Optional auth env vars and opt-in TLS-skip workaround for known upstream cert issues.
