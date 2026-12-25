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

	sy := syncer.New(syncer.WithStore(st))
	p := parser.New()

	srv := mcpserver.New(st, sy, p)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("ppip-intel-mcp v%s starting (cache: %s)", version, dbDir)
	if err := srv.ServeStdio(ctx); err != nil {
		log.Fatalf("mcp server error: %v", err)
	}
}
