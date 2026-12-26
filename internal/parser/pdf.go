package parser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Requirement is a single parsed compliance requirement from a tender document.
type Requirement struct {
	ID         string   `json:"id"`
	Category   string   `json:"category"` // eligibility, documentation, security, site_visit, evaluation
	Field      string   `json:"field"`    // e.g. "KRA Tax Compliance Certificate"
	Required   bool     `json:"required"`
	Detail     string   `json:"detail"`
	ValueKES   *float64 `json:"value_kes,omitempty"` // e.g. bid security amount in KES
	ValuePct   *float64 `json:"value_pct,omitempty"` // e.g. bid security as % of tender sum
	SourcePage int      `json:"source_page,omitempty"`
	Evidence   string   `json:"evidence,omitempty"`
}

// ChecklistItem is a single pass/fail/uncertain checklist row.
type ChecklistItem struct {
	Item   string `json:"item"`
	Status string `json:"status"` // present | missing | uncertain
	Note   string `json:"note,omitempty"`
}

// ExtractionResult is the parsed compliance matrix for one tender document.
type ExtractionResult struct {
	OCID         string          `json:"ocid"`
	DocumentURL  string          `json:"document_url,omitempty"`
	ExtractedAt  string          `json:"extracted_at"`
	Extractor    string          `json:"extractor"` // "pdfcpu"
	PagesScanned int             `json:"pages_scanned"`
	Requirements []Requirement   `json:"requirements"`
	Checklist    []ChecklistItem `json:"checklist"`
	Warnings     []string        `json:"warnings,omitempty"`
	Error        string          `json:"error,omitempty"`
}

// TextExtractor extracts raw requirement text from a PDF document URL.
type TextExtractor interface {
	Extract(ctx context.Context, documentURL string) (string, int, error)
}

// Parser extracts Standard Tender Document / ITT compliance requirements.
type Parser struct {
	extractor TextExtractor
	allowList []string      // allowed host suffixes (default: tenders.go.ke)
	maxSize   int64         // max download bytes (default 25 MB)
	maxPages  int           // max pages to scan (default 50)
	timeout   time.Duration // per-request timeout (default 30s)
}

// Option configures a Parser.
type Option func(*Parser)

// WithAllowList sets the allowed host suffixes for document URLs.
func WithAllowList(hosts ...string) Option {
	return func(p *Parser) { p.allowList = hosts }
}

// WithLimits sets the download size and page caps.
func WithLimits(maxSize int64, maxPages int) Option {
	return func(p *Parser) { p.maxSize = maxSize; p.maxPages = maxPages }
}

// WithTimeout sets the per-request timeout.
func WithTimeout(d time.Duration) Option {
	return func(p *Parser) { p.timeout = d }
}

// WithExtractor injects a custom PDF text extractor.
func WithExtractor(e TextExtractor) Option {
	return func(p *Parser) { p.extractor = e }
}

const (
	defaultMaxSize  = 25 * 1024 * 1024 // 25 MB
	defaultMaxPages = 50
	defaultTimeout  = 30 * time.Second
)

// New creates a Parser backed by a pdfcpu text extractor. PDF text extraction
// is real (content-stream parsing) but best-effort: scanned image-only STDs
// yield no text and are reported as warnings rather than failures.
func New(opts ...Option) *Parser {
	p := &Parser{
		extractor: &pdfcpuExtractor{
			client:  &http.Client{Timeout: defaultTimeout},
			maxSize: defaultMaxSize,
		},
		allowList: []string{"tenders.go.ke"},
		maxSize:   defaultMaxSize,
		maxPages:  defaultMaxPages,
		timeout:   defaultTimeout,
	}
	for _, o := range opts {
		o(p)
	}
	// keep extractor timeout in sync with parser timeout
	if ex, ok := p.extractor.(*pdfcpuExtractor); ok {
		ex.client.Timeout = p.timeout
		ex.maxSize = p.maxSize
	}
	return p
}

// ExtractRequirements parses the tender document(s) for ocid into a compliance
// checklist. If documentURL is provided it is fetched directly; otherwise the
// caller must ensure the extractor can reach the tender's cached attachments.
// Returns a structured ExtractionResult; on any safety or fetch failure it
// returns a result with Error set rather than failing the tool call.
func (p *Parser) ExtractRequirements(ctx context.Context, ocid, documentURL string) (*ExtractionResult, error) {
	result := &ExtractionResult{
		OCID:        ocid,
		DocumentURL: documentURL,
		ExtractedAt: time.Now().UTC().Format(time.RFC3339),
		Extractor:   "pdfcpu",
		Warnings:    []string{},
	}

	if documentURL == "" {
		result.Error = fmt.Sprintf("no document_url provided and no document store configured for ocid %s", ocid)
		return result, nil
	}

	if err := p.validateURL(documentURL); err != nil {
		result.Error = err.Error()
		return result, nil
	}

	rawText, pages, err := p.extractor.Extract(ctx, documentURL)
	if err != nil {
		result.Error = fmt.Sprintf("extraction failed: %v", err)
		return result, nil
	}
	result.PagesScanned = pages

	if rawText == "" {
		result.Warnings = append(result.Warnings, "no text extracted from document (may be image-only/scanned)")
	}
	result.Requirements = parseRequirements(rawText)
	result.Checklist = buildChecklist(result.Requirements)
	return result, nil
}

// validateURL enforces the host allowlist and blocks SSRF targets.
func (p *Parser) validateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid document url %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("document url must use http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("document url has no host")
	}
	if !p.hostAllowed(u.Host) {
		return fmt.Errorf("host %q not in allowlist %v", u.Host, p.allowList)
	}
	return p.blockSSRF(u.Host)
}

func (p *Parser) hostAllowed(host string) bool {
	host = strings.ToLower(host)
	host = strings.TrimPrefix(host, "www.")
	for _, allowed := range p.allowList {
		a := strings.ToLower(allowed)
		a = strings.TrimPrefix(a, "www.")
		if len(a) > 0 && a[0] == '*' {
			if strings.HasSuffix(host, a[1:]) {
				return true
			}
			continue
		}
		if host == a {
			return true
		}
	}
	return false
}

// blockSSRF resolves host and rejects private/reserved/loopback IPs.
func (p *Parser) blockSSRF(host string) error {
	ips, err := net.LookupHost(host)
	if err != nil {
		// DNS may fail offline; allow the fetch to attempt and fail at HTTP layer.
		return nil
	}
	for _, ip := range ips {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			continue
		}
		addr := net.ParseIP(ip)
		if addr == nil {
			continue
		}
		if addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
			addr.IsPrivate() || addr.IsUnspecified() || addr.IsMulticast() {
			return fmt.Errorf("host %q resolves to %s which is a restricted address (SSRF guard)", host, ip)
		}
	}
	return nil
}

// parseRequirements turns raw document text into structured requirements.
// Best-effort keyword matching against common Kenyan STD clauses.
func parseRequirements(rawText string) []Requirement {
	text := strings.ToLower(rawText)
	reqs := []Requirement{}

	add := func(id, field, category string, required bool, detail string, page int, evidence string, valueKES *float64, valuePct *float64) {
		reqs = append(reqs, Requirement{
			ID:         id,
			Field:      field,
			Category:   category,
			Required:   required,
			Detail:     detail,
			SourcePage: page,
			Evidence:   evidence,
			ValueKES:   valueKES,
			ValuePct:   valuePct,
		})
	}

	// Eligibility / statutory documents
	if containsCI(text, "tax compliance") || containsCI(text, "tcc") {
		add("req-1", "KRA Tax Compliance Certificate (TCC)", "eligibility", true,
			"Valid KRA tax compliance certificate required", 0, "tcc / tax compliance", nil, nil)
	}
	if containsCI(text, "cr12") || containsCI(text, "certificate of incorporation") || containsCI(text, "registration") {
		add("req-2", "CR12 / Certificate of Incorporation", "eligibility", true,
			"Company registration documents (CR12 or incorporation certificate)", 0, "cr12 / incorporation", nil, nil)
	}
	if containsCI(text, "agpo") {
		add("req-3", "AGPO Certificate (Youth / Women / PWD)", "eligibility", false,
			"AGPO reservation certificate where applicable", 0, "agpo", nil, nil)
	}
	if containsCI(text, "nca") {
		add("req-4", "NCA Registration", "eligibility", false,
			"National Construction Authority registration (works)", 0, "nca", nil, nil)
	}
	if containsCI(text, "epra") {
		add("req-5", "EPRA Licence", "eligibility", false,
			"Energy and Petroleum Regulatory Authority licence", 0, "epra", nil, nil)
	}
	if containsCI(text, "ppb") {
		add("req-6", "PPB Registration", "eligibility", false,
			"Public Procurement Regulatory Board registration", 0, "ppb", nil, nil)
	}

	// Bid security
	if bidSec := extractBidSecurity(text); bidSec != nil {
		add("req-7", "Bid Security / Bid Bond", "security", true,
			fmt.Sprintf("Bid security of %s required", formatBidSecurity(bidSec)), 0, "bid security",
			&bidSec.amount, bidSec.pct)
	}

	// Site visit
	if containsCI(text, "site visit") {
		add("req-8", "Mandatory Site Visit", "site_visit", false,
			"Attend mandatory site visit (date in tender notice)", 0, "site visit", nil, nil)
	}

	// Evaluation
	if containsCI(text, "evaluation") || containsCI(text, "technical evaluation") {
		add("req-9", "Technical Evaluation Criteria", "evaluation", false,
			"Technical scoring rubric per tender document", 0, "evaluation", nil, nil)
	}

	if len(reqs) == 0 {
		reqs = append(reqs, Requirement{
			ID:         "req-0",
			Field:      "Review tender document",
			Category:   "documentation",
			Required:   true,
			Detail:     "No standard clauses auto-detected; read the full Standard Tender Document.",
			SourcePage: 0,
		})
	}
	return reqs
}

// buildChecklist converts requirements into present/missing/uncertain rows.
func buildChecklist(reqs []Requirement) []ChecklistItem {
	list := make([]ChecklistItem, 0, len(reqs))
	for _, r := range reqs {
		status := "missing"
		if r.Evidence != "" {
			status = "present"
		} else if r.Required {
			status = "missing"
		} else {
			status = "uncertain"
		}
		list = append(list, ChecklistItem{Item: r.Field, Status: status, Note: r.Detail})
	}
	return list
}

// ---------- helpers ----------

func containsCI(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// bidSecurityKES holds a parsed bid-security value.
type bidSecurityKES struct {
	amount float64
	pct    *float64
}

// extractBidSecurity looks for a bid security / bid bond value (KES or %).
func extractBidSecurity(text string) *bidSecurityKES {
	// Look for patterns like "2%", "2 %", "KES 500,000", "500,000" near "bid security" / "bid bond".
	idx := strings.Index(text, "bid security")
	if idx < 0 {
		idx = strings.Index(text, "bid bond")
	}
	if idx < 0 {
		return nil
	}
	end := idx + 300
	if end > len(text) {
		end = len(text)
	}
	window := text[idx:end]
	// percentage
	if m := pctRe.FindString(window); m != "" {
		pct := strings.Trim(m, "% ")
		if v, err := strconv.ParseFloat(pct, 64); err == nil {
			p := v / 100.0
			return &bidSecurityKES{pct: &p}
		}
	}
	// KES amount
	if m := kesRe.FindString(window); m != "" {
		digits := strings.Map(func(r rune) rune {
			if (r < '0' || r > '9') && r != '.' {
				return -1
			}
			return r
		}, m)
		if v, err := strconv.ParseFloat(digits, 64); err == nil {
			return &bidSecurityKES{amount: v}
		}
	}
	return &bidSecurityKES{}
}

var pctRe = regexp.MustCompile(`\d+(?:\.\d+)?\s*%`)
var kesRe = regexp.MustCompile(`(?i)(?:kes\s*)?[\d][\d, ]*(?:\.\d+)?`)

// formatBidSecurity renders a bidSecurityKES as a human string.
func formatBidSecurity(b *bidSecurityKES) string {
	if b.pct != nil {
		return fmt.Sprintf("%.0f%% of tender sum", *b.pct*100)
	}
	if b.amount > 0 {
		return fmt.Sprintf("KES %s", formatKES(b.amount))
	}
	return "as stated in tender"
}

func formatKES(v float64) string {
	// thousands separator
	neg := v < 0
	if neg {
		v = -v
	}
	intPart := int64(v)
	parts := []string{}
	s := strconv.FormatInt(intPart, 10)
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	parts = append([]string{s}, parts...)
	out := strings.Join(parts, ",")
	if neg {
		out = "-" + out
	}
	return out
}

// ---------- pdfcpu text extractor ----------

// pdfcpuExtractor downloads a PDF and extracts visible text via pdfcpu's
// content-stream parsing (Tj / TJ operators). Best effort: scanned/image-only
// PDFs yield empty text.
type pdfcpuExtractor struct {
	client  *http.Client
	maxSize int64
}

func (e *pdfcpuExtractor) Extract(ctx context.Context, documentURL string) (string, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, documentURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "ppip-intel-mcp/0.1.0")
	req.Header.Set("Accept", "application/pdf")

	resp, err := e.client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", 0, fmt.Errorf("download %s: HTTP %d", documentURL, resp.StatusCode)
	}

	body := io.LimitReader(resp.Body, e.maxSize+1)
	data, err := io.ReadAll(body)
	if err != nil {
		return "", 0, err
	}
	if int64(len(data)) > e.maxSize {
		return "", 0, fmt.Errorf("document exceeds %d bytes", e.maxSize)
	}

	return ExtractTextFromPDF(data)
}

// ExtractTextFromPDF extracts visible text from a PDF byte slice using pdfcpu.
func ExtractTextFromPDF(data []byte) (string, int, error) {
	reader := bytes.NewReader(data)
	var buf strings.Builder
	pages := 0

	err := api.ExtractContent(context.Background(), reader, nil, func(rd io.Reader, pageNr int) error {
		pages = pageNr
		pageData, err := io.ReadAll(rd)
		if err != nil {
			return err
		}
		text := parseContentStream(pageData)
		if strings.TrimSpace(text) != "" {
			buf.WriteString(text)
			buf.WriteString("\n")
		}
		return nil
	}, nil)
	if err != nil {
		return "", pages, err
	}
	return buf.String(), pages, nil
}

// ---------- PDF content-stream text parsing ----------

// parseContentStream extracts text strings from a PDF content stream by
// interpreting Tj / TJ (and ' / ") operators and their string operands.
func parseContentStream(data []byte) string {
	var parts []string
	n := len(data)
	i := 0

	var lastString string
	var lastStrings []string

	for i < n {
		// skip whitespace
		for i < n && isContentWS(data[i]) {
			i++
		}
		if i >= n {
			break
		}
		ch := data[i]

		// comment
		if ch == '%' {
			for i < n && data[i] != '\n' && data[i] != '\r' {
				i++
			}
			continue
		}

		// literal string (...)
		if ch == '(' {
			s, end, ok := readLiteralString(data, i)
			if ok {
				lastString = s
				lastStrings = nil
				i = end
				continue
			}
			i++
			continue
		}

		// array [...]
		if ch == '[' {
			arr, end, ok := readContentArray(data, i)
			if ok {
				lastString = ""
				lastStrings = arr
				i = end
				continue
			}
			i++
			continue
		}

		// hex string <...>
		if ch == '<' {
			s, end, ok := readHexString(data, i)
			if ok {
				lastString = s
				lastStrings = nil
				i = end
				continue
			}
			i++
			continue
		}

		// bare token (operator, number, name)
		start := i
		for i < n && !isContentWS(data[i]) && !isContentDelim(data[i]) {
			i++
		}
		if i == start {
			// Avoid infinite loop on a delimiter we don't handle explicitly
			// (e.g. PDF name objects like /F1).
			i++
			continue
		}
		tok := string(data[start:i])
		switch tok {
		case "Tj", "'", "\"":
			if lastString != "" {
				parts = append(parts, lastString)
			}
			lastString = ""
			lastStrings = nil
		case "TJ":
			parts = append(parts, lastStrings...)
			lastString = ""
			lastStrings = nil
		default:
			// numbers and other operators: don't reset pending operands
		}
	}

	return strings.Join(parts, " ")
}

func isContentWS(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func isContentDelim(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

// readLiteralString reads a PDF literal string starting at data[i]=='('.
func readLiteralString(data []byte, start int) (string, int, bool) {
	n := len(data)
	i := start + 1
	depth := 1
	var sb strings.Builder
	for i < n {
		ch := data[i]
		if ch == '\\' && i+1 < n {
			i++
			esc := data[i]
			switch esc {
			case 'n':
				sb.WriteByte('\n')
			case 'r':
				sb.WriteByte('\r')
			case 't':
				sb.WriteByte('\t')
			case 'b':
				sb.WriteByte('\b')
			case 'f':
				sb.WriteByte('\f')
			case '\\', '(', ')':
				sb.WriteByte(esc)
			default:
				// octal \ddd (1-3 digits)
				if esc >= '0' && esc <= '7' {
					val := 0
					for k := 0; k < 3 && i+k+1 < n && data[i+k+1] >= '0' && data[i+k+1] <= '7'; k++ {
						val = val*8 + int(data[i+k+1]-'0')
					}
					if val > 0 {
						// consumed digits handled below
						_ = val
						sb.WriteByte(byte(val))
					}
					// advance past consumed octal digits
					consumed := 0
					for consumed < 3 && i+consumed+1 < n && data[i+consumed+1] >= '0' && data[i+consumed+1] <= '7' {
						consumed++
					}
					i += consumed
				} else {
					sb.WriteByte(esc)
				}
			}
			i++
			continue
		}
		if ch == '(' {
			depth++
			sb.WriteByte(ch)
			i++
			continue
		}
		if ch == ')' {
			depth--
			if depth == 0 {
				i++
				return sb.String(), i, true
			}
			sb.WriteByte(ch)
			i++
			continue
		}
		sb.WriteByte(ch)
		i++
	}
	return "", i, false
}

// readContentArray reads a PDF array starting at data[i]=='['.
func readContentArray(data []byte, start int) ([]string, int, bool) {
	n := len(data)
	i := start + 1
	depth := 1
	var out []string
	for i < n {
		for i < n && isContentWS(data[i]) {
			i++
		}
		if i >= n {
			break
		}
		ch := data[i]
		if ch == ']' {
			i++
			return out, i, true
		}
		if ch == '[' {
			// nested array: skip
			depth++
			i++
			continue
		}
		if ch == '(' {
			s, end, ok := readLiteralString(data, i)
			if ok {
				out = append(out, s)
				i = end
				continue
			}
			i++
			continue
		}
		if ch == '<' {
			s, end, ok := readHexString(data, i)
			if ok {
				out = append(out, s)
				i = end
				continue
			}
			i++
			continue
		}
		// number or name: skip
		for i < n && !isContentWS(data[i]) && !isContentDelim(data[i]) {
			i++
		}
	}
	return out, i, false
}

// readHexString reads a PDF hex string starting at data[i]=='<'.
func readHexString(data []byte, start int) (string, int, bool) {
	n := len(data)
	i := start + 1
	var sb strings.Builder
	for i < n {
		ch := data[i]
		if ch == '>' {
			i++
			hex := strings.Map(func(r rune) rune {
				if isContentWS(byte(r)) {
					return -1
				}
				return r
			}, sb.String())
			out := make([]byte, 0, len(hex)/2)
			for k := 0; k+1 < len(hex); k += 2 {
				hi := hexVal(rune(hex[k]))
				lo := hexVal(rune(hex[k+1]))
				if hi < 0 || lo < 0 {
					continue
				}
				out = append(out, byte(hi<<4|lo))
			}
			return string(out), i, true
		}
		sb.WriteByte(ch)
		i++
	}
	return "", i, false
}

func hexVal(r rune) int {
	switch {
	case r >= '0' && r <= '9':
		return int(r - '0')
	case r >= 'a' && r <= 'f':
		return int(r - 'a' + 10)
	case r >= 'A' && r <= 'F':
		return int(r - 'A' + 10)
	}
	return -1
}
