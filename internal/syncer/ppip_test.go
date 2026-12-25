package syncer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
