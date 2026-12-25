# API spike findings — ppip-intel-mcp

## Goal
Confirm the live `tenders.go.ke` active-tenders endpoint, its response schema, auth/rate limits, and the public OCDS `ocds-5whusi` award-release source, so `internal/syncer/ppip.go` can be wired to real endpoints.

## Result: host reachable, but data API requires Sanctum authentication

### Reachability
- `https://tenders.go.ke` is reachable (HTTP 200).
- `https://www.tenders.go.ke` fails SSL cert verification (cert doesn't match `www`); use the bare host.
- SPA homepage loads two JS chunks: `build/assets/app-4ed993c7.js` (1 byte, placeholder) and `build/assets/app-d80fa3ce.js` (589 KB, main Vue app).
- `robots.txt`: `Disallow:` (nothing disallowed — crawling permitted).

### Platform
- **Laravel + Sanctum** backend. Evidence: `sanctum/csrf-cookie`, `api/getuser` returns `{"message":"Unauthenticated."}` (HTTP 401 JSON), `post /api/logout`.
- API routes live under `/api/` on the same origin; no separate API subdomain found.
- `/api/tender` returned HTTP 429 → it IS a real (rate-limited) API endpoint.
- Probed `/api/tenders`, `/api/publishedtenders`, `/api/ocds/releases`, `/api/awards`, `/api/tenders/active` — all return the SPA index.html (HTTP 200 HTML), i.e. SPA catch-all, NOT registered API routes. No JSON body.
- `/api/getuser` → 401 `{"message":"Unauthenticated."}` (real JSON API, auth required).
- `/sanctum/csrf-cookie` → 204 (session can be established if credentials are available).

### Frontend routes (SPA, not API)
Confirmed client-side routes from `app-d80fa3ce.js`: `/publishedtenders`, `/ocds`, `/awardcriteria`, `/awardstatus`, `/contracts`, `/admincontractawards`, `/directprocurementreturns`, `/agporeturns`, `/procurementmethods`, `/publishedprocurementplans`, `/createtender`, `/dailytenderuploads`, etc. These are UI routes; data is fetched via authenticated XHR.

### What remains unauthenticated
No unauthenticated public tender/award/OCDS JSON endpoint was discovered from the sandbox. The syncer cannot fetch live data without valid Sanctum credentials (session + CSRF token).

## What's in place (placeholders)
- `internal/syncer/ppip.go`: `BaseURL` default `https://tenders.go.ke`, polite `User-Agent`, read-only `GET` with exponential backoff (1s/2s/4s/8s/30s cap), `normalizeTenders` / `normalizeAwards` with placeholder field names (marked `TODO`). Compiles, but `Sync()` will get SPA HTML or 401/429 until real endpoints + auth are configured.
- `internal/parser/pdf.go`: pdfcpu-based STD/ITT extractor with host allowlist (`tenders.go.ke`), SSRF IP guard, 25 MB size cap, 50 page cap. Needs real PPIP PDF fixtures to validate.

## Next steps (run on a machine with network + PPIP credentials)
1. Obtain Sanctum credentials (session cookie + CSRF token / bearer token) for a PPIP account with tender-read access.
2. Confirm real API routes for active tenders and OCDS award releases (e.g. probe `/api/tenders*` variants with the session cookie and `Accept: application/json`; inspect network calls from the logged-in SPA).
3. Save representative fixtures under `internal/syncer/testdata/` (active tender + OCDS award release).
4. Update `normalizeTenders` / `normalizeAwards` field names to match the real schema; replace `endpoint` placeholders in `syncActiveTenders` / `syncAwards`.
5. Add auth support to `syncer.Syncer` (cookie jar / bearer token) if required.
6. Add a real PDF fixture to `internal/parser/testdata/` and validate `ExtractTextFromPDF`.
7. Re-run `go test ./...` and confirm `sync_ppip_index` upserts records.

## Related context (from research, not live-verified)
- PPIP active-tenders feed: `tenders.go.ke` unauthenticated JSON API (per Apify listings) — NOT confirmed live; auth may be required now.
- Historical awards/OCDS: `ocds-5whusi` releases (awarded values, winning suppliers, quantities, buyer spend).
- Tender documents: Standard Tender Documents (STDs) / ITTs attached as PDF/DOCX (KRA TCC, CR12, bid bond, NCA/EPRA/PPB licenses, scoring rubrics).
- Comparisons: Apify "Kenya PPIP Tenders Scraper"/"Kenya Tenders Scraper" MCP; Zabuni `kenya-tenders.zabuni-intel.com`; Fanell tenders.
