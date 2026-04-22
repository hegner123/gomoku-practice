package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gomoku-practice/internal/ai"
	"gomoku-practice/internal/db"
)

//go:embed static
var staticFS embed.FS

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	dbFlag := flag.String("db", "", "sqlite db path (default: $HOME/.local/share/gomoku-practice/gomoku.db)")
	migrateCmd := flag.String("migrate", "", "run migration command (up|down|status|reset|version) and exit")
	aiCacheSize := flag.Int("ai-cache-size", ai.DefaultCacheSize, "max engines cached in-memory for AI games")
	flag.Parse()

	dbPath := *dbFlag
	if dbPath == "" {
		p, err := defaultDBPath()
		if err != nil {
			slog.Error("resolve db path", "err", err)
			os.Exit(1)
		}
		dbPath = p
	}

	initCtx, initCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer initCancel()

	database, err := openDB(initCtx, dbPath)
	if err != nil {
		slog.Error("open db", "err", err, "path", dbPath)
		os.Exit(1)
	}
	defer func() {
		if cerr := database.Close(); cerr != nil {
			slog.Error("close db", "err", cerr)
		}
	}()

	if *migrateCmd != "" {
		if err := runMigrateCommand(database, *migrateCmd); err != nil {
			slog.Error("migrate", "cmd", *migrateCmd, "err", err)
			os.Exit(1)
		}
		return
	}

	if err := migrateUp(database); err != nil {
		slog.Error("auto-migrate", "err", err)
		os.Exit(1)
	}

	queries := db.New(database)
	adapter := ai.NewAdapter(database, queries, *aiCacheSize)
	handler, err := buildHandler(database, queries, adapter)
	if err != nil {
		slog.Error("build handler", "err", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	slog.Info("starting", "addr", srv.Addr, "db", dbPath)
	if err := runServer(srv); err != nil {
		slog.Error("server error", "err", err)
		os.Exit(1)
	}
}

func buildHandler(database *sql.DB, queries *db.Queries, adapter *ai.Adapter) (http.Handler, error) {
	staticSub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(staticSub)))
	mux.HandleFunc("/health", healthHandler(database))
	registerShapeRoutes(mux, queries)
	registerGameRoutes(mux, queries)
	registerAIRoutes(mux, adapter)
	return mux, nil
}

func healthHandler(database *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := database.PingContext(ctx); err != nil {
			slog.Error("health ping", "err", err)
			http.Error(w, "db unhealthy", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte("ok")); err != nil {
			slog.Error("health write", "err", err)
		}
	}
}

func runServer(srv *http.Server) error {
	shutdownDone := make(chan error, 1)
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		sig := <-sigCh
		slog.Info("shutdown signal", "signal", sig.String())

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		shutdownDone <- srv.Shutdown(ctx)
	}()

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if err := <-shutdownDone; err != nil {
		return err
	}
	return nil
}
