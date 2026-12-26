package syncer

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"

	"github.com/bigwalkdoe/ppip-intel-mcp/internal/store"
)

// SyncResult is the outcome of a sync_ppip_index run.
type SyncResult struct {
	Scope           string `json:"scope"`
	LastSyncedAt    string `json:"last_synced_at"`
	RecordsUpserted int    `json:"records_upserted"`
	Error           string `json:"error,omitempty"`
	Details         string `json:"details,omitempty"`
}

// Auth configures authentication for upstream PPIP requests.
type Auth struct {
	// BasicUsername/BasicPassword for HTTP Basic auth.
	BasicUsername string
	BasicPassword string
	// BearerToken for token-based auth.
	BearerToken string
	// CookieJar for session-based auth (e.g. Laravel Sanctum session cookie).
	// If nil, a new in-memory jar is created when WithCookieAuth is used.
	CookieJar http.CookieJar
	// CookieHeader is a raw Cookie header value (e.g. "laravel_session=...; XSRF-TOKEN=...").
	// Use for browser-session auth when you don't want to manage a cookie jar.
	CookieHeader string
	// XSRFToken is the X-XSRF-TOKEN header value for Sanctum SPA session auth.
	XSRFToken string
}

// Option configures a Syncer.
type Option func(*Syncer)

// WithBaseURL overrides the upstream base URL (default https://tenders.go.ke).
func WithBaseURL(baseURL string) Option {
	return func(s *Syncer) { s.BaseURL = baseURL }
}

// WithInsecureSkipTLS disables TLS certificate verification (use only when
// the upstream has a known cert issue; prefer fixing trust instead).
func WithInsecureSkipTLS() Option {
	return func(s *Syncer) {
		if t, ok := s.client.Transport.(*http.Transport); ok {
			t = t.Clone()
			if t.TLSClientConfig == nil {
				t.TLSClientConfig = &tls.Config{}
			}
			t.TLSClientConfig.InsecureSkipVerify = true
			s.client.Transport = t
			return
		}
		s.client.Transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // explicit opt-in
		}
	}
}

// WithStore wires the syncer to a local SQLite store so fetched records are
// upserted during Sync. Without a store, records are counted but not persisted.
func WithStore(st *store.Store) Option {
	return func(s *Syncer) { s.store = st }
}

// WithBasicAuth sets HTTP Basic auth credentials.
func WithBasicAuth(username, password string) Option {
	return func(s *Syncer) {
		if s.auth == nil {
			s.auth = &Auth{}
		}
		s.auth.BasicUsername = username
		s.auth.BasicPassword = password
	}
}

// WithBearerToken sets a bearer token for token-based auth.
func WithBearerToken(token string) Option {
	return func(s *Syncer) {
		if s.auth == nil {
			s.auth = &Auth{}
		}
		s.auth.BearerToken = token
	}
}

// WithCookieAuth enables session-based auth with a cookie jar.
func WithCookieAuth(jar http.CookieJar) Option {
	return func(s *Syncer) {
		if s.auth == nil {
			s.auth = &Auth{}
		}
		s.auth.CookieJar = jar
	}
}

// WithCookieHeader sets a raw Cookie header for session-based auth.
func WithCookieHeader(cookie string) Option {
	return func(s *Syncer) {
		if s.auth == nil {
			s.auth = &Auth{}
		}
		s.auth.CookieHeader = cookie
	}
}

// WithXSRFToken sets the X-XSRF-TOKEN header for Sanctum SPA session auth.
func WithXSRFToken(token string) Option {
	return func(s *Syncer) {
		if s.auth == nil {
			s.auth = &Auth{}
		}
		s.auth.XSRFToken = token
	}
}

// Syncer fetches read-only PPIP/OCDS data and normalizes it into the local
// SQLite cache. All upstream access is read-only GET with exponential
// backoff and a polite User-Agent. Authentication (Basic, bearer, or session
// cookie) is optional and only used when configured via With* options.
type Syncer struct {
	client *http.Client
	auth   *Auth
	store  *store.Store
	// BaseURL is the PPIP/OCDS upstream host. Override for tests or mirrors.
	BaseURL string
	// UserAgent identifies this server to upstream.
	UserAgent string
	// fyDelay is a polite pause between financial-year requests (rate limit).
	fyDelay time.Duration
}

const (
	defaultBaseURL = "https://tenders.go.ke"
	defaultUA      = "ppip-intel-mcp/0.1.0 (+https://github.com/bigwalkdoe/ppip-intel-mcp)"
)

// New creates a Syncer with a polite HTTP client (read-only GETs, backoff).
func New(opts ...Option) *Syncer {
	jar, _ := cookiejar.New(nil)
	s := &Syncer{
		client: &http.Client{
			Timeout: 90 * time.Second, // FY OCDS packages can be large
			Jar:     jar,
		},
		BaseURL:   defaultBaseURL,
		UserAgent: defaultUA,
		fyDelay:   2 * time.Second,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Sync incrementally syncs the requested scope into the local cache.
func (s *Syncer) Sync(ctx context.Context, scope string, force bool) (*SyncResult, error) {
	result := &SyncResult{
		Scope:        scope,
		LastSyncedAt: time.Now().UTC().Format(time.RFC3339),
	}

	var err error
	switch scope {
	case "active":
		n, _, e := s.syncOCDS(ctx, force, true, false)
		result.RecordsUpserted = n
		result.Details = "active tenders (OCDS FY releases)"
		err = e
	case "awards":
		_, n, e := s.syncOCDS(ctx, force, false, true)
		result.RecordsUpserted = n
		result.Details = "OCDS award releases"
		err = e
	case "all":
		nt, na, e := s.syncOCDS(ctx, force, true, true)
		result.RecordsUpserted = nt + na
		result.Details = "active tenders + OCDS award releases"
		err = e
	default:
		return nil, fmt.Errorf("unknown scope %q (use 'active', 'awards', or 'all')", scope)
	}

	if err != nil {
		result.Error = err.Error()
	}
	if s.store != nil {
		_ = s.store.RecordSync(scope, result.LastSyncedAt, result.RecordsUpserted, result.Error)
	}
	return result, err
}

// syncOCDS fetches public OCDS release packages per Kenyan FY and upserts
// tenders and/or awards. Source: GET /api/ocds/tenders?fy=YYYY-YYYY (public,
// no auth, rate-limited). Fetches each FY once even when both scopes requested.
func (s *Syncer) syncOCDS(ctx context.Context, force, wantTenders, wantAwards bool) (tendersCount, awardsCount int, err error) {
	fys := financialYearsToSync(time.Now(), force)
	var lastErr error
	for i, fy := range fys {
		if i > 0 && s.fyDelay > 0 {
			// Polite delay between FY requests (endpoint is rate-limited).
			time.Sleep(s.fyDelay)
		}
		endpoint := fmt.Sprintf("%s/api/ocds/tenders?fy=%s", s.BaseURL, fy)
		body, err := s.get(ctx, endpoint)
		if err != nil {
			lastErr = err
			continue
		}
		releases, err := parseOCDSReleasePackage(body)
		if err != nil {
			lastErr = fmt.Errorf("parse ocds releases (fy=%s): %w", fy, err)
			continue
		}
		for _, rel := range releases {
			if wantTenders {
				if t, ok := tenderFromRelease(rel); ok {
					// Status logic: cross-check tender.status (if present in the release)
					// and the OCDS tag, then fall back to tenderPeriod.endDate vs now.
					// Cancelled/unsuccessful/terminated releases are never "active";
					// awarded (contract/award-tagged) releases are closed.
					tenderMap, _ := rel["tender"].(map[string]interface{})
					status := ""
					if tenderMap != nil {
						status = strings.ToLower(strOr(tenderMap, "status"))
					}
					cancelled := status == "cancelled" || status == "unsuccessful" || status == "withdrawn" || status == "terminated"
					awarded := false
					if tags, ok := rel["tag"].([]interface{}); ok {
						for _, tg := range tags {
							if ts, ok := tg.(string); ok && (ts == "contract" || ts == "award") {
								awarded = true
							}
						}
					}
					if cancelled {
						t.Status = "cancelled"
					} else if awarded {
						t.Status = "closed"
					} else if t.ClosingAtEAT != "" {
						if closing, err := time.Parse(time.RFC3339, t.ClosingAtEAT); err == nil {
							if closing.Before(time.Now()) {
								t.Status = "closed"
							} else {
								t.Status = "active"
							}
						} else {
							t.Status = "active"
						}
					} else {
						t.Status = "active"
					}
					if s.store != nil {
						if err := s.store.UpsertTender(t); err != nil {
							return tendersCount, awardsCount, fmt.Errorf("upsert tender %q: %w", t.OCID, err)
						}
					}
					tendersCount++
				}
			}
			if wantAwards {
				for _, a := range awardsFromRelease(rel) {
					if s.store != nil {
						if err := s.store.UpsertAward(a); err != nil {
							return tendersCount, awardsCount, fmt.Errorf("upsert award %q: %w", a.AwardID, err)
						}
					}
					awardsCount++
				}
			}
		}
	}
	if tendersCount == 0 && awardsCount == 0 && lastErr != nil {
		return 0, 0, lastErr
	}
	return tendersCount, awardsCount, nil
}

// get performs a read-only GET with exponential backoff, a polite UA, and
// optional authentication. Returns a descriptive error for non-JSON (e.g.
// SPA index.html), 401, or 429 responses.
func (s *Syncer) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	req.Header.Set("Accept", "application/json")

	// Apply authentication if configured.
	if s.auth != nil {
		if s.auth.BasicUsername != "" || s.auth.BasicPassword != "" {
			req.SetBasicAuth(s.auth.BasicUsername, s.auth.BasicPassword)
		}
		if s.auth.BearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+s.auth.BearerToken)
		}
		if s.auth.CookieHeader != "" {
			req.Header.Set("Cookie", s.auth.CookieHeader)
		}
		if s.auth.XSRFToken != "" {
			req.Header.Set("X-XSRF-TOKEN", s.auth.XSRFToken)
		}
	}

	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		resp, err := s.client.Do(req)
		if err != nil {
			lastErr = err
			s.backoff(attempt)
			continue
		}
		// Cap at 256MB to avoid OOM on unexpectedly large responses.
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			s.backoff(attempt)
			continue
		}

		// Detect non-JSON responses (e.g. SPA index.html catch-all).
		if !isJSON(resp) {
			lastErr = fmt.Errorf("upstream %d returned non-JSON (content-type %q); "+
				"endpoint may require authentication or not exist: %.200s",
				resp.StatusCode, resp.Header.Get("Content-Type"), truncate(body))
			if resp.StatusCode == http.StatusTooManyRequests {
				s.backoff(attempt)
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("upstream %d: %s", resp.StatusCode, truncate(body))
			s.backoff(attempt)
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, fmt.Errorf("upstream 401 unauthorized: authentication required for %s; "+
				"configure PPIP credentials via Syncer WithBasicAuth/WithBearerToken/WithCookieAuth", url)
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			lastErr = fmt.Errorf("upstream 429 rate limited: %s", truncate(body))
			s.backoff(attempt)
			continue
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("upstream %d: %s", resp.StatusCode, truncate(body))
		}
		return body, nil
	}
	return nil, fmt.Errorf("fetch failed after retries: %w", lastErr)
}

// isJSON reports whether the response is likely JSON based on Content-Type.
func isJSON(resp *http.Response) bool {
	ct := resp.Header.Get("Content-Type")
	ct = strings.ToLower(ct)
	ct = strings.Split(ct, ";")[0]
	ct = strings.TrimSpace(ct)
	return ct == "application/json" || ct == "text/json" || strings.HasSuffix(ct, "+json")
}

// truncate returns the first n bytes of b as a string for error messages.
func truncate(b []byte) string {
	if len(b) > 200 {
		return string(b[:200]) + "..."
	}
	return string(b)
}

func (s *Syncer) backoff(attempt int) {
	// Exponential backoff: 1s, 2s, 4s, 8s, capped at 30s.
	delay := time.Duration(1<<uint(attempt)) * time.Second
	if delay > 30*time.Second {
		delay = 30 * time.Second
	}
	time.Sleep(delay)
}

// ---------- OCDS (public endpoint) ----------

// financialYearsToSync returns Kenyan financial years (July-June) to fetch.
// Default: current FY + previous FY. Force adds one more previous FY.
func financialYearsToSync(now time.Time, force bool) []string {
	y := now.Year()
	m := now.Month()
	// Kenyan FY starts July. If month >= July, current FY is y-(y+1); else (y-1)-y.
	start := y
	if m < time.July {
		start = y - 1
	}
	fys := []string{fmt.Sprintf("%d-%d", start, start+1), fmt.Sprintf("%d-%d", start-1, start)}
	if force {
		fys = append(fys, fmt.Sprintf("%d-%d", start-2, start-1))
	}
	return fys
}

// parseOCDSReleasePackage parses an OCDS release package and returns raw releases.
func parseOCDSReleasePackage(body []byte) ([]map[string]interface{}, error) {
	var pkg struct {
		Releases []map[string]interface{} `json:"releases"`
	}
	if err := json.Unmarshal(body, &pkg); err != nil {
		return nil, err
	}
	if pkg.Releases == nil {
		// Some endpoints may return a bare array.
		var arr []map[string]interface{}
		if err := json.Unmarshal(body, &arr); err == nil {
			return arr, nil
		}
	}
	return pkg.Releases, nil
}

// tenderFromRelease maps an OCDS release (real PPIP schema) to a store.Tender.
func tenderFromRelease(rel map[string]interface{}) (store.Tender, bool) {
	ocid := strOr(rel, "ocid")
	if ocid == "" {
		return store.Tender{}, false
	}
	tender, _ := rel["tender"].(map[string]interface{})
	buyer, _ := rel["buyer"].(map[string]interface{})

	title := strOr(tender, "title")
	if title == "" {
		title = strOr(rel, "title")
	}
	buyerName := strOr(buyer, "name")
	if buyerName == "" {
		buyerName = strOr(rel, "procuring_entity", "buyerName")
	}

	// Tender period
	var startDate, endDate string
	if tp, ok := tender["tenderPeriod"].(map[string]interface{}); ok {
		startDate = strOr(tp, "startDate")
		endDate = strOr(tp, "endDate")
	}

	// Procurement method / category
	method := strOr(tender, "procurementMethod")
	category := strOr(tender, "mainProcurementCategory", "category")
	agpo := strOr(tender, "agpoCategory", "agpo_category")
	if agpo == "" {
		agpo = "None"
	}

	// Documents/attachments
	var docURLs []string
	if docs, ok := tender["documents"].([]interface{}); ok {
		for _, d := range docs {
			if dm, ok := d.(map[string]interface{}); ok {
				if u := strOr(dm, "url"); u != "" {
					docURLs = append(docURLs, u)
				}
			}
		}
	}
	if len(docURLs) == 0 {
		docURLs = urlList(rel)
	}

	t := store.Tender{
		OCID:              ocid,
		TenderRef:         strOr(tender, "id"),
		Title:             title,
		ProcuringEntity:   buyerName,
		PECode:            strOr(buyer, "id"),
		Category:          category,
		ProcurementMethod: method,
		AGPOCategory:      agpo,
		PublishedAt:       normalizeEAT(startDate),
		ClosingAtEAT:      normalizeEAT(endDate),
		Status:            "active",
		DocumentURLs:      docURLs,
	}
	if t.TenderRef == "" {
		t.TenderRef = ocid
	}
	if t.Title == "" {
		t.Title = ocid
	}
	return t, true
}

// awardsFromRelease extracts award records from an OCDS release.
func awardsFromRelease(rel map[string]interface{}) []store.AwardRecord {
	ocid := strOr(rel, "ocid")
	tender, _ := rel["tender"].(map[string]interface{})
	buyer, _ := rel["buyer"].(map[string]interface{})
	title := strOr(tender, "title")
	if title == "" {
		title = strOr(rel, "title")
	}
	buyerName := strOr(buyer, "name")
	tenderRef := strOr(tender, "id")
	if tenderRef == "" {
		tenderRef = ocid
	}

	// Index contracts by awardID so we can fall back to contracts[].value when
	// the award itself carries a zero/missing amount (Kenyan PPIP OCDS often
	// splits award notices from contract signatures).
	contractByAward := map[string]map[string]interface{}{}
	if rawContracts, ok := rel["contracts"].([]interface{}); ok {
		for _, c := range rawContracts {
			if cm, ok := c.(map[string]interface{}); ok {
				if aid := strOr(cm, "awardID", "award_id"); aid != "" {
					contractByAward[aid] = cm
				}
			}
		}
	}

	rawAwards, _ := rel["awards"].([]interface{})
	out := make([]store.AwardRecord, 0, len(rawAwards))
	for _, a := range rawAwards {
		am, ok := a.(map[string]interface{})
		if !ok {
			continue
		}
		ar := store.AwardRecord{
			AwardID:         strOr(am, "id"),
			OCID:            ocid,
			TenderRef:       tenderRef,
			Title:           title,
			ProcuringEntity: buyerName,
			AwardDate:       normalizeEAT(strOr(am, "date")),
		}
		// Value: contracts[].value -> awards[].value -> tender.value (fallback chain).
		awardAmt := 0.0
		if v, ok := am["value"].(map[string]interface{}); ok {
			awardAmt = numOr(v, "amount")
		} else {
			awardAmt = numOr(am, "value", "amount", "award_amount_kes")
		}
		if awardAmt == 0 {
			if cm, ok := contractByAward[ar.AwardID]; ok {
				if v, ok := cm["value"].(map[string]interface{}); ok {
					awardAmt = numOr(v, "amount")
				} else {
					awardAmt = numOr(cm, "value", "amount", "award_amount_kes")
				}
			}
		}
		if awardAmt == 0 {
			// Last resort: tender.value (rare in PPIP data).
			if tv, ok := tender["value"].(map[string]interface{}); ok {
				awardAmt = numOr(tv, "amount")
			}
		}
		ar.AwardAmountKES = awardAmt
		// Suppliers
		if sups, ok := am["suppliers"].([]interface{}); ok && len(sups) > 0 {
			if sm, ok := sups[0].(map[string]interface{}); ok {
				ar.SupplierName = strOr(sm, "name")
				ar.SupplierKRAPIN = strOr(sm, "id")
			}
		}
		if ar.SupplierName == "" {
			ar.SupplierName = strOr(am, "supplier_name", "supplier")
		}
		if ar.AwardID == "" {
			ar.AwardID = ocid + "-award-" + fmt.Sprintf("%d", len(out)+1)
		}
		if ar.OCID != "" {
			out = append(out, ar)
		}
	}
	return out
}

// normalizeEAT parses common date/time formats and returns ISO-8601 in EAT (+03:00).
func normalizeEAT(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Try common formats.
	formats := []string{
		time.RFC3339,
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, f := range formats {
		if t, err := time.Parse(f, s); err == nil {
			if t.Year() < 2000 {
				return ""
			}
			eat := time.FixedZone("EAT", 3*60*60)
			return t.In(eat).Format(time.RFC3339)
		}
		// Try parsing as local-in-EAT for naive timestamps.
		if f == "2006-01-02 15:04:05" || f == "2006-01-02" {
			eat := time.FixedZone("EAT", 3*60*60)
			if t, err := time.ParseInLocation(f, s, eat); err == nil {
				if t.Year() < 2000 {
					return ""
				}
				return t.Format(time.RFC3339)
			}
		}
	}
	// Return as-is if unparseable (better than dropping).
	return s
}

// ---------- normalization (legacy/defensive) ----------

// normalizeTenders parses a PPIP active-tenders JSON response into store.Tender
// records. Field names below are placeholders and MUST be confirmed against the
// live response schema.
func normalizeTenders(body []byte) ([]store.Tender, error) {
	var raw struct {
		Tenders []map[string]interface{} `json:"tenders"`
		Data    []map[string]interface{} `json:"data"`
		Items   []map[string]interface{} `json:"items"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	list := raw.Tenders
	if len(list) == 0 {
		list = raw.Data
	}
	if len(list) == 0 {
		list = raw.Items
	}

	out := make([]store.Tender, 0, len(list))
	for _, item := range list {
		t := store.Tender{
			OCID:              strOr(item, "ocid", "id"),
			TenderRef:         strOr(item, "tender_ref", "tenderNumber", "reference"),
			Title:             strOr(item, "title", "name", "subject"),
			ProcuringEntity:   strOr(item, "procuring_entity", "buyer", "procuringEntity"),
			Category:          strOr(item, "category"),
			ProcurementMethod: strOr(item, "procurement_method", "method"),
			AGPOCategory:      strOr(item, "agpo_category", "agpo"),
			PublishedAt:       strOr(item, "published_at", "publishedDate"),
			ClosingAtEAT:      strOr(item, "closing_at", "closingDate", "deadline"),
			Status:            strOr(item, "status", "active"),
		}
		if t.Status == "" {
			t.Status = "active"
		}
		t.DocumentURLs = urlList(item)
		out = append(out, t)
	}
	return out, nil
}

// normalizeAwards parses OCDS award releases into store.AwardRecord records.
func normalizeAwards(body []byte) ([]store.AwardRecord, error) {
	var raw struct {
		Awards []map[string]interface{} `json:"awards"`
		Data   []map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	list := raw.Awards
	if len(list) == 0 {
		list = raw.Data
	}

	out := make([]store.AwardRecord, 0, len(list))
	for _, item := range list {
		out = append(out, store.AwardRecord{
			AwardID:         strOr(item, "award_id", "id"),
			OCID:            strOr(item, "ocid"),
			TenderRef:       strOr(item, "tender_ref", "tenderNumber"),
			Title:           strOr(item, "title"),
			ProcuringEntity: strOr(item, "procuring_entity", "buyer"),
			SupplierName:    strOr(item, "supplier_name", "supplier"),
			SupplierKRAPIN:  strOr(item, "supplier_kra_pin", "kra_pin"),
			AwardAmountKES:  numOr(item, "award_amount_kes", "value", "amount"),
			AwardDate:       strOr(item, "award_date", "date"),
		})
	}
	return out, nil
}

// strOr returns the first present string field among the candidates.
func strOr(item map[string]interface{}, candidates ...string) string {
	for _, c := range candidates {
		if v, ok := item[c]; ok {
			switch tv := v.(type) {
			case string:
				if tv != "" {
					return tv
				}
			case float64:
				return fmt.Sprintf("%g", tv)
			}
		}
	}
	return ""
}

// numOr returns the first numeric field among candidates as float64.
func numOr(item map[string]interface{}, candidates ...string) float64 {
	for _, c := range candidates {
		if v, ok := item[c]; ok {
			switch tv := v.(type) {
			case float64:
				return tv
			case string:
				var f float64
				if _, err := fmt.Sscanf(tv, "%f", &f); err == nil {
					return f
				}
			}
		}
	}
	return 0
}

// urlList extracts document URLs from common JSON shapes.
func urlList(item map[string]interface{}) []string {
	urls := []string{}
	stack := []interface{}{}
	for _, c := range []string{"document_urls", "documents", "attachments", "files"} {
		if v, ok := item[c]; ok {
			stack = append(stack, v)
		}
	}
	for len(stack) > 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch tv := v.(type) {
		case string:
			if tv != "" && (strings.HasPrefix(tv, "http://") || strings.HasPrefix(tv, "https://")) {
				urls = append(urls, tv)
			}
		case []interface{}:
			for _, x := range tv {
				stack = append(stack, x)
			}
		}
	}
	return urls
}
