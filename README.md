# ppip-intel-mcp — Kenya Public Procurement Tender Intelligence MCP

Local-first Model Context Protocol (MCP) server that turns Kenya's Public Procurement Information Portal (`tenders.go.ke`) and Open Contracting Data Standard (OCDS `ocds-5whusi`) award releases into **structured, verifiable supplier intelligence** for AI agents (OpenCode, Claude Desktop, Cursor).

Built for Kenyan SMEs, AGPO-certified businesses, and enterprise vendors who need to discover, qualify, price-benchmark, and draft bid checklists from official procurement data — without manually scraping `tenders.go.ke` or parsing tender PDFs.

## What it does

| Tool | Purpose |
| :--- | :--- |
| `search_active_tenders` | Filter live PPIP opportunities by keyword, category, AGPO reservation, and closing deadline (EAT countdowns). |
| `benchmark_award_prices` | Historical OCDS award pricing in KES: min/median/max with top-10 cited awards (OCID + tender_ref citations). |
| `profile_procuring_entity` | Analyze a ministry/county/parastatal's buying habits: spend, top categories, repeat winners. |
| `profile_competitor` | Track a rival supplier's wins: cumulative KES, top buyers served, recent cited contracts. |
| `get_tender_requirements` | Parse an attached tender PDF into a compliance checklist (KRA TCC, CR12, bid security, NCA/PPB/EPRA class, site visit). |
| `sync_ppip_index` | Incrementally sync active tenders and/or OCDS awards into the local SQLite cache. |

## Design invariants

1. **Citation-first determinism.** Every tender, price benchmark, or supplier stat carries `tender_ref` and `ocid` (`ocds-5whusi-...`). Uncited estimates are forbidden.
2. **Local-first resilience.** Active tenders and OCDS award releases sync into an embedded SQLite database (`modernc.org/sqlite` + FTS5) so tool calls run in `<150ms` offline.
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
    "ppip-intel": { "command": "ppip-intel-mcp", "enabled": true }
  }
}
```

### Authentication (required for live sync)

PPIP (`tenders.go.ke`) is a Laravel + Sanctum SPA; the data API requires an authenticated session/token. Configure via environment variables (no secrets in code):

| Env var | Purpose |
| :--- | :--- |
| `PPIP_BEARER_TOKEN` | Bearer/personal access token (preferred if PPIP issues one) |
| `PPIP_BASIC_USER` / `PPIP_BASIC_PASS` | HTTP Basic auth (if supported) |
| `PPIP_COOKIE` | Raw browser session cookie (e.g. `laravel_session=...; XSRF-TOKEN=...`) |
| `PPIP_XSRF_TOKEN` | `X-XSRF-TOKEN` header value for Sanctum SPA session auth |
| `PPIP_BASE_URL` | Override upstream base URL (default `https://tenders.go.ke`) |
| `PPIP_INSECURE_SKIP_TLS` | Set to `1` to skip TLS verification (only for known cert issues) |

Example (bearer token):

```json
{
  "mcpServers": {
    "ppip-intel": {
      "command": "ppip-intel-mcp",
      "env": { "PPIP_BEARER_TOKEN": "your-token" }
    }
  }
}
```

Then (once the local cache is populated via `sync_ppip_index`):

- `search_active_tenders` with `"query": "solar"`, `"agpo_only": true`
- `benchmark_award_prices` with `"item_query": "laptop computers"`
- `profile_procuring_entity` with `"pe_name": "Ministry of Health"`

## Repository layout

```
ppip-intel-mcp/
├── AGENTS.md
├── README.md
├── SECURITY.md
├── SPEC.md          # authoritative technical specification
├── server.json
├── glama.json
├── go.mod / go.sum
├── cmd/ppip-intel-mcp/main.go
├── internal/
│   ├── store/sqlite.go        # SQLite + FTS5 store + queries (+ sqlite_test.go)
│   ├── syncer/ppip.go         # PPIP/OCDS HTTP client + normalizer + sync worker
│   ├── parser/pdf.go          # Tender-Document requirement extractor (security-scaffolded)
│   └── mcpserver/server.go    # 6 MCP tool registrations & handlers
└── docs/
    └── api-spike.md           # live-endpoint findings (pending confirmation)
```

## Status

**MVP / draft.** The server compiles, registers all 6 tools over stdio, and the SQLite store layer is unit-tested. Two data-shape items remain unconfirmed pending a live probe of `tenders.go.ke` (unreachable from this sandbox): the exact active-tenders endpoint/response schema and the public OCDS `ocds-5whusi` award-release source. See `docs/api-spike.md` and the `TODO`s in `internal/syncer/ppip.go` and `internal/parser/pdf.go`.

## License

See `LICENSE`.
