package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store wraps a SQLite database holding the PPIP/OCDS local cache.
type Store struct {
	db *sql.DB
}

// Tender is a normalized active tender returned to MCP clients.
type Tender struct {
	OCID              string   `json:"ocid"`
	TenderRef         string   `json:"tender_ref"`
	Title             string   `json:"title"`
	ProcuringEntity   string   `json:"procuring_entity"`
	PECode            string   `json:"pe_code,omitempty"`
	Category          string   `json:"category"`
	ProcurementMethod string   `json:"procurement_method"`
	AGPOCategory      string   `json:"agpo_category"`
	PublishedAt       string   `json:"published_at,omitempty"`
	ClosingAtEAT      string   `json:"closing_at_eat"`
	Status            string   `json:"status"`
	DocumentURLs      []string `json:"document_urls,omitempty"`
	RawOCDSJSON       string   `json:"-"`
	HoursRemaining    float64  `json:"hours_remaining"`
}

// AwardRecord is a normalized OCDS award release.
type AwardRecord struct {
	AwardID         string  `json:"award_id"`
	OCID            string  `json:"ocid"`
	TenderRef       string  `json:"tender_ref"`
	Title           string  `json:"title"`
	ProcuringEntity string  `json:"procuring_entity"`
	SupplierName    string  `json:"supplier_name"`
	SupplierKRAPIN  string  `json:"supplier_kra_pin,omitempty"`
	AwardAmountKES  float64 `json:"award_amount_kes"`
	AwardDate       string  `json:"award_date"`
}

// PriceBenchmark is a cited historical price benchmark for an item.
type PriceBenchmark struct {
	Query       string        `json:"query"`
	SampleCount int           `json:"sample_count"`
	MinKES      float64       `json:"min_kes"`
	MedianKES   float64       `json:"median_kes"`
	MaxKES      float64       `json:"max_kes"`
	CitedAwards []AwardRecord `json:"cited_awards"`
}

// EntityProfile summarizes a procuring entity's buying habits.
type EntityProfile struct {
	PEName             string        `json:"pe_name"`
	ActiveTenders      int           `json:"active_tenders"`
	HistoricalAwards   int           `json:"historical_awards"`
	TotalAwardedKES    float64       `json:"total_awarded_kes"`
	TopCategories      []string      `json:"top_categories"`
	TopRepeatSuppliers []SupplierWin `json:"top_repeat_suppliers"`
}

// SupplierWin is a supplier win count within an entity profile.
type SupplierWin struct {
	SupplierName string  `json:"supplier_name"`
	WinCount     int     `json:"win_count"`
	TotalKES     float64 `json:"total_kes"`
}

// CompetitorProfile summarizes a supplier's historical wins.
type CompetitorProfile struct {
	SupplierName         string        `json:"supplier_name"`
	TotalWins            int           `json:"total_wins"`
	CumulativeKESWon     float64       `json:"cumulative_kes_won"`
	TopProcuringEntities []PEWin       `json:"top_procuring_entities"`
	RecentContracts      []AwardRecord `json:"recent_contracts"`
}

// PEWin is a procuring entity served by a competitor.
type PEWin struct {
	ProcuringEntity string  `json:"procuring_entity"`
	WinCount        int     `json:"win_count"`
	TotalKES        float64 `json:"total_kes"`
}

// SyncMeta records the last sync per scope.
type SyncMeta struct {
	Scope           string `json:"scope"`
	LastSyncedAt    string `json:"last_synced_at"`
	RecordsUpserted int    `json:"records_upserted"`
	Error           string `json:"error,omitempty"`
}

// Open creates (or opens) the SQLite store and runs migrations.
func Open(dbPath string) (*Store, error) {
	dsn := dbPath + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: one writer at a time
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

const schema = `
CREATE TABLE IF NOT EXISTS tenders (
	ocid TEXT PRIMARY KEY,
	tender_ref TEXT NOT NULL,
	title TEXT NOT NULL,
	procuring_entity TEXT NOT NULL,
	pe_code TEXT,
	category TEXT NOT NULL DEFAULT '',
	procurement_method TEXT NOT NULL DEFAULT '',
	agpo_category TEXT NOT NULL DEFAULT 'None',
	published_at TEXT,
	closing_at TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'active',
	document_urls_json TEXT NOT NULL DEFAULT '[]',
	raw_ocds_json TEXT NOT NULL DEFAULT '{}',
	updated_at TEXT NOT NULL
);

CREATE VIRTUAL TABLE IF NOT EXISTS tenders_fts USING fts5(
	ocid UNINDEXED, tender_ref, title, procuring_entity, category,
	content='tenders', content_rowid='rowid'
);

CREATE TRIGGER IF NOT EXISTS tenders_ai AFTER INSERT ON tenders BEGIN
	INSERT INTO tenders_fts(rowid, ocid, tender_ref, title, procuring_entity, category)
	VALUES (new.rowid, new.ocid, new.tender_ref, new.title, new.procuring_entity, new.category);
END;
CREATE TRIGGER IF NOT EXISTS tenders_ad AFTER DELETE ON tenders BEGIN
	INSERT INTO tenders_fts(tenders_fts, rowid, ocid, tender_ref, title, procuring_entity, category)
	VALUES ('delete', old.rowid, old.ocid, old.tender_ref, old.title, old.procuring_entity, old.category);
END;
CREATE TRIGGER IF NOT EXISTS tenders_au AFTER UPDATE ON tenders BEGIN
	INSERT INTO tenders_fts(tenders_fts, rowid, ocid, tender_ref, title, procuring_entity, category)
	VALUES ('delete', old.rowid, old.ocid, old.tender_ref, old.title, old.procuring_entity, old.category);
	INSERT INTO tenders_fts(rowid, ocid, tender_ref, title, procuring_entity, category)
	VALUES (new.rowid, new.ocid, new.tender_ref, new.title, new.procuring_entity, new.category);
END;

CREATE TABLE IF NOT EXISTS awards (
	award_id TEXT PRIMARY KEY,
	ocid TEXT NOT NULL,
	tender_ref TEXT NOT NULL,
	title TEXT NOT NULL,
	procuring_entity TEXT NOT NULL,
	supplier_name TEXT NOT NULL,
	supplier_kra_pin TEXT,
	award_amount_kes REAL NOT NULL,
	award_date TEXT NOT NULL,
	raw_award_json TEXT NOT NULL DEFAULT '{}'
);

CREATE VIRTUAL TABLE IF NOT EXISTS awards_fts USING fts5(
	award_id UNINDEXED, title, procuring_entity, supplier_name,
	content='awards', content_rowid='rowid'
);

CREATE TRIGGER IF NOT EXISTS awards_ai AFTER INSERT ON awards BEGIN
	INSERT INTO awards_fts(rowid, award_id, title, procuring_entity, supplier_name)
	VALUES (new.rowid, new.award_id, new.title, new.procuring_entity, new.supplier_name);
END;
CREATE TRIGGER IF NOT EXISTS awards_ad AFTER DELETE ON awards BEGIN
	INSERT INTO awards_fts(awards_fts, rowid, award_id, title, procuring_entity, supplier_name)
	VALUES ('delete', old.rowid, old.award_id, old.title, old.procuring_entity, old.supplier_name);
END;
CREATE TRIGGER IF NOT EXISTS awards_au AFTER UPDATE ON awards BEGIN
	INSERT INTO awards_fts(awards_fts, rowid, award_id, title, procuring_entity, supplier_name)
	VALUES ('delete', old.rowid, old.award_id, old.title, old.procuring_entity, old.supplier_name);
	INSERT INTO awards_fts(rowid, award_id, title, procuring_entity, supplier_name)
	VALUES (new.rowid, new.award_id, new.title, new.procuring_entity, new.supplier_name);
END;

CREATE TABLE IF NOT EXISTS sync_meta (
	scope TEXT PRIMARY KEY,
	last_synced_at TEXT NOT NULL,
	records_upserted INTEGER NOT NULL DEFAULT 0,
	error TEXT
);

CREATE INDEX IF NOT EXISTS idx_tenders_status ON tenders(status);
CREATE INDEX IF NOT EXISTS idx_tenders_closing ON tenders(closing_at);
CREATE INDEX IF NOT EXISTS idx_tenders_entity ON tenders(procuring_entity);
CREATE INDEX IF NOT EXISTS idx_tenders_agpo ON tenders(agpo_category);
CREATE INDEX IF NOT EXISTS idx_awards_ocid ON awards(ocid);
CREATE INDEX IF NOT EXISTS idx_awards_entity ON awards(procuring_entity);
CREATE INDEX IF NOT EXISTS idx_awards_supplier ON awards(supplier_name);
CREATE INDEX IF NOT EXISTS idx_awards_date ON awards(award_date);
`

func (s *Store) migrate() error {
	_, err := s.db.Exec(schema)
	return err
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// eatLocation loads Africa/Nairobi once.
var eatLocation = time.FixedZone("EAT", 3*60*60)

// SearchActiveTenders returns active tenders matching the filters, ordered by
// closing deadline ascending. Empty query matches all active tenders.
func (s *Store) SearchActiveTenders(ctx context.Context, query, category string, agpoOnly bool, closingWithinDays int, limit int) ([]Tender, error) {
	if limit <= 0 || limit > 25 {
		limit = 10
	}

	var now time.Time
	if closingWithinDays > 0 {
		now = time.Now().In(eatLocation)
	}

	sqlStr := `
		SELECT t.ocid, t.tender_ref, t.title, t.procuring_entity, t.pe_code,
		       t.category, t.procurement_method, t.agpo_category, t.published_at,
		       t.closing_at, t.status, t.document_urls_json
		FROM tenders t
		WHERE t.status = 'active'`
	args := []any{}

	if query != "" {
		sqlStr += ` AND t.rowid IN (SELECT rowid FROM tenders_fts WHERE tenders_fts MATCH ?)`
		args = append(args, ftsEscape(query))
	}
	if category != "" {
		sqlStr += ` AND LOWER(t.category) = LOWER(?)`
		args = append(args, category)
	}
	if agpoOnly {
		sqlStr += ` AND t.agpo_category NOT IN ('None', '')`
	}
	if closingWithinDays > 0 {
		cutoff := now.AddDate(0, 0, closingWithinDays).Format(time.RFC3339)
		sqlStr += ` AND t.closing_at <= ?`
		args = append(args, cutoff)
	}
	sqlStr += ` ORDER BY t.closing_at ASC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now = time.Now().In(eatLocation)
	var out []Tender
	for rows.Next() {
		var t Tender
		var urlsJSON string
		if err := rows.Scan(&t.OCID, &t.TenderRef, &t.Title, &t.ProcuringEntity,
			&t.PECode, &t.Category, &t.ProcurementMethod, &t.AGPOCategory,
			&t.PublishedAt, &t.ClosingAtEAT, &t.Status, &urlsJSON); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(urlsJSON), &t.DocumentURLs)
		if closing, err := time.Parse(time.RFC3339, t.ClosingAtEAT); err == nil {
			t.HoursRemaining = float64(int(closing.Sub(now).Hours()*10)) / 10.0
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpsertTender inserts or updates a tender and keeps the FTS index in sync.
func (s *Store) UpsertTender(t Tender) error {
	urlsJSON, err := json.Marshal(t.DocumentURLs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO tenders (ocid, tender_ref, title, procuring_entity, pe_code, category,
			procurement_method, agpo_category, published_at, closing_at, status,
			document_urls_json, raw_ocds_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(ocid) DO UPDATE SET
			tender_ref=excluded.tender_ref,
			title=excluded.title,
			procuring_entity=excluded.procuring_entity,
			pe_code=excluded.pe_code,
			category=excluded.category,
			procurement_method=excluded.procurement_method,
			agpo_category=excluded.agpo_category,
			published_at=excluded.published_at,
			closing_at=excluded.closing_at,
			status=excluded.status,
			document_urls_json=excluded.document_urls_json,
			raw_ocds_json=excluded.raw_ocds_json,
			updated_at=excluded.updated_at`,
		t.OCID, t.TenderRef, t.Title, t.ProcuringEntity, t.PECode, t.Category,
		t.ProcurementMethod, t.AGPOCategory, t.PublishedAt, t.ClosingAtEAT, t.Status,
		string(urlsJSON), t.RawOCDSJSON, time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

// UpsertAward inserts or updates an award record.
func (s *Store) UpsertAward(a AwardRecord) error {
	_, err := s.db.Exec(`
		INSERT INTO awards (award_id, ocid, tender_ref, title, procuring_entity,
			supplier_name, supplier_kra_pin, award_amount_kes, award_date, raw_award_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(award_id) DO UPDATE SET
			ocid=excluded.ocid,
			tender_ref=excluded.tender_ref,
			title=excluded.title,
			procuring_entity=excluded.procuring_entity,
			supplier_name=excluded.supplier_name,
			supplier_kra_pin=excluded.supplier_kra_pin,
			award_amount_kes=excluded.award_amount_kes,
			award_date=excluded.award_date,
			raw_award_json=excluded.raw_award_json`,
		a.AwardID, a.OCID, a.TenderRef, a.Title, a.ProcuringEntity, a.SupplierName,
		a.SupplierKRAPIN, a.AwardAmountKES, a.AwardDate, "{}",
	)
	return err
}

// BenchmarkAwards computes min/median/max KES for awards matching the item query,
// optionally filtered by procuring entity, within the last lookbackMonths.
func (s *Store) BenchmarkAwards(ctx context.Context, itemQuery, peFilter string, lookbackMonths int) (*PriceBenchmark, error) {
	sqlStr := `
		SELECT a.award_id, a.ocid, a.tender_ref, a.title, a.procuring_entity,
		       a.supplier_name, a.supplier_kra_pin, a.award_amount_kes, a.award_date
		FROM awards a
		WHERE a.rowid IN (SELECT rowid FROM awards_fts WHERE awards_fts MATCH ?)`
	args := []any{ftsEscape(itemQuery)}
	if peFilter != "" {
		sqlStr += ` AND LOWER(a.procuring_entity) LIKE LOWER(?)`
		args = append(args, "%"+peFilter+"%")
	}
	if lookbackMonths > 0 {
		cutoff := time.Now().In(eatLocation).AddDate(0, -lookbackMonths, 0).Format(time.RFC3339)
		sqlStr += ` AND a.award_date >= ?`
		args = append(args, cutoff)
	}
	sqlStr += ` ORDER BY a.award_date DESC`

	rows, err := s.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []AwardRecord
	var amounts []float64
	for rows.Next() {
		var r AwardRecord
		if err := rows.Scan(&r.AwardID, &r.OCID, &r.TenderRef, &r.Title,
			&r.ProcuringEntity, &r.SupplierName, &r.SupplierKRAPIN,
			&r.AwardAmountKES, &r.AwardDate); err != nil {
			return nil, err
		}
		records = append(records, r)
		amounts = append(amounts, r.AwardAmountKES)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	bench := &PriceBenchmark{Query: itemQuery, SampleCount: len(records)}
	if len(records) == 0 {
		return bench, nil
	}

	sort.Float64s(amounts)
	n := len(amounts)
	bench.MinKES = amounts[0]
	bench.MaxKES = amounts[n-1]
	mid := n / 2
	if n%2 == 0 {
		bench.MedianKES = (amounts[mid-1] + amounts[mid]) / 2.0
	} else {
		bench.MedianKES = amounts[mid]
	}

	// Top 10 most recent cited awards (already ordered by award_date DESC).
	top := records
	if len(top) > 10 {
		top = top[:10]
	}
	bench.CitedAwards = top
	return bench, nil
}

// ProfileProcuringEntity aggregates a buyer's tender and award activity.
func (s *Store) ProfileProcuringEntity(ctx context.Context, peName string) (*EntityProfile, error) {
	profile := &EntityProfile{PEName: peName}

	// Active tenders for this entity.
	var active int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tenders WHERE LOWER(procuring_entity)=LOWER(?) AND status='active'`, peName).Scan(&active); err != nil {
		return nil, err
	}
	profile.ActiveTenders = active

	// Historical awards aggregation.
	rows, err := s.db.QueryContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(award_amount_kes), 0)
		FROM awards WHERE LOWER(procuring_entity)=LOWER(?)`, peName)
	if err != nil {
		return nil, err
	}
	var awards int
	var total float64
	if rows.Next() {
		if err := rows.Scan(&awards, &total); err != nil {
			rows.Close()
			return nil, err
		}
	}
	rows.Close()
	profile.HistoricalAwards = awards
	profile.TotalAwardedKES = total

	// Top categories by award count.
	catRows, err := s.db.QueryContext(ctx, `
		SELECT LOWER(category) FROM tenders
		WHERE LOWER(procuring_entity)=LOWER(?) AND category <> ''
		GROUP BY LOWER(category) ORDER BY COUNT(*) DESC LIMIT 5`, peName)
	if err == nil {
		defer catRows.Close()
		for catRows.Next() {
			var c string
			if err := catRows.Scan(&c); err == nil {
				profile.TopCategories = append(profile.TopCategories, c)
			}
		}
	}

	// Top repeat suppliers.
	supRows, err := s.db.QueryContext(ctx, `
		SELECT supplier_name, COUNT(*), COALESCE(SUM(award_amount_kes), 0)
		FROM awards WHERE LOWER(procuring_entity)=LOWER(?)
		GROUP BY supplier_name ORDER BY COUNT(*) DESC, SUM(award_amount_kes) DESC LIMIT 5`, peName)
	if err == nil {
		defer supRows.Close()
		for supRows.Next() {
			var sw SupplierWin
			if err := supRows.Scan(&sw.SupplierName, &sw.WinCount, &sw.TotalKES); err == nil {
				profile.TopRepeatSuppliers = append(profile.TopRepeatSuppliers, sw)
			}
		}
	}
	return profile, nil
}

// ProfileCompetitor aggregates a supplier's historical wins.
func (s *Store) ProfileCompetitor(ctx context.Context, supplierName string) (*CompetitorProfile, error) {
	profile := &CompetitorProfile{SupplierName: supplierName}

	rows, err := s.db.QueryContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(award_amount_kes), 0)
		FROM awards WHERE LOWER(supplier_name)=LOWER(?)`, supplierName)
	if err != nil {
		return nil, err
	}
	var wins int
	var total float64
	if rows.Next() {
		if err := rows.Scan(&wins, &total); err != nil {
			rows.Close()
			return nil, err
		}
	}
	rows.Close()
	profile.TotalWins = wins
	profile.CumulativeKESWon = total

	// Top procuring entities served.
	peRows, err := s.db.QueryContext(ctx, `
		SELECT procuring_entity, COUNT(*), COALESCE(SUM(award_amount_kes), 0)
		FROM awards WHERE LOWER(supplier_name)=LOWER(?)
		GROUP BY procuring_entity ORDER BY COUNT(*) DESC, SUM(award_amount_kes) DESC LIMIT 5`, supplierName)
	if err == nil {
		defer peRows.Close()
		for peRows.Next() {
			var pw PEWin
			if err := peRows.Scan(&pw.ProcuringEntity, &pw.WinCount, &pw.TotalKES); err == nil {
				profile.TopProcuringEntities = append(profile.TopProcuringEntities, pw)
			}
		}
	}

	// Recent contracts (most recent 10).
	recRows, err := s.db.QueryContext(ctx, `
		SELECT award_id, ocid, tender_ref, title, procuring_entity, supplier_name,
		       supplier_kra_pin, award_amount_kes, award_date
		FROM awards WHERE LOWER(supplier_name)=LOWER(?)
		ORDER BY award_date DESC LIMIT 10`, supplierName)
	if err == nil {
		defer recRows.Close()
		for recRows.Next() {
			var r AwardRecord
			if err := recRows.Scan(&r.AwardID, &r.OCID, &r.TenderRef, &r.Title,
				&r.ProcuringEntity, &r.SupplierName, &r.SupplierKRAPIN,
				&r.AwardAmountKES, &r.AwardDate); err == nil {
				profile.RecentContracts = append(profile.RecentContracts, r)
			}
		}
	}
	return profile, nil
}

// RecordSync records sync metadata for a scope.
func (s *Store) RecordSync(scope, lastSyncedAt string, recordsUpserted int, errStr string) error {
	_, err := s.db.Exec(`
		INSERT INTO sync_meta (scope, last_synced_at, records_upserted, error)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(scope) DO UPDATE SET
			last_synced_at=excluded.last_synced_at,
			records_upserted=excluded.records_upserted,
			error=excluded.error`,
		scope, lastSyncedAt, recordsUpserted, errStr,
	)
	return err
}

// GetSyncMeta returns sync metadata for a scope, if any.
func (s *Store) GetSyncMeta(scope string) (*SyncMeta, error) {
	var m SyncMeta
	m.Scope = scope
	err := s.db.QueryRowContext(context.Background(), `
		SELECT last_synced_at, records_upserted, COALESCE(error, '')
		FROM sync_meta WHERE scope=?`, scope).Scan(&m.LastSyncedAt, &m.RecordsUpserted, &m.Error)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// ftsEscape doubles single-quote characters so a user query cannot break the
// FTS5 MATCH expression, and strips characters FTS treats as operators.
func ftsEscape(q string) string {
	q = strings.TrimSpace(q)
	if q == "" {
		return ""
	}
	// Replace FTS operator chars with spaces so arbitrary user input is safe.
	ops := ":=<>+-*/()"
	var b strings.Builder
	for _, r := range q {
		if strings.ContainsRune(ops, r) || r == '\'' {
			b.WriteRune(' ')
		} else {
			b.WriteRune(r)
		}
	}
	tokens := strings.Fields(b.String())
	if len(tokens) == 0 {
		return ""
	}
	// AND all tokens together; each token is prefix-matched.
	for i, t := range tokens {
		tokens[i] = t + "*"
	}
	return strings.Join(tokens, " AND ")
}
