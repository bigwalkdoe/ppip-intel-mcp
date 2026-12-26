<div align="center">

# `ppip-intel-mcp`

**Kenya public procurement (PPIP/OCDS) tender intelligence for AI agents**

[![CI](https://github.com/bigwalkdoe/ppip-intel-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/bigwalkdoe/ppip-intel-mcp/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/License-Apache--2.0-blue.svg)](LICENSE)
[![Built With Go](https://img.shields.io/badge/built_with-Go-00ADD8.svg)](https://go.dev)
[![MCP Compatible](https://img.shields.io/badge/MCP-compatible-8A2BE2.svg)](https://modelcontextprotocol.io)
[![Glama](https://img.shields.io/badge/Glama-listed-4B5563.svg)](https://glama.ai/mcp/servers/bigwalkdoe/ppip-intel-mcp)

Stop scraping `tenders.go.ke` by hand.<br/>
`ppip-intel-mcp` syncs public PPIP/OCDS releases into a local SQLite cache and gives agents cited tender search, award-price benchmarks, buyer/competitor profiles, and bid-compliance checklists.

[Why ppip-intel-mcp?](#why-ppip-intel-mcp) • [Quickstart](#quickstart) • [MCP Setup](#mcp-setup) • [Tools](#tools) • [Configuration](#configuration) • [Safety](#safety)

</div>

MCP Registry: `mcp-name: io.github.bigwalkdoe/ppip-intel-mcp`

---

## Why `ppip-intel-mcp`?

Kenyan procurement data is public but fragmented across portals, OCDS releases, and tender PDFs. `ppip-intel-mcp` makes it usable for agents without guessing:

- **Citation-first.** Every tender/price/supplier result carries source identifiers (`ocid`, `tender_ref`); uncited estimates are not returned.
- **Local-first.** Public OCDS releases sync into embedded SQLite + FTS5, so search/profile/benchmark queries run fast offline after sync.
- **EAT-normalized.** Closing times are normalized to ISO-8601 `+03:00` with `hours_remaining` countdowns.
- **Read-only.** Upstream access is `GET`-only with exponential backoff and a polite `User-Agent`.
- **No PPIP registration required.** PPIP portal registration is limited to public procuring entities; suppliers/SMEs can use the public OCDS sync path without credentials.

## Quickstart

```bash
# build
go build -o ppip-intel-mcp ./cmd/ppip-intel-mcp

# run (stdio MCP server)
./ppip-intel-mcp
```

Verify locally:

```bash
go build ./...
go test ./...
go vet ./...
gofmt -l .
```

## MCP Setup

Add `ppip-intel-mcp` as a stdio MCP server in your client (OpenCode / Claude Desktop / Cursor):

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

```text
# 1) Sync public OCDS releases (no PPIP login required)
tool: sync_ppip_index
args: {"scope":"all","force":false}

# 2) Search cached opportunities
tool: search_active_tenders
args: {"query":"solar","agpo_only":true,"limit":10}

# 3) Benchmark historical award prices
tool: benchmark_award_prices
args: {"item_query":"laptop computers","months_back":24}
```

## Tools

| Tool | Purpose | Key arguments |
| :--- | :--- | :--- |
| `search_active_tenders` | Filter cached opportunities by keyword/category/AGPO/closing window | `query`, `category?`, `agpo_only?`, `closing_within_days?`, `limit?` |
| `benchmark_award_prices` | Historical award pricing in KES (min/median/max) with cited awards | `item_query`, `category?`, `months_back?` |
| `profile_procuring_entity` | Buyer award spend, top categories, repeat winners | `pe_name` |
| `profile_competitor` | Supplier wins, cumulative KES, top buyers, recent contracts | `supplier_name` |
| `get_tender_requirements` | Parse a tender PDF into a compliance checklist | `ocid`, `document_url` |
| `sync_ppip_index` | Sync public OCDS tenders/awards into local SQLite cache | `scope` (`active`/`awards`/`all`), `force?` |

## Configuration

| Env var | Required | Purpose |
| :--- | :---: | :--- |
| `PPIP_BASE_URL` | no | Upstream base URL (default `https://tenders.go.ke`). |
| `PPIP_INSECURE_SKIP_TLS` | no | Set to `1` only for known upstream cert issues (logs a warning). |
| `PPIP_BEARER_TOKEN` | no | Optional bearer token for authenticated endpoints. |
| `PPIP_BASIC_USER` / `PPIP_BASIC_PASS` | no | Optional HTTP Basic auth. |
| `PPIP_COOKIE` | no | Optional raw session cookie for Sanctum session auth. |
| `PPIP_XSRF_TOKEN` | no | Optional `X-XSRF-TOKEN` for Sanctum session auth. |

No credentials are required for the public OCDS sync path. Never commit secrets.

## How it works

- `sync_ppip_index` fetches public OCDS release packages from `GET /api/ocds/tenders?fy=YYYY-YYYY` (current + previous Kenyan financial year by default; `force` adds one more FY). The endpoint is rate-limited; the syncer applies exponential backoff and polite delays.
- Releases are normalized into SQLite (`~/.cache/ppip-intel-mcp/ppip.db`) with FTS5 indexes for tender/award search.
- "Active"/"closed"/"cancelled" is derived from `tenderPeriod.endDate` (EAT-normalized) plus the OCDS `tag` (contract/award -> closed) and `tender.status` when present. Award records extract `awards[].suppliers[]`; monetary value falls back `contracts[].value -> awards[].value -> tender.value`.
- `get_tender_requirements` downloads/parses tender PDFs from allowlisted hosts (`tenders.go.ke`) with SSRF, size (25 MB), and page (50) guards.

## Safety

- Read-only upstream `GET` only; no mutation of procurement data.
- No secrets required or committed; optional auth env vars are never logged.
- PDF/document fetch is host-allowlisted and blocks private/loopback/link-local/resolved-IP targets.
- Local cache contains public procurement metadata published by PPIP/OCDS.
- See [SECURITY.md](SECURITY.md) for reporting.

## Project structure

```text
ppip-intel-mcp/
├── AGENTS.md
├── README.md
├── SECURITY.md
├── LICENSE
├── SPEC.md
├── server.json / glama.json
├── cmd/ppip-intel-mcp/main.go
├── internal/
│   ├── store/        # SQLite + FTS5 store + queries
│   ├── syncer/       # PPIP/OCDS HTTP client + normalizer + sync
│   ├── parser/       # Tender PDF requirement extractor
│   └── mcpserver/    # MCP tool registrations & handlers
└── docs/
    └── api-spike.md
```

## Development

```bash
go build ./...
go test ./...
go vet ./...
gofmt -l .
```

## Status

**MVP (working).** All 6 tools register over stdio. Live public OCDS sync and cited search/profile queries verified against the local cache.

Known limitations:
- Awarded-release mapping confirmed against live OCDS (FY 2024-2025, 42,147 releases): `awards[].value.amount` and `contracts[].value.amount` agree; syncer now falls back `contracts[].value -> awards[].value -> tender.value` so zero-value rows are avoided. 232 awards lack `suppliers[]` (winner not in release) and are stored with an empty supplier name.
- "Active" is derived from FY release end dates plus the OCDS `tag` (contract/award -> closed) and `tender.status` when present; cancelled/unsuccessful/withdrawn/terminated releases are marked cancelled. Framework agreements legitimately report `amount: 0`.
- `ocds_id` single-release lookup is not reliably available on the upstream endpoint; sync relies on FY-based release packages (which works and is the supported path).
- PDF extraction uses pdfcpu content-stream parsing and is validated against synthetic golden fixtures (Goods/Works/Consultancy). Real PPRA STD/ITT PDFs may use subset/embedded fonts or scanned images that yield empty/noisy text; image-only PDFs are reported as warnings, not failures.
- Upstream TLS cert may occasionally be broken (expired cert observed 2026-12-26); `PPIP_INSECURE_SKIP_TLS=1` is an explicit opt-in workaround.

## License

Apache-2.0. See [LICENSE](LICENSE).
