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

### Public endpoint discovered (no auth)
- **`GET https://tenders.go.ke/api/ocds/tenders?fy=YYYY-YYYY`** returns a public **OCDS 1.1 release package** (JSON, no auth). Confirmed live.
  - Example: `fy=2025-2026` → `200 application/json` with `releases[]` containing `ocid` (`ocds-5whusi-...`), `tender{id,title,procurementMethod,tenderPeriod{startDate,endDate},mainProcurementCategory}`, `buyer{id,name}`, `parties`, `tag`, `initiationType`.
  - Validation: missing `fy`/`ocds_id` → `422 {"message":"Either OCDS ID or Financial Year is required. ...","errors":{"ocds_id":[...],"fy":[...]}}`.
  - `ocds_id` param exists (returned 404 for a sampled id format; needs confirmation of expected format).
  - Rate-limited (HTTP 429 `{"message":"Too Many Attempts."}`) — backoff required.
- Other probed routes: `/api/ocds/tenders` (422), `/api/active-tenders` (429, real route), `/api/tender/search` (429), `/api/notices` (401), `/api/tender/public` (404 JSON) — all real JSON routes; most require auth/params/rate-limit.

### Registration constraint (important)
PPIP portal notice: **"Only public procuring entities are allowed to register on this portal. All other users who are not government procuring entities are not required to register and will have their registration request declined."**  
Therefore supplier/SME/AGPO users cannot obtain PPIP Sanctum login credentials. The MCP must rely on public endpoints (like the OCDS releases endpoint above) and/or public OCDS data dumps.

## What's in place
- `internal/syncer/ppip.go`: uses the confirmed public `GET /api/ocds/tenders?fy=YYYY-YYYY` endpoint (current + previous Kenyan FY by default; +1 more on `force`). Normalizes OCDS releases into tenders and extracts `awards[]` when present. Read-only GET with exponential backoff, polite UA, and optional auth headers (kept for future/private endpoints).
- `internal/parser/pdf.go`: pdfcpu-based STD/ITT extractor with host allowlist (`tenders.go.ke`), SSRF IP guard, 25 MB size cap, 50 page cap. Needs real PPIP PDF fixtures to validate.

## Next steps
1. Confirm `ocds_id` query format and whether `/api/ocds/tenders` returns `awards[]`/`contracts[]` blocks for awarded releases (sample a known-awarded OCID).
2. Confirm if there is a public endpoint for *active* tenders specifically (or continue deriving active = `tenderPeriod.endDate > now` from FY releases).
3. Save representative fixtures under `internal/syncer/testdata/` (OCDS release package + awarded release).
4. Add a real PDF fixture to `internal/parser/testdata/` and validate `ExtractTextFromPDF`.
5. Consider caching/throttling sync (rate limit observed).

## Related context (from research, not live-verified)
- PPIP active-tenders feed: `tenders.go.ke` unauthenticated JSON API (per Apify listings) — NOT confirmed live; auth may be required now.
- Historical awards/OCDS: `ocds-5whusi` releases (awarded values, winning suppliers, quantities, buyer spend).
- Tender documents: Standard Tender Documents (STDs) / ITTs attached as PDF/DOCX (KRA TCC, CR12, bid bond, NCA/EPRA/PPB licenses, scoring rubrics).
- Comparisons: Apify "Kenya PPIP Tenders Scraper"/"Kenya Tenders Scraper" MCP; Zabuni `kenya-tenders.zabuni-intel.com`; Fanell tenders.
