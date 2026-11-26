package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gondolier-operator/pkg/k8s"
	"gondolier-operator/pkg/reconciler"
)

const version = "0.1.0"

func main() {
	var (
		namespace   = flag.String("namespace", os.Getenv("WATCH_NAMESPACE"), "namespace to watch (empty for all namespaces)")
		resync      = flag.Duration("resync", 15*time.Second, "reconciliation interval")
		healthAddr  = flag.String("health-addr", ":8081", "address for /healthz and /readyz probes")
		showVersion = flag.Bool("version", false, "print operator version and exit")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("gondolier-operator %s\n", version)
		return
	}

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	cli, err := k8s.NewClient(k8s.Config{})
	if err != nil {
		slog.Error("failed to initialize kubernetes client", "err", err)
		os.Exit(1)
	}
	rec := reconciler.New(cli)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	probeSrv := &http.Server{
		Addr:              *healthAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		slog.Info("starting operator probe server", "addr", *healthAddr)
		if err := probeSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("probe server error", "err", err)
		}
	}()

	slog.Info("gondolier-operator started", "version", version, "namespace", *namespace, "resync", resync.String())
	if err := rec.ReconcileAll(ctx, *namespace); err != nil {
		slog.Warn("initial reconcile error", "err", err)
	}

	ticker := time.NewTicker(*resync)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			slog.Info("shutting down gondolier-operator...")
			sdCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = probeSrv.Shutdown(sdCtx)
			return
		case <-ticker.C:
			if err := rec.ReconcileAll(ctx, *namespace); err != nil {
				slog.Warn("reconcile tick error", "err", err)
			}
		}
	}
}
