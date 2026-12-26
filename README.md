# ppip-intel-mcp

Local-first Model Context Protocol (MCP) server that turns Kenya's Public Procurement Information Portal (`tenders.go.ke`) and OCDS (`ocds-5whusi`) release data into structured, cited supplier intelligence for AI agents.

[![Glama](https://img.shields.io/badge/Glama-listed-4B5563.svg)](https://glama.ai/mcp/servers/bigwalkdoe/ppip-intel-mcp) [![MCP Compatible](https://img.shields.io/badge/MCP-compatible-8A2BE2.svg)](https://modelcontextprotocol.io)

## Overview

`ppip-intel-mcp` helps Kenyan SMEs, AGPO-certified businesses, and enterprise vendors discover and qualify public tenders, benchmark historical award prices, profile procuring entities/competitors, and extract bid-compliance checklists from tender documents — without manually scraping PPIP or parsing PDFs.

Core features:
- **Citation-first results.** Tender/price/supplier outputs carry source identifiers (`ocid`, `tender_ref`).
- **Local-first cache.** Public OCDS releases sync into embedded SQLite (FTS5) for fast offline queries after sync.
- **EAT-normalized deadlines.** Closing times normalized to ISO-8601 `+03:00` with `hours_remaining`.
- **Read-only upstream access.** Public-data `GET` requests only, with backoff and a polite `User-Agent`.

MCP tools:
| Tool | Purpose |
| :--- | :--- |
| `search_active_tenders` | Filter cached opportunities by keyword, category, AGPO reservation, and closing window. |
| `benchmark_award_prices` | Historical award pricing in KES (min/median/max) with cited awards. |
| `profile_procuring_entity` | Buyer award spend, top categories, and repeat winners (cited). |
| `profile_competitor` | Supplier wins, cumulative KES, top buyers, recent cited contracts. |
| `get_tender_requirements` | Parse a tender PDF into a compliance checklist (TCC, CR12, bid security, etc.). |
| `sync_ppip_index` | Incrementally sync public OCDS tenders/awards into the local SQLite cache. |

> **Access note:** PPIP portal registration is limited to public procuring entities; suppliers/SMEs do not need PPIP credentials. Sync uses the public OCDS releases endpoint (no auth required).

## Built With

- Go 1.26 (`cmd/ppip-intel-mcp`, `internal/*`)
- [mark3labs/mcp-go](https://github.com/mark3labs/mcp-go) (MCP stdio server)
- SQLite + FTS5 via `modernc.org/sqlite` (local cache)
- `github.com/pdfcpu/pdfcpu` (tender PDF text extraction)

## Getting Started

Follow these steps to build and run the server locally.

### Prerequisites

- Go 1.26+ (see `go.mod`)
- An MCP client that supports stdio servers (OpenCode, Claude Desktop, Cursor)

### Installation

1. Clone the repository:
```bash
git clone https://github.com/bigwalkdoe/ppip-intel-mcp.git
cd ppip-intel-mcp
```
2. Build the binary:
```bash
go build -o ~/.local/bin/ppip-intel-mcp ./cmd/ppip-intel-mcp
```
3. (Optional) Configure environment variables. No secrets are required for public sync.

| Env var | Required | Purpose |
| :--- | :---: | :--- |
| `PPIP_BASE_URL` | no | Upstream base URL (default `https://tenders.go.ke`). |
| `PPIP_INSECURE_SKIP_TLS` | no | Set to `1` only for known upstream cert issues (logs a warning). |
| `PPIP_BEARER_TOKEN` | no | Optional bearer token for authenticated endpoints. |
| `PPIP_BASIC_USER` / `PPIP_BASIC_PASS` | no | Optional HTTP Basic auth. |
| `PPIP_COOKIE` | no | Optional raw session cookie for Sanctum session auth. |
| `PPIP_XSRF_TOKEN` | no | Optional `X-XSRF-TOKEN` for Sanctum session auth. |

4. Run/register the MCP server (stdio):
```json
{
  "mcpServers": {
    "ppip-intel": {
      "command": "ppip-intel-mcp"
    }
  }
}
```

## Usage

Sync public data, then query the local cache:

```text
# 1) Sync (public OCDS FY releases; no PPIP login required)
tool: sync_ppip_index
args: {"scope":"all","force":false}

# 2) Search active tenders
tool: search_active_tenders
args: {"query":"solar","agpo_only":true,"limit":10}

# 3) Benchmark award prices
tool: benchmark_award_prices
args: {"item_query":"laptop computers","months_back":24}

# 4) Profile a procuring entity
tool: profile_procuring_entity
args: {"pe_name":"Ministry of Health"}
```

Notes:
- `sync_ppip_index` fetches current + previous Kenyan FY by default (`force` adds one more FY). The endpoint is rate-limited; the syncer backs off and delays politely.
- `get_tender_requirements` fetches a PDF only from allowlisted hosts (`tenders.go.ke`) with SSRF/size/page guards.
- Local cache path: `~/.cache/ppip-intel-mcp/ppip.db`.

## Project Structure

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

## Development & Testing

```bash
go build ./...
go test ./...
go vet ./...
gofmt -l .   # should be empty
go build -o ~/.local/bin/ppip-intel-mcp ./cmd/ppip-intel-mcp
```

Status/known limitations (public-safe):
- MVP working: all 6 tools register over stdio; live public OCDS sync and cited search/profile queries verified.
- `ocds_id` format and awarded-release `awards[]` coverage need further confirmation with real awarded samples.
- "Active" is derived from `tenderPeriod.endDate` in FY releases (may miss portal edge cases).
- PDF extraction is wired (pdfcpu) but not yet validated against real PPIP STD/ITT PDF fixtures.

## Contributing

`bigwalkdoe` is the sole maintainer. For changes:
1. Read `AGENTS.md` and `SECURITY.md`.
2. Make the smallest focused change and add/update tests for behavior changes.
3. Run build/test/vet/format checks before opening a PR or pushing.

## License

Proprietary. See `LICENSE` for details.
