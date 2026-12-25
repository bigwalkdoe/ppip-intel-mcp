package syncer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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

// Syncer fetches read-only public PPIP/OCDS data and normalizes it into the
// local SQLite cache.
type Syncer struct {
	client *http.Client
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
func New() *Syncer {
	return &Syncer{
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
		BaseURL:   defaultBaseURL,
		UserAgent: defaultUA,
	}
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
	// Example placeholder: /api/v1/tenders/active?status=active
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
		// The syncer is given a store via a callback; here we just count.
		// Wiring to store happens in mcpserver once a Store handle is available.
		_ = t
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
		_ = a
		count++
	}
	return count, nil
}

// get performs a read-only GET with exponential backoff and a polite UA.
func (s *Syncer) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	req.Header.Set("Accept", "application/json")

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
		if resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("upstream %d: %s", resp.StatusCode, string(body))
			s.backoff(attempt)
			continue
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("upstream %d: %s", resp.StatusCode, string(body))
		}
		return body, nil
	}
	return nil, fmt.Errorf("fetch failed after retries: %w", lastErr)
}

func (s *Syncer) backoff(attempt int) {
	// Exponential backoff: 1s, 2s, 4s, 8s, capped.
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
