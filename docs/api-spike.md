# API spike findings — ppip-intel-mcp

## Goal
Confirm the live `tenders.go.ke` active-tenders endpoint, its response schema, auth/rate limits, and the public OCDS `ocds-5whusi` award-release source, so `internal/syncer/ppip.go` can be wired to real endpoints.

## Result
**Could not be completed from this sandbox.** Reaching `https://www.tenders.go.ke/` returned a transport error (no route / blocked). The endpoint paths, response field names, pagination, rate limits, and the OCDS award-release URL therefore remain **unconfirmed**.

## What's in place (placeholders)
- `internal/syncer/ppip.go` defines `BaseURL` (default `https://tenders.go.ke`), a polite `User-Agent`, read-only `GET` with exponential backoff (1s/2s/4s/8s/30s cap), and `normalizeTenders` / `normalizeAwards` with placeholder field names (marked `TODO`). These compile but will return "endpoint not yet configured / upstream 404" until real paths are confirmed.
- `internal/parser/pdf.go` is security-scaffolded (host allowlist default `tenders.go.ke`, SSRF IP guard, 25 MB size cap, 50 page cap) with a stub `TextExtractor`. Real PDF text extraction (e.g. `pdfcpu` `ExtractContent` + content-stream parsing) needs real PPIP PDF fixtures.

## Next steps (run on a machine with network to tenders.go.ke)
1. Probe `https://tenders.go.ke/` and likely API paths (e.g. `/api/v1/tenders/active`, `/api/tenders`, OCDS release package endpoint). Record status codes, auth requirements, rate-limit headers, and a full JSON response.
2. Save representative fixtures under `internal/syncer/testdata/` (active tender + OCDS award release).
3. Update `normalizeTenders` / `normalizeAwards` field names to match the real schema.
4. Replace `endpoint` placeholders in `syncActiveTenders` / `syncAwards` with real paths.
5. Add a real PDF fixture to `internal/parser/testdata/` and wire `pdfcpu` into `TextExtractor`.
6. Re-run `go test ./...` and confirm `sync_ppip_index` upserts records.

## Related context (from research, not live-verified)
- PPIP active-tenders feed: `tenders.go.ke` (unauthenticated JSON API for open notices, closing deadlines, procuring entities, procurement methods, AGPO reservations).
- Historical awards/OCDS: `ocds-5whusi` releases (awarded values, winning suppliers, quantities, buyer spend).
- Tender documents: Standard Tender Documents (STDs) / ITTs attached as PDF/DOCX (KRA TCC, CR12, bid bond, NCA/EPRA/PPB licenses, scoring rubrics).
- Comparisons: Apify "Kenya PPIP Tenders Scraper"/"Kenya Tenders Scraper" MCP; Zabuni `kenya-tenders.zabuni-intel.com`; Fanell tenders.
