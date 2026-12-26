package parser

import (
	"os"
	"strings"
	"testing"
)

func TestExtractTextFromPDFFixtures(t *testing.T) {
	cases := []struct {
		file     string
		mustHave []string
	}{
		{"testdata/goods.pdf", []string{"KRA Tax Compliance Certificate", "CR12", "AGPO", "bid security", "site visit", "evaluation"}},
		{"testdata/works.pdf", []string{"NCA", "KRA Tax Compliance Certificate", "CR12", "bid security", "EPRA"}},
		{"testdata/consultancy.pdf", []string{"PPB", "KRA Tax Compliance Certificate", "CR12", "evaluation"}},
	}
	for _, c := range cases {
		data, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		text, pages, err := ExtractTextFromPDF(data)
		if err != nil {
			t.Fatalf("%s: extract err %v", c.file, err)
		}
		if pages == 0 {
			t.Fatalf("%s: 0 pages", c.file)
		}
		if strings.TrimSpace(text) == "" {
			t.Fatalf("%s: empty text", c.file)
		}
		lower := strings.ToLower(text)
		for _, kw := range c.mustHave {
			if !strings.Contains(lower, strings.ToLower(kw)) {
				t.Errorf("%s: missing keyword %q in extracted text", c.file, kw)
			}
		}
	}
}

func TestParseRequirementsOnFixtures(t *testing.T) {
	cases := []struct {
		file   string
		fields []string
	}{
		{"testdata/goods.pdf", []string{"KRA Tax Compliance Certificate (TCC)", "CR12 / Certificate of Incorporation", "AGPO Certificate (Youth / Women / PWD)", "Bid Security / Bid Bond", "Mandatory Site Visit", "Technical Evaluation Criteria"}},
		{"testdata/works.pdf", []string{"KRA Tax Compliance Certificate (TCC)", "CR12 / Certificate of Incorporation", "NCA Registration", "Bid Security / Bid Bond", "EPRA Licence"}},
		{"testdata/consultancy.pdf", []string{"KRA Tax Compliance Certificate (TCC)", "CR12 / Certificate of Incorporation", "PPB Registration", "Technical Evaluation Criteria"}},
	}
	for _, c := range cases {
		data, _ := os.ReadFile(c.file)
		text, _, _ := ExtractTextFromPDF(data)
		reqs := parseRequirements(text)
		fields := map[string]bool{}
		for _, r := range reqs {
			fields[r.Field] = true
		}
		for _, f := range c.fields {
			if !fields[f] {
				t.Errorf("%s: missing requirement %q (got %v)", c.file, f, reqs)
			}
		}
	}
}
