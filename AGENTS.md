# Agent Instructions — ppip-intel-mcp

## Purpose
`ppip-intel-mcp` — a local-first Model Context Protocol (MCP) server for Kenya Public Procurement (PPIP) tender intelligence. Turns `tenders.go.ke` and OCDS award releases into structured, cited supplier intelligence (discover, qualify, price-benchmark, bid-checklist) for AI agents.

## Architecture
Top-level layout:
- `SPEC.md` — full technical specification (authoritative design)
- `server.json`, `glama.json` — MCP server manifests
- `cmd/ppip-intel-mcp/main.go` — stdio MCP entrypoint (+ optional sync worker)
- `internal/store/sqlite.go` — SQLite + FTS5 migrations, upserts, queries
- `internal/syncer/ppip.go` — read-only PPIP/OCDS HTTP client + normalizer + sync worker
- `internal/parser/pdf.go` — Standard Tender Document requirement extractor (pdfcpu-based text extraction, host allowlist, SSRF guard, size/page caps)
- `internal/mcpserver/server.go` — all 6 MCP tool registrations & handlers

## Common commands
- `go build ./...`
- `go test ./...`
- `gofmt -l .` (must be empty)
- `go vet ./...`
- Build binary: `go build -o ~/.local/bin/ppip-intel-mcp ./cmd/ppip-intel-mcp`

## Conventions
- Follow the surrounding style, naming, and error-handling patterns (see `flashport-mcp`).
- Citation-first: every tender/price/supplier output carries `ocid` + `tender_ref`.
- Keep changes minimal, focused, reviewable; add tests for behavior changes.
- Commit atomically with a clear message; never mix unrelated concerns.
- Never commit secrets, credentials, `.env`, or private keys.

## Before changing
1. Read `SPEC.md` and the relevant `internal/` package.
2. Identify the smallest change that solves the problem.
3. Run `go build ./...`, `go test ./...`, `go vet ./...`, `gofmt -l .`.
4. Report what changed, what was verified, and any residual risk.

## Open items (data-shape TODOs)
- **Public endpoint confirmed (no auth):** `GET https://tenders.go.ke/api/ocds/tenders?fy=YYYY-YYYY` returns an OCDS 1.1 release package (JSON). Syncer now uses this (current + previous Kenyan FY; `force` adds one more). Rate-limited (429) — backoff is implemented.
- **Registration constraint:** PPIP portal states only public procuring entities may register; suppliers/SMEs cannot get PPIP login credentials. Rely on public endpoints/data.
- **Still to confirm:** `ocds_id` query format; whether awarded releases include `awards[]`/supplier/value blocks via this endpoint; best public source for “active tenders right now” (currently derived from `tenderPeriod.endDate` in FY releases).
- PDF text extraction is wired via `pdfcpu`; no real PPIP PDF fixtures are available yet to validate extraction against.