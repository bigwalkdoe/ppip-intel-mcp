package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func tempStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return st
}

func mustTender(t *testing.T, st *Store, ocid, title, entity, category, agpo, closing string) Tender {
	t.Helper()
	tm := Tender{
		OCID:              ocid,
		TenderRef:         "REF-" + ocid,
		Title:             title,
		ProcuringEntity:   entity,
		Category:          category,
		ProcurementMethod: "Open Tender",
		AGPOCategory:      agpo,
		PublishedAt:       "2026-01-01T00:00:00+03:00",
		ClosingAtEAT:      closing,
		Status:            "active",
		DocumentURLs:      []string{"https://tenders.go.ke/docs/" + ocid + ".pdf"},
		RawOCDSJSON:       `{"ocid":"` + ocid + `"}`,
	}
	if err := st.UpsertTender(tm); err != nil {
		t.Fatalf("upsert tender: %v", err)
	}
	return tm
}

func TestSearchActiveTenders(t *testing.T) {
	st := tempStore(t)
	ctx := context.Background()

	far := time.Now().AddDate(0, 0, 30).UTC().Format(time.RFC3339)
	near := time.Now().AddDate(0, 0, 2).UTC().Format(time.RFC3339)
	mustTender(t, st, "ocid-1", "Solar panels supply", "Ministry of Energy", "Goods", "None", far)
	mustTender(t, st, "ocid-2", "Pharmaceuticals", "Ministry of Health", "Goods", "Women", near)
	mustTender(t, st, "ocid-3", "Road works", "KeNHA", "Works", "Youth", far)

	// All active
	all, err := st.SearchActiveTenders(ctx, "", "", false, 0, 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 active tenders, got %d", len(all))
	}

	// Query filter
	q, err := st.SearchActiveTenders(ctx, "solar", "", false, 0, 10)
	if err != nil {
		t.Fatalf("search query: %v", err)
	}
	if len(q) != 1 || q[0].Title != "Solar panels supply" {
		t.Fatalf("query filter failed: %+v", q)
	}

	// AGPO filter
	a, err := st.SearchActiveTenders(ctx, "", "", true, 0, 10)
	if err != nil {
		t.Fatalf("search agpo: %v", err)
	}
	if len(a) != 2 {
		t.Fatalf("expected 2 AGPO tenders, got %d", len(a))
	}

	// Category filter
	c, err := st.SearchActiveTenders(ctx, "", "Works", false, 0, 10)
	if err != nil {
		t.Fatalf("search category: %v", err)
	}
	if len(c) != 1 || c[0].ProcuringEntity != "KeNHA" {
		t.Fatalf("category filter failed: %+v", c)
	}

	// HoursRemaining populated (a non-negative float).
	if all[0].HoursRemaining < 0 {
		t.Fatalf("negative hours_remaining: %v", all[0].HoursRemaining)
	}
}

func TestBenchmarkAwards(t *testing.T) {
	st := tempStore(t)
	ctx := context.Background()

	upsert := func(a AwardRecord) {
		if err := st.UpsertAward(a); err != nil {
			t.Fatalf("upsert award: %v", err)
		}
	}
	upsert(AwardRecord{AwardID: "aw1", OCID: "ocid-1", TenderRef: "REF-1", Title: "Laptop computers", ProcuringEntity: "Ministry of Education", SupplierName: "Acme Ltd", AwardAmountKES: 100000, AwardDate: "2025-01-01"})
	upsert(AwardRecord{AwardID: "aw2", OCID: "ocid-2", TenderRef: "REF-2", Title: "Laptop computers", ProcuringEntity: "Ministry of Education", SupplierName: "Beta Ltd", AwardAmountKES: 300000, AwardDate: "2025-02-01"})
	upsert(AwardRecord{AwardID: "aw3", OCID: "ocid-3", TenderRef: "REF-3", Title: "Laptop computers", ProcuringEntity: "Ministry of Health", SupplierName: "Acme Ltd", AwardAmountKES: 200000, AwardDate: "2025-03-01"})

	b, err := st.BenchmarkAwards(ctx, "laptop", "", 24)
	if err != nil {
		t.Fatalf("benchmark: %v", err)
	}
	if b.SampleCount != 3 {
		t.Fatalf("expected 3 samples, got %d", b.SampleCount)
	}
	if b.MinKES != 100000 || b.MaxKES != 300000 {
		t.Fatalf("min/max wrong: %v %v", b.MinKES, b.MaxKES)
	}
	if b.MedianKES != 200000 {
		t.Fatalf("median wrong: %v", b.MedianKES)
	}
	if len(b.CitedAwards) != 3 {
		t.Fatalf("expected 3 cited awards, got %d", len(b.CitedAwards))
	}
	// Citations present
	for _, a := range b.CitedAwards {
		if a.OCID == "" || a.TenderRef == "" {
			t.Fatalf("cited award missing ocid/tender_ref: %+v", a)
		}
	}

	// PE filter
	b2, err := st.BenchmarkAwards(ctx, "laptop", "Ministry of Health", 24)
	if err != nil {
		t.Fatalf("benchmark pe: %v", err)
	}
	if b2.SampleCount != 1 || b2.CitedAwards[0].ProcuringEntity != "Ministry of Health" {
		t.Fatalf("PE filter failed: %+v", b2.CitedAwards)
	}

	// Empty
	b3, err := st.BenchmarkAwards(ctx, "nonexistent", "", 24)
	if err != nil {
		t.Fatalf("benchmark empty: %v", err)
	}
	if b3.SampleCount != 0 {
		t.Fatalf("expected 0 samples, got %d", b3.SampleCount)
	}
}

func TestEntityAndCompetitorProfile(t *testing.T) {
	st := tempStore(t)
	ctx := context.Background()

	mustTender(t, st, "ocid-1", "Solar panels", "Ministry of Energy", "Goods", "None", time.Now().AddDate(0, 0, 30).UTC().Format(time.RFC3339))
	mustTender(t, st, "ocid-2", "Pharma", "Ministry of Health", "Goods", "Women", time.Now().AddDate(0, 0, 2).UTC().Format(time.RFC3339))

	st.UpsertAward(AwardRecord{AwardID: "aw1", OCID: "ocid-1", TenderRef: "REF-1", Title: "Solar panels", ProcuringEntity: "Ministry of Energy", SupplierName: "Acme Ltd", AwardAmountKES: 100000, AwardDate: "2025-01-01"})
	st.UpsertAward(AwardRecord{AwardID: "aw2", OCID: "ocid-2", TenderRef: "REF-2", Title: "Solar panels v2", ProcuringEntity: "Ministry of Energy", SupplierName: "Acme Ltd", AwardAmountKES: 200000, AwardDate: "2025-02-01"})
	st.UpsertAward(AwardRecord{AwardID: "aw3", OCID: "ocid-3", TenderRef: "REF-3", Title: "Pharma", ProcuringEntity: "Ministry of Health", SupplierName: "Beta Ltd", AwardAmountKES: 50000, AwardDate: "2025-03-01"})

	ep, err := st.ProfileProcuringEntity(ctx, "Ministry of Energy")
	if err != nil {
		t.Fatalf("profile entity: %v", err)
	}
	if ep.ActiveTenders != 1 || ep.HistoricalAwards != 2 || ep.TotalAwardedKES != 300000 {
		t.Fatalf("entity profile wrong: %+v", ep)
	}
	if len(ep.TopRepeatSuppliers) != 1 || ep.TopRepeatSuppliers[0].SupplierName != "Acme Ltd" || ep.TopRepeatSuppliers[0].WinCount != 2 {
		t.Fatalf("top suppliers wrong: %+v", ep.TopRepeatSuppliers)
	}

	cp, err := st.ProfileCompetitor(ctx, "Acme Ltd")
	if err != nil {
		t.Fatalf("profile competitor: %v", err)
	}
	if cp.TotalWins != 2 || cp.CumulativeKESWon != 300000 {
		t.Fatalf("competitor profile wrong: %+v", cp)
	}
	if len(cp.TopProcuringEntities) != 1 || cp.TopProcuringEntities[0].ProcuringEntity != "Ministry of Energy" {
		t.Fatalf("competitor PEs wrong: %+v", cp.TopProcuringEntities)
	}
	if len(cp.RecentContracts) != 2 {
		t.Fatalf("expected 2 recent contracts, got %d", len(cp.RecentContracts))
	}
	for _, c := range cp.RecentContracts {
		if c.OCID == "" || c.TenderRef == "" {
			t.Fatalf("recent contract missing citation: %+v", c)
		}
	}
}

func TestRecordAndGetSyncMeta(t *testing.T) {
	st := tempStore(t)
	if err := st.RecordSync("active", "2026-01-01T00:00:00Z", 42, ""); err != nil {
		t.Fatalf("record sync: %v", err)
	}
	m, err := st.GetSyncMeta("active")
	if err != nil {
		t.Fatalf("get sync meta: %v", err)
	}
	if m == nil || m.RecordsUpserted != 42 || m.Scope != "active" {
		t.Fatalf("sync meta wrong: %+v", m)
	}
	if m2, err := st.GetSyncMeta("missing"); err != nil || m2 != nil {
		t.Fatalf("expected nil for missing scope, got %v %v", m2, err)
	}
}

func TestFtsEscape(t *testing.T) {
	cases := []struct{ in, want string }{
		{"solar panels", "solar* AND panels*"},
		{"a (b) c", "a* AND b* AND c*"},
		{"it's", "it* AND s*"},
		{"", ""},
	}
	for _, c := range cases {
		if got := ftsEscape(c.in); got != c.want {
			t.Errorf("ftsEscape(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestStoreJSONTags(t *testing.T) {
	tm := Tender{OCID: "x", TenderRef: "r", Title: "t", ProcuringEntity: "e", DocumentURLs: []string{"u"}}
	b, _ := json.Marshal(tm)
	s := string(b)
	for _, want := range []string{`"ocid":"x"`, `"tender_ref":"r"`, `"title":"t"`, `"procuring_entity":"e"`, `"document_urls":["u"]`} {
		if !contains(s, want) {
			t.Errorf("JSON missing %q in %s", want, s)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
