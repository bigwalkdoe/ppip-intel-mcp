package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/bigwalkdoe/ppip-intel-mcp/internal/mcpserver"
	"github.com/bigwalkdoe/ppip-intel-mcp/internal/parser"
	"github.com/bigwalkdoe/ppip-intel-mcp/internal/store"
	"github.com/bigwalkdoe/ppip-intel-mcp/internal/syncer"
)

// version is overridden at build time with -ldflags -X main.version=...
var version = "dev"

func main() {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		cacheDir = os.TempDir()
	}
	dbDir := filepath.Join(cacheDir, "ppip-intel-mcp")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		log.Fatalf("failed to create cache dir: %v", err)
	}

	st, err := store.Open(filepath.Join(dbDir, "ppip.db"))
	if err != nil {
		log.Fatalf("failed to open sqlite store: %v", err)
	}
	defer st.Close()

	opts := []syncer.Option{syncer.WithStore(st)}
	if base := os.Getenv("PPIP_BASE_URL"); base != "" {
		opts = append(opts, syncer.WithBaseURL(base))
	}
	if os.Getenv("PPIP_INSECURE_SKIP_TLS") == "1" {
		opts = append(opts, syncer.WithInsecureSkipTLS())
		log.Printf("ppip-intel-mcp: WARNING TLS certificate verification disabled (PPIP_INSECURE_SKIP_TLS=1)")
	}
	// Auth (configure via env; never logged). Priority: bearer > basic > cookie.
	if token := os.Getenv("PPIP_BEARER_TOKEN"); token != "" {
		opts = append(opts, syncer.WithBearerToken(token))
		log.Printf("ppip-intel-mcp: auth configured (bearer token)")
	} else if user, pass := os.Getenv("PPIP_BASIC_USER"), os.Getenv("PPIP_BASIC_PASS"); user != "" || pass != "" {
		opts = append(opts, syncer.WithBasicAuth(user, pass))
		log.Printf("ppip-intel-mcp: auth configured (basic)")
	} else if cookie := os.Getenv("PPIP_COOKIE"); cookie != "" {
		opts = append(opts, syncer.WithCookieHeader(cookie))
		if xsrf := os.Getenv("PPIP_XSRF_TOKEN"); xsrf != "" {
			opts = append(opts, syncer.WithXSRFToken(xsrf))
		}
		log.Printf("ppip-intel-mcp: auth configured (cookie session)")
	} else {
		log.Printf("ppip-intel-mcp: no auth configured (set PPIP_BEARER_TOKEN, PPIP_BASIC_USER/PASS, or PPIP_COOKIE)")
	}

	sy := syncer.New(opts...)
	p := parser.New()

	srv := mcpserver.New(st, sy, p)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("ppip-intel-mcp v%s starting (cache: %s)", version, dbDir)
	if err := srv.ServeStdio(ctx); err != nil {
		log.Fatalf("mcp server error: %v", err)
	}
}
