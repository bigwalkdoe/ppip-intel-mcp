package syncer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bigwalkdoe/ppip-intel-mcp/internal/store"
)

func TestIsJSON(t *testing.T) {
	cases := []struct {
		ct   string
		want bool
	}{
		{"application/json", true},
		{"application/json; charset=utf-8", true},
		{"text/json", true},
		{"application/vnd.api+json", true},
		{"text/html", false},
		{"text/html; charset=utf-8", false},
		{"", false},
		{"text/plain", false},
	}
	for _, c := range cases {
		resp := &http.Response{Header: http.Header{"Content-Type": []string{c.ct}}}
		if got := isJSON(resp); got != c.want {
			t.Errorf("isJSON(%q)=%v want %v", c.ct, got, c.want)
		}
	}
}

func TestTruncate(t *testing.T) {
	short := []byte("hello")
	if got := truncate(short); got != "hello" {
		t.Errorf("truncate(short)=%q want %q", got, "hello")
	}
	long := strings.Repeat("x", 500)
	got := truncate([]byte(long))
	if len(got) != 203 {
		t.Errorf("truncate(long) len=%d want 203", len(got))
	}
	if !strings.HasSuffix(got, "...") {
		t.Errorf("truncate(long) should end with ...: %q", got)
	}
}

func TestStrOr(t *testing.T) {
	item := map[string]interface{}{
		"name":  "Alpha Ltd",
		"code":  "A1",
		"count": float64(5),
	}
	if got := strOr(item, "missing", "name"); got != "Alpha Ltd" {
		t.Errorf("strOr(name)=%q want Alpha Ltd", got)
	}
	if got := strOr(item, "missing"); got != "" {
		t.Errorf("strOr(missing)=%q want empty", got)
	}
	if got := strOr(item, "count"); got != "5" {
		t.Errorf("strOr(count)=%q want 5", got)
	}
}

func TestNumOr(t *testing.T) {
	item := map[string]interface{}{
		"value":   float64(42.5),
		"text":    "100.75",
		"missing": "nope",
	}
	if got := numOr(item, "nonexistent", "value"); got != 42.5 {
		t.Errorf("numOr(value)=%v want 42.5", got)
	}
	if got := numOr(item, "nonexistent", "text"); got != 100.75 {
		t.Errorf("numOr(text)=%v want 100.75", got)
	}
	if got := numOr(item, "nonexistent"); got != 0 {
		t.Errorf("numOr(nonexistent)=%v want 0", got)
	}
}

func TestURLList(t *testing.T) {
	item := map[string]interface{}{
		"document_urls": []interface{}{
			"https://tenders.go.ke/docs/a.pdf",
			"http://tenders.go.ke/docs/b.docx",
			"not-a-url",
		},
		"attachments": []interface{}{
			"https://tenders.go.ke/attachments/c.pdf",
		},
	}
	urls := urlList(item)
	if len(urls) != 3 {
		t.Fatalf("urlList len=%d want 3: %v", len(urls), urls)
	}
	expected := map[string]bool{
		"https://tenders.go.ke/docs/a.pdf":        true,
		"http://tenders.go.ke/docs/b.docx":        true,
		"https://tenders.go.ke/attachments/c.pdf": true,
	}
	for _, u := range urls {
		if !expected[u] {
			t.Errorf("urlList has unexpected url %q", u)
		}
		delete(expected, u)
	}
	if len(expected) != 0 {
		t.Errorf("urlList missing urls: %v", expected)
	}
}

func TestAuthHeaders(t *testing.T) {
	// Basic auth
	s := New(WithBasicAuth("user", "pass"))
	req, _ := http.NewRequest(http.MethodGet, "https://tenders.go.ke/api/tenders", nil)
	s.applyAuthForTest(req)
	user, pass, ok := req.BasicAuth()
	if !ok || user != "user" || pass != "pass" {
		t.Errorf("basic auth not applied: user=%q pass=%q ok=%v", user, pass, ok)
	}

	// Bearer token
	s2 := New(WithBearerToken("tok-123"))
	req2, _ := http.NewRequest(http.MethodGet, "https://tenders.go.ke/api/tenders", nil)
	s2.applyAuthForTest(req2)
	if got := req2.Header.Get("Authorization"); got != "Bearer tok-123" {
		t.Errorf("bearer auth=%q want Bearer tok-123", got)
	}

	// Cookie + XSRF (Sanctum session)
	s3 := New(WithCookieHeader("laravel_session=abc; XSRF-TOKEN=xyz"), WithXSRFToken("xyz"))
	req3, _ := http.NewRequest(http.MethodGet, "https://tenders.go.ke/api/tenders", nil)
	s3.applyAuthForTest(req3)
	if got := req3.Header.Get("Cookie"); got != "laravel_session=abc; XSRF-TOKEN=xyz" {
		t.Errorf("cookie header=%q", got)
	}
	if got := req3.Header.Get("X-XSRF-TOKEN"); got != "xyz" {
		t.Errorf("xsrf header=%q", got)
	}
}

// applyAuthForTest exposes auth application for testing (mirrors get()).
func (s *Syncer) applyAuthForTest(req *http.Request) {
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
}

func TestSyncerRejectsNonJSON(t *testing.T) {
	// HTML response (SPA catch-all) should produce a clear non-JSON error.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(200)
		w.Write([]byte("<!DOCTYPE html><html></html>"))
	}))
	defer srv.Close()

	s := New(BaseURLOverride(srv.URL))
	_, err := s.get(context.Background(), srv.URL+"/api/tenders")
	if err == nil {
		t.Fatal("expected non-JSON error, got nil")
	}
	if !strings.Contains(err.Error(), "non-JSON") {
		t.Errorf("expected non-JSON error, got: %v", err)
	}
}

func TestSyncerUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(401)
		w.Write([]byte(`{"message":"Unauthenticated."}`))
	}))
	defer srv.Close()

	s := New(BaseURLOverride(srv.URL))
	_, err := s.get(context.Background(), srv.URL+"/api/tenders")
	if err == nil {
		t.Fatal("expected 401 error, got nil")
	}
	if !strings.Contains(err.Error(), "401 unauthorized") {
		t.Errorf("expected 401 unauthorized error, got: %v", err)
	}
}

// BaseURLOverride is a test-only option to override BaseURL.
func BaseURLOverride(u string) Option {
	return func(s *Syncer) { s.BaseURL = u }
}

func TestSyncActiveTendersUpserts(t *testing.T) {
	st := storeTestStore(t)

	tenderJSON := `{"tenders":[{"ocid":"ocds-5whusi-t1","tender_ref":"REF-T1","title":"Solar panels supply","procuring_entity":"Ministry of Energy","category":"Goods","procurement_method":"Open Tender","agpo_category":"None","published_at":"2026-01-01T00:00:00+03:00","closing_at":"2026-12-31T23:59:59+03:00","status":"active","document_urls":["https://tenders.go.ke/docs/t1.pdf"]}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(tenderJSON))
	}))
	defer srv.Close()

	s := New(WithStore(st), BaseURLOverride(srv.URL))
	result, err := s.Sync(context.Background(), "active", false)
	if err != nil {
		t.Fatalf("Sync active: %v", err)
	}
	if result.RecordsUpserted != 1 {
		t.Fatalf("expected 1 upserted, got %d", result.RecordsUpserted)
	}

	// Verify the tender is in the store.
	found, err := st.SearchActiveTenders(context.Background(), "solar", "", false, 0, 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(found) != 1 || found[0].OCID != "ocds-5whusi-t1" || found[0].Title != "Solar panels supply" {
		t.Fatalf("tender not upserted correctly: %+v", found)
	}
}

func TestSyncAwardsUpserts(t *testing.T) {
	st := storeTestStore(t)

	awardsJSON := `{"awards":[{"award_id":"aw-1","ocid":"ocds-5whusi-t1","tender_ref":"REF-T1","title":"Solar panels supply","procuring_entity":"Ministry of Energy","supplier_name":"Acme Ltd","supplier_kra_pin":"P000000001","award_amount_kes":500000,"award_date":"2026-01-15"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(awardsJSON))
	}))
	defer srv.Close()

	s := New(WithStore(st), BaseURLOverride(srv.URL))
	result, err := s.Sync(context.Background(), "awards", false)
	if err != nil {
		t.Fatalf("Sync awards: %v", err)
	}
	if result.RecordsUpserted != 1 {
		t.Fatalf("expected 1 upserted, got %d", result.RecordsUpserted)
	}

	// Verify the award is in the store via benchmark.
	bench, err := st.BenchmarkAwards(context.Background(), "solar", "", 24)
	if err != nil {
		t.Fatalf("benchmark: %v", err)
	}
	if bench.SampleCount != 1 || bench.CitedAwards[0].OCID != "ocds-5whusi-t1" {
		t.Fatalf("award not upserted correctly: %+v", bench.CitedAwards)
	}
}

func storeTestStore(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir + "/test.db")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return st
}
