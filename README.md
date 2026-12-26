# ppip-intel-mcp — Kenya Public Procurement Tender Intelligence MCP

Local-first Model Context Protocol (MCP) server that turns Kenya's Public Procurement Information Portal (`tenders.go.ke`) and Open Contracting Data Standard (OCDS `ocds-5whusi`) release data into **structured, cited supplier intelligence** for AI agents (OpenCode, Claude Desktop, Cursor).

Built for Kenyan SMEs, AGPO-certified businesses, and enterprise vendors who need to discover, qualify, price-benchmark, and draft bid checklists from official procurement data — without manually scraping `tenders.go.ke` or parsing tender PDFs.

> **Access note:** PPIP portal registration is limited to public procuring entities; suppliers/SMEs do not need PPIP credentials. Sync uses the public OCDS releases endpoint (no auth required).

## What it does

| Tool | Purpose |
| :--- | :--- |
| `search_active_tenders` | Filter cached opportunities by keyword, category, AGPO reservation, and closing deadline (EAT countdowns). |
| `benchmark_award_prices` | Historical award pricing in KES: min/median/max with top cited awards (`ocid` + `tender_ref`). |
| `profile_procuring_entity` | Analyze a buyer's habits: award spend, top categories, repeat winners (cited). |
| `profile_competitor` | Track a supplier's wins: cumulative KES, top buyers served, recent cited contracts. |
| `get_tender_requirements` | Parse a tender PDF into a compliance checklist (KRA TCC, CR12, bid security, NCA/PPB/EPRA, site visit). |
| `sync_ppip_index` | Incrementally sync OCDS tenders/awards into the local SQLite cache. |

## Design invariants

1. **Citation-first determinism.** Every tender, price benchmark, or supplier stat carries `tender_ref` and `ocid` (`ocds-5whusi-...`). Uncited estimates are forbidden.
2. **Local-first resilience.** Tenders and awards sync into embedded SQLite (`modernc.org/sqlite` + FTS5) so queries run fast offline after sync.
3. **East Africa Time (EAT / UTC+3).** Closing timestamps normalized to ISO-8601 `+03:00` with `hours_remaining` countdowns.
4. **Read-only upstream safety.** Strictly read-only `GET` against public PPIP/OCDS endpoints with exponential backoff and a polite `User-Agent`.

## Quick start

```bash
git clone https://github.com/bigwalkdoe/ppip-intel-mcp.git
cd ppip-intel-mcp
go build -o ~/.local/bin/ppip-intel-mcp ./cmd/ppip-intel-mcp
```

Register in your MCP client (OpenCode / Claude Desktop / Cursor):

```json
{
  "mcpServers": {
    "ppip-intel": {
      "command": "ppip-intel-mcp"
    }
  }
}
```

Then sync and query:

1. `sync_ppip_index` — fetches public OCDS release packages (current + previous Kenyan FY by default; `force` adds one more FY). No PPIP login required.
2. `search_active_tenders` — e.g. `{"query":"solar","agpo_only":true}`
3. `benchmark_award_prices` — e.g. `{"item_query":"laptop computers"}`
4. `profile_procuring_entity` — e.g. `{"pe_name":"Ministry of Health"}`

## Configuration

| Env var | Required | Purpose |
| :--- | :---: | :--- |
| `PPIP_BASE_URL` | no | Upstream base URL (default `https://tenders.go.ke`). |
| `PPIP_INSECURE_SKIP_TLS` | no | Set to `1` to skip TLS verification (only for known upstream cert issues; logs a warning). |
| `PPIP_BEARER_TOKEN` | no | Bearer/personal access token (only if you have an authenticated PPIP API token). |
| `PPIP_BASIC_USER` / `PPIP_BASIC_PASS` | no | HTTP Basic auth (if supported). |
| `PPIP_COOKIE` | no | Raw browser session cookie (e.g. `laravel_session=...; XSRF-TOKEN=...`) for Sanctum session auth. |
| `PPIP_XSRF_TOKEN` | no | `X-XSRF-TOKEN` value for Sanctum SPA session auth (used with `PPIP_COOKIE`). |

Auth env vars are optional. The public OCDS endpoint used for sync does not require authentication. Never commit credentials.

## Tools

| Tool | Key arguments | Notes |
| :--- | :--- | :--- |
| `search_active_tenders` | `query`, `category?`, `agpo_only?`, `closing_within_days?`, `limit?` | Searches local cache (sync first). EAT countdowns. |
| `benchmark_award_prices` | `item_query`, `category?`, `months_back?` | Min/median/max KES + cited awards. |
| `profile_procuring_entity` | `pe_name` | Buyer spend, categories, repeat winners. |
| `profile_competitor` | `supplier_name` | Supplier wins, cumulative KES, top buyers. |
| `get_tender_requirements` | `ocid`, `document_url` | Fetches/parses PDF from allowlisted host; returns compliance checklist. |
| `sync_ppip_index` | `scope` (`active`/`awards`/`all`), `force?` | Public OCDS FY releases; rate-limited with backoff. |

## Repository layout

```text
ppip-intel-mcp/
├── AGENTS.md
├── README.md
├── SECURITY.md
├── LICENSE
├── SPEC.md            # technical specification
├── server.json / glama.json
├── cmd/ppip-intel-mcp/main.go
├── internal/
│   ├── store/         # SQLite + FTS5 store + queries
│   ├── syncer/        # PPIP/OCDS HTTP client + normalizer + sync
│   ├── parser/        # Tender PDF requirement extractor
│   └── mcpserver/     # MCP tool registrations & handlers
└── docs/
    └── api-spike.md   # endpoint findings / notes
```

## Development

```bash
go build ./...
go test ./...
go vet ./...
gofmt -l .   # should be empty
go build -o ~/.local/bin/ppip-intel-mcp ./cmd/ppip-intel-mcp
```

## Security

- Read-only upstream `GET` only; no mutation of procurement data.
- No secrets required or committed. Auth env vars are optional and never logged.
- PDF fetch is allowlisted (`tenders.go.ke`) with SSRF guards, 25 MB / 50-page caps.
- Local cache is public procurement metadata in `~/.cache/ppip-intel-mcp/ppip.db`.
- See `SECURITY.md`.

## Status

**MVP (working).** Builds, tests pass, and all 6 MCP tools register over stdio. Live sync works against the public OCDS endpoint (`/api/ocds/tenders?fy=YYYY-YYYY`) with no PPIP registration; local cache has been populated in a real run (tenders + awards) and search/profile tools return cited results.

Known limitations:
- `ocds_id` query format and awarded-release `awards[]` coverage need further confirmation with real awarded samples.
- "Active" is derived from `tenderPeriod.endDate` in FY releases (may not reflect every portal status edge case).
- PDF extraction is wired (pdfcpu) but not yet validated against real PPIP STD/ITT PDF fixtures.
- Upstream TLS cert may occasionally be broken; `PPIP_INSECURE_SKIP_TLS=1` is an explicit opt-in workaround.

## License

See `LICENSE`.
