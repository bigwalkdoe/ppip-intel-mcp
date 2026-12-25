# SPEC.md — Kenya Public Procurement Tender Intelligence MCP (`ppip-intel-mcp`)

**Version:** 0.1.0  
**Status:** MVP  
**Language:** Go 1.23+  
**MCP library:** mark3labs/mcp-go  
**Distribution:** Single cross-platform binary (go install, npx via MCPB, Homebrew tap optional)

---

## 1. Overview

`ppip-intel-mcp` is a local-first Model Context Protocol (MCP) server that turns Kenya's Public Procurement Information Portal (`tenders.go.ke`) and Open Contracting Data Standard (OCDS `ocds-5whusi`) award releases into structured, verifiable supplier intelligence for AI agents (OpenCode, Claude Desktop, Cursor).

It helps Kenyan SMEs, AGPO-certified businesses, and enterprise vendors discover, qualify, price-benchmark, and draft bid checklists from official procurement data — without manually scraping tenders.go.ke or parsing tender PDFs.

---

## 2. Core Design Invariants

1. **Citation-first determinism.** Every tender, price benchmark, or supplier stat MUST carry its `tender_ref` and `ocid` (`ocds-5whusi-...`). Uncited estimates are forbidden — outputs cite the exact PPIP tender reference and OCDS release ID.
2. **Local-first resilience.** `tenders.go.ke` is rate-limited and intermittently unavailable. The server syncs active tenders and OCDS award releases into an embedded SQLite database (`modernc.org/sqlite` + FTS5) so tool calls execute in `<150ms`, offline, from a local snapshot.
3. **East Africa Time (EAT / UTC+3).** All tender closing timestamps and mandatory site-visit dates are normalized to ISO-8601 `+03:00` with explicit `hours_remaining` countdowns.
4. **Read-only upstream safety.** The server performs strictly read-only `GET` requests against public PPIP/OCDS endpoints, with exponential backoff, retries, and a polite `User-Agent`. It never mutates upstream data.
5. **No secrets.** No API keys, credentials, or `.env` files are committed or required for read-only public data.

---

## 3. Data Schema (SQLite + FTS5)

```sql
CREATE TABLE IF NOT EXISTS tenders (
    ocid TEXT PRIMARY KEY,
    tender_ref TEXT NOT NULL,
    title TEXT NOT NULL,
    procuring_entity TEXT NOT NULL,
    pe_code TEXT,
    category TEXT NOT NULL DEFAULT '',                 -- Goods, Works, Non-Consultancy, Consultancy
    procurement_method TEXT NOT NULL DEFAULT '',       -- Open Tender, RFQ, Restricted, Direct
    agpo_category TEXT NOT NULL DEFAULT 'None',        -- None, Youth, Women, PWD
    published_at TEXT,
    closing_at TEXT NOT NULL,                          -- ISO-8601 +03:00
    status TEXT NOT NULL DEFAULT 'active',             -- active, closed, awarded, cancelled
    document_urls_json TEXT NOT NULL DEFAULT '[]',     -- JSON array of PDF/DOCX URLs
    raw_ocds_json TEXT NOT NULL DEFAULT '{}',
    updated_at TEXT NOT NULL
);

CREATE VIRTUAL TABLE IF NOT EXISTS tenders_fts USING fts5(
    ocid UNINDEXED, tender_ref, title, procuring_entity, category,
    content='tenders', content_rowid='rowid'
);

CREATE TABLE IF NOT EXISTS awards (
    award_id TEXT PRIMARY KEY,
    ocid TEXT NOT NULL,
    tender_ref TEXT NOT NULL,
    title TEXT NOT NULL,
    procuring_entity TEXT NOT NULL,
    supplier_name TEXT NOT NULL,
    supplier_kra_pin TEXT,
    award_amount_kes REAL NOT NULL,
    award_date TEXT NOT NULL,
    raw_award_json TEXT NOT NULL DEFAULT '{}'
);

CREATE VIRTUAL TABLE IF NOT EXISTS awards_fts USING fts5(
    award_id UNINDEXED, title, procuring_entity, supplier_name,
    content='awards', content_rowid='rowid'
);

CREATE TABLE IF NOT EXISTS sync_meta (
    scope TEXT PRIMARY KEY,            -- 'active' | 'awards' | 'all'
    last_synced_at TEXT NOT NULL,
    records_upserted INTEGER NOT NULL DEFAULT 0,
    error TEXT
);
```

---

## 4. MCP Tool Surface

| Tool | Purpose | Key Inputs | Output |
| :--- | :--- | :--- | :--- |
| `search_active_tenders` | Filter live PPIP opportunities | `query`, `category`, `agpo_only`, `closing_within_days`, `limit` | `ocid`, `tender_ref`, `procuring_entity`, `closing_at_eat`, `hours_remaining`, `agpo_category`, `document_urls` |
| `benchmark_award_prices` | Historical OCDS award pricing | `item_query` (req), `procuring_entity`, `lookback_months` | `sample_count`, `min_kes`, `median_kes`, `max_kes`, top 10 cited awards (`ocid`, `supplier_name`, `award_amount_kes`, `award_date`) |
| `profile_procuring_entity` | Analyze a buyer's buying habits | `pe_name` (req) | Active tender count, award count, total awarded KES, top categories, top 5 repeat suppliers |
| `profile_competitor` | Track a rival supplier's wins | `supplier_name` (req) | Total wins, cumulative KES won, top PEs served, recent cited contracts |
| `get_tender_requirements` | Parse attached tender PDFs into compliance matrix | `ocid` (req) | Mandatory docs (KRA TCC, CR12, bid security %/KES), NCA/PPB/EPRA class, site visit date, evaluation weights |
| `sync_ppip_index` | Incremental background sync | `scope` (`active`\|`awards`\|`all`), `force` | Records upserted + last sync timestamp |

Every monetary figure and supplier claim returned by benchmarking or profiling tools carries an `ocid`/`tender_ref` citation.

---

## 5. Repository Layout

```
ppip-intel-mcp/
├── AGENTS.md
├── README.md
├── SECURITY.md
├── SPEC.md
├── server.json
├── glama.json
├── go.mod
├── go.sum
├── cmd/ppip-intel-mcp/main.go      # stdio MCP entrypoint + optional sync worker
├── internal/
│   ├── store/sqlite.go             # SQLite + FTS5 migrations & queries
│   ├── syncer/ppip.go              # PPIP & OCDS HTTP client + normalizer + sync worker
│   ├── parser/pdf.go               # Standard Tender Document requirement extractor
│   └── mcpserver/server.go         # Tool registrations & handlers
└── docs/
    └── api-spike.md                # Endpoint/schema findings from live PPIP probe
```

---

## 6. Configuration

The MCP server runs over stdio. Register in an MCP client (OpenCode / Claude Desktop / Cursor):

```json
{
  "mcpServers": {
    "ppip-intel": {
      "command": "ppip-intel-mcp",
      "enabled": true
    }
  }
}
```

Build: `go build -o ~/.local/bin/ppip-intel-mcp ./cmd/ppip-intel-mcp`

The local SQLite cache lives in the user cache directory (`~/.cache/ppip-intel-mcp/ppip.db`) and is populated by `sync_ppip_index` or an optional background worker.
