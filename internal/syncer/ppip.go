package syncer

import (
	"context"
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
			Timeout: 30 * time.Second,
			Jar:     jar,
		},
		BaseURL:   defaultBaseURL,
		UserAgent: defaultUA,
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

	switch scope {
	case "active":
		n, err := s.syncActiveTenders(ctx, force)
		result.RecordsUpserted = n
		result.Details = "active tenders"
		if err != nil {
			result.Error = err.Error()
		}
		return result, err
	case "awards":
		n, err := s.syncAwards(ctx, force)
		result.RecordsUpserted = n
		result.Details = "OCDS award releases"
		if err != nil {
			result.Error = err.Error()
		}
		return result, err
	case "all":
		na, errA := s.syncActiveTenders(ctx, force)
		nb, errB := s.syncAwards(ctx, force)
		result.RecordsUpserted = na + nb
		result.Details = "active tenders + OCDS award releases"
		if errA != nil {
			result.Error = errA.Error()
		}
		if errB != nil {
			if result.Error != "" {
				result.Error += "; " + errB.Error()
			} else {
				result.Error = errB.Error()
			}
		}
		return result, nil
	default:
		return nil, fmt.Errorf("unknown scope %q (use 'active', 'awards', or 'all')", scope)
	}
}

// syncActiveTenders fetches live tenders and upserts them. The exact endpoint
// path and response shape must be confirmed against the live PPIP API (see
// docs/api-spike.md) — placeholders are used until then.
func (s *Syncer) syncActiveTenders(ctx context.Context, force bool) (int, error) {
	// TODO(bigwalkdoe): confirm real active-tenders endpoint path from the API spike.
	// Discovered: host reachable at https://tenders.go.ke but all unauthenticated
	// /api/* routes return SPA index.html (catch-all). Real data API requires
	// Sanctum authentication. See docs/api-spike.md.
	endpoint := s.BaseURL + "/api/v1/tenders/active"
	if force {
		endpoint += "?force=1"
	}

	body, err := s.get(ctx, endpoint)
	if err != nil {
		return 0, err
	}

	tenders, err := normalizeTenders(body)
	if err != nil {
		return 0, fmt.Errorf("normalize active tenders: %w", err)
	}

	count := 0
	for _, t := range tenders {
		if s.store != nil {
			if err := s.store.UpsertTender(t); err != nil {
				return count, fmt.Errorf("upsert tender %q: %w", t.OCID, err)
			}
		}
		count++
	}
	return count, nil
}

// syncAwards fetches historical OCDS award releases and upserts them.
func (s *Syncer) syncAwards(ctx context.Context, force bool) (int, error) {
	// TODO(bigwalkdoe): confirm real OCDS award releases endpoint / dump location.
	endpoint := s.BaseURL + "/ocds/5whusi/releases?status=awarded"
	if force {
		endpoint += "&force=1"
	}

	body, err := s.get(ctx, endpoint)
	if err != nil {
		return 0, err
	}

	awards, err := normalizeAwards(body)
	if err != nil {
		return 0, fmt.Errorf("normalize awards: %w", err)
	}

	count := 0
	for _, a := range awards {
		if s.store != nil {
			if err := s.store.UpsertAward(a); err != nil {
				return count, fmt.Errorf("upsert award %q: %w", a.AwardID, err)
			}
		}
		count++
	}
	return count, nil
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
		body, readErr := io.ReadAll(resp.Body)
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

// ---------- normalization (field names to be confirmed by API spike) ----------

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
