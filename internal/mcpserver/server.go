package mcpserver

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/bigwalkdoe/ppip-intel-mcp/internal/parser"
	"github.com/bigwalkdoe/ppip-intel-mcp/internal/store"
	"github.com/bigwalkdoe/ppip-intel-mcp/internal/syncer"
	mcp "github.com/mark3labs/mcp-go/mcp"
	serverpkg "github.com/mark3labs/mcp-go/server"
)

// Server wraps the MCP server and the backing store/syncer/parser.
type Server struct {
	mcpServer *serverpkg.MCPServer
	store     *store.Store
	syncer    *syncer.Syncer
	parser    *parser.Parser
}

// New builds the MCP server and registers every tool.
func New(st *store.Store, sy *syncer.Syncer, p *parser.Parser) *Server {
	srv := serverpkg.NewMCPServer("ppip-intel-mcp", "0.1.0")

	s := &Server{mcpServer: srv, store: st, syncer: sy, parser: p}

	registerSearchActiveTenders(srv, st)
	registerBenchmarkAwardPrices(srv, st)
	registerProfileProcuringEntity(srv, st)
	registerProfileCompetitor(srv, st)
	registerGetTenderRequirements(srv, st, p)
	registerSyncPPIPIndex(srv, sy, st)

	return s
}

// ServeStdio runs the MCP server over stdio (blocking until the context ends).
func (s *Server) ServeStdio(ctx context.Context) error {
	return serverpkg.ServeStdio(s.mcpServer)
}

// ---------- helpers ----------

func jsonResult(v interface{}) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func getInt(args map[string]any, name string, def int) int {
	if v, ok := args[name]; ok {
		switch tv := v.(type) {
		case float64:
			return int(tv)
		case string:
			if n, err := strconv.Atoi(tv); err == nil {
				return n
			}
		case int:
			return tv
		}
	}
	return def
}

func getString(args map[string]any, name, def string) string {
	if v, ok := args[name]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return def
}

func getBool(args map[string]any, name string, def bool) bool {
	if v, ok := args[name]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return def
}

// ---------- tool: search_active_tenders ----------

func registerSearchActiveTenders(srv *serverpkg.MCPServer, st *store.Store) {
	tool := mcp.NewTool("search_active_tenders",
		mcp.WithDescription("Search active Kenya PPIP tenders with EAT deadline countdowns and AGPO filtering."),
		mcp.WithString("query",
			mcp.Description("Keywords matched against title, buyer, and category (e.g. 'pharmaceuticals', 'solar', 'ICT equipment')")),
		mcp.WithString("category",
			mcp.Description("Goods, Works, Non-Consultancy, or Consultancy")),
		mcp.WithBoolean("agpo_only",
			mcp.Description("Filter strictly to Youth, Women, or PWD reserved tenders")),
		mcp.WithNumber("closing_within_days",
			mcp.Description("Only show tenders closing within N days from now")),
		mcp.WithNumber("limit",
			mcp.Description("Max results to return (1-25, default 10)"),
			mcp.DefaultNumber(10)),
	)
	srv.AddTool(tool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := request.GetArguments()
		query := getString(args, "query", "")
		category := getString(args, "category", "")
		agpoOnly := getBool(args, "agpo_only", false)
		closingWithinDays := getInt(args, "closing_within_days", 0)
		limit := getInt(args, "limit", 10)
		if limit < 1 {
			limit = 10
		}
		if limit > 25 {
			limit = 25
		}

		tenders, err := st.SearchActiveTenders(ctx, query, category, agpoOnly, closingWithinDays, limit)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("search failed", err), nil
		}

		out := map[string]any{
			"count":          len(tenders),
			"currency":       "KES",
			"timezone":       "Africa/Nairobi (UTC+3)",
			"cache_status":   "local sqlite cache",
			"active_tenders": tenders,
		}
		text, err := jsonResult(out)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("encode response", err), nil
		}
		return mcp.NewToolResultText(text), nil
	})
}

// ---------- tool: benchmark_award_prices ----------

func registerBenchmarkAwardPrices(srv *serverpkg.MCPServer, st *store.Store) {
	tool := mcp.NewTool("benchmark_award_prices",
		mcp.WithDescription("Benchmark historical Kenya PPIP/OCDS awarded contract values in KES with OCID citations."),
		mcp.WithString("item_query",
			mcp.Required(),
			mcp.Description("Item or service keywords to benchmark (e.g. 'laptop computers', 'solar streetlights')")),
		mcp.WithString("procuring_entity",
			mcp.Description("Optional ministry, county, or parastatal filter")),
		mcp.WithNumber("lookback_months",
			mcp.Description("How far back to search for awards (default 24, max 120)"),
			mcp.DefaultNumber(24)),
	)
	srv.AddTool(tool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := request.GetArguments()
		itemQuery := getString(args, "item_query", "")
		if itemQuery == "" {
			return mcp.NewToolResultError("item_query is required"), nil
		}
		peFilter := getString(args, "procuring_entity", "")
		lookbackMonths := getInt(args, "lookback_months", 24)
		if lookbackMonths < 1 {
			lookbackMonths = 24
		}
		if lookbackMonths > 120 {
			lookbackMonths = 120
		}

		res, err := st.BenchmarkAwards(ctx, itemQuery, peFilter, lookbackMonths)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("benchmark failed", err), nil
		}
		text, err := jsonResult(res)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("encode response", err), nil
		}
		return mcp.NewToolResultText(text), nil
	})
}

// ---------- tool: profile_procuring_entity ----------

func registerProfileProcuringEntity(srv *serverpkg.MCPServer, st *store.Store) {
	tool := mcp.NewTool("profile_procuring_entity",
		mcp.WithDescription("Analyze a Kenyan procuring entity's buying habits from cached PPIP/OCDS data."),
		mcp.WithString("pe_name",
			mcp.Required(),
			mcp.Description("Ministry, county, or parastatal name (e.g. 'Ministry of Health', 'Kenya Power')")),
	)
	srv.AddTool(tool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := request.GetArguments()
		peName := getString(args, "pe_name", "")
		if peName == "" {
			return mcp.NewToolResultError("pe_name is required"), nil
		}

		profile, err := st.ProfileProcuringEntity(ctx, peName)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("profile failed", err), nil
		}
		text, err := jsonResult(profile)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("encode response", err), nil
		}
		return mcp.NewToolResultText(text), nil
	})
}

// ---------- tool: profile_competitor ----------

func registerProfileCompetitor(srv *serverpkg.MCPServer, st *store.Store) {
	tool := mcp.NewTool("profile_competitor",
		mcp.WithDescription("Track a rival supplier's historical wins and pricing from cached PPIP/OCDS data."),
		mcp.WithString("supplier_name",
			mcp.Required(),
			mcp.Description("Supplier or firm name to profile")),
	)
	srv.AddTool(tool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := request.GetArguments()
		supplierName := getString(args, "supplier_name", "")
		if supplierName == "" {
			return mcp.NewToolResultError("supplier_name is required"), nil
		}

		profile, err := st.ProfileCompetitor(ctx, supplierName)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("profile failed", err), nil
		}
		text, err := jsonResult(profile)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("encode response", err), nil
		}
		return mcp.NewToolResultText(text), nil
	})
}

// ---------- tool: get_tender_requirements ----------

func registerGetTenderRequirements(srv *serverpkg.MCPServer, st *store.Store, p *parser.Parser) {
	tool := mcp.NewTool("get_tender_requirements",
		mcp.WithDescription("Parse an attached tender PDF into a compliance checklist (KRA TCC, CR12, bid security, NCA/PPB/EPRA class, site visit)."),
		mcp.WithString("ocid",
			mcp.Required(),
			mcp.Description("OCDS tender OCID whose attached document should be parsed")),
		mcp.WithString("document_url",
			mcp.Description("Direct PDF/DOCX URL to parse, used when the tender's cached attachments are not enough")),
	)
	srv.AddTool(tool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := request.GetArguments()
		ocid := getString(args, "ocid", "")
		documentURL := getString(args, "document_url", "")
		if ocid == "" && documentURL == "" {
			return mcp.NewToolResultError("ocid or document_url is required"), nil
		}

		result, err := p.ExtractRequirements(ctx, ocid, documentURL)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("requirements extraction failed", err), nil
		}
		text, err := jsonResult(result)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("encode response", err), nil
		}
		return mcp.NewToolResultText(text), nil
	})
}

// ---------- tool: sync_ppip_index ----------

func registerSyncPPIPIndex(srv *serverpkg.MCPServer, sy *syncer.Syncer, st *store.Store) {
	tool := mcp.NewTool("sync_ppip_index",
		mcp.WithDescription("Incrementally sync active tenders and/or OCDS award releases from tenders.go.ke into the local cache."),
		mcp.WithString("scope",
			mcp.Description("Sync scope: 'active', 'awards', or 'all' (default 'all')"),
			mcp.DefaultString("all"), mcp.Enum("active", "awards", "all")),
		mcp.WithBoolean("force",
			mcp.Description("Force a full re-fetch instead of incremental")),
	)
	srv.AddTool(tool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := request.GetArguments()
		scope := getString(args, "scope", "all")
		force := getBool(args, "force", false)

		res, err := sy.Sync(ctx, scope, force)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("sync failed", err), nil
		}
		// Persist sync metadata for client introspection.
		_ = st.RecordSync(scope, res.LastSyncedAt, res.RecordsUpserted, res.Error)

		text, err := jsonResult(res)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("encode response", err), nil
		}
		return mcp.NewToolResultText(text), nil
	})
}
