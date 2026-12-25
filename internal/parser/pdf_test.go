package parser

import (
	"testing"
)

func TestParseRequirementsDetectsStandardClauses(t *testing.T) {
	text := `The tenderer shall submit a valid KRA Tax Compliance Certificate (TCC)
and CR12 certificate. A bid security of 2% of the tender sum is required.
Mandatory site visit will be held. Technical evaluation criteria apply.
AGPO certificate for Youth is required.`
	reqs := parseRequirements(text)
	fields := map[string]Requirement{}
	for _, r := range reqs {
		fields[r.Field] = r
	}
	if _, ok := fields["KRA Tax Compliance Certificate (TCC)"]; !ok {
		t.Fatalf("missing TCC requirement; got %+v", reqs)
	}
	if _, ok := fields["CR12 / Certificate of Incorporation"]; !ok {
		t.Fatalf("missing CR12 requirement; got %+v", reqs)
	}
	if _, ok := fields["AGPO Certificate (Youth / Women / PWD)"]; !ok {
		t.Fatalf("missing AGPO requirement; got %+v", reqs)
	}
	bs, ok := fields["Bid Security / Bid Bond"]
	if !ok {
		t.Fatalf("missing bid security requirement; got %+v", reqs)
	}
	if bs.ValuePct == nil || *bs.ValuePct != 0.02 {
		t.Fatalf("expected bid security 2%%, got %+v", bs.ValuePct)
	}
	if _, ok := fields["Mandatory Site Visit"]; !ok {
		t.Fatalf("missing site visit requirement; got %+v", reqs)
	}
	if _, ok := fields["Technical Evaluation Criteria"]; !ok {
		t.Fatalf("missing evaluation requirement; got %+v", reqs)
	}
}

func TestParseRequirementsEmpty(t *testing.T) {
	reqs := parseRequirements("")
	if len(reqs) == 0 {
		t.Fatal("expected at least one requirement for empty text")
	}
}

func TestBuildChecklistStatuses(t *testing.T) {
	reqs := []Requirement{
		{ID: "r1", Field: "Present Item", Required: true, Evidence: "tcc present"},
		{ID: "r2", Field: "Missing Required", Required: true},
		{ID: "r3", Field: "Optional Uncertain", Required: false},
	}
	list := buildChecklist(reqs)
	status := map[string]string{}
	for _, c := range list {
		status[c.Item] = c.Status
	}
	if status["Present Item"] != "present" {
		t.Fatalf("expected present, got %s", status["Present Item"])
	}
	if status["Missing Required"] != "missing" {
		t.Fatalf("expected missing, got %s", status["Missing Required"])
	}
	if status["Optional Uncertain"] != "uncertain" {
		t.Fatalf("expected uncertain, got %s", status["Optional Uncertain"])
	}
}

func TestExtractBidSecurity(t *testing.T) {
	cases := []struct {
		text    string
		wantPct *float64
		wantAmt float64
	}{
		{"bid security of 2% required", &[]float64{0.02}[0], 0},
		{"bid bond KES 500,000", nil, 500000},
		{"no security mentioned", nil, 0},
	}
	for _, c := range cases {
		b := extractBidSecurity(c.text)
		if c.wantPct != nil {
			if b == nil || b.pct == nil || *b.pct != *c.wantPct {
				t.Errorf("text %q: expected pct %v, got %+v", c.text, *c.wantPct, b)
			}
		} else if c.wantAmt > 0 {
			if b == nil || b.amount != c.wantAmt {
				t.Errorf("text %q: expected amount %v, got %+v", c.text, c.wantAmt, b)
			}
		} else {
			if b != nil && (b.pct != nil || b.amount != 0) {
				t.Errorf("text %q: expected nil/zero, got %+v", c.text, b)
			}
		}
	}
}

func TestFormatKES(t *testing.T) {
	if got := formatKES(1234567); got != "1,234,567" {
		t.Fatalf("formatKES(1234567)=%s want 1,234,567", got)
	}
	if got := formatKES(1000); got != "1,000" {
		t.Fatalf("formatKES(1000)=%s want 1,000", got)
	}
}

func TestHostAllowList(t *testing.T) {
	p := New(WithAllowList("tenders.go.ke", "*.ke"))
	if !p.hostAllowed("tenders.go.ke") {
		t.Fatal("tenders.go.ke should be allowed")
	}
	if !p.hostAllowed("www.tenders.go.ke") {
		t.Fatal("www.tenders.go.ke should be allowed")
	}
	if !p.hostAllowed("example.ke") {
		t.Fatal("example.ke should match *.ke")
	}
	if p.hostAllowed("evil.com") {
		t.Fatal("evil.com should not be allowed")
	}
}

func TestValidateURLRejectsSSRF(t *testing.T) {
	p := New()
	if err := p.validateURL("http://127.0.0.1/local"); err == nil {
		t.Fatal("expected SSRF error for loopback IP")
	}
	if err := p.validateURL("http://169.254.169.254/meta"); err == nil {
		t.Fatal("expected SSRF error for link-local metadata IP")
	}
	if err := p.validateURL("ftp://tenders.go.ke/file.pdf"); err == nil {
		t.Fatal("expected scheme error for ftp")
	}
}

func TestValidateURLAcceptsAllowed(t *testing.T) {
	p := New(WithAllowList("tenders.go.ke"))
	if err := p.validateURL("https://tenders.go.ke/docs/tender.pdf"); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}
