// Command eink-c2 serves rendered pages to TRMNL devices over the BYOS API.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // gokrazy and scratch images have no zoneinfo

	"github.com/revan/eink-c2/internal/byos"
	"github.com/revan/eink-c2/internal/config"
	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/pages/all"
	"github.com/revan/eink-c2/internal/scheduler"
	"github.com/revan/eink-c2/internal/status"
)

func main() {
	configPath := flag.String("config", "eink-c2.hujson", "path to the config file")
	flag.Parse()
	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "eink-c2:", err)
		os.Exit(1)
	}
}

func run(configPath string) error {
	env := pages.Env{HTTP: pages.NewHTTPClient()}
	cfg, err := config.Load(configPath, all.Registry(), env)
	if err != nil {
		return err
	}

	st := status.NewStore(cfg.LowBatteryPercent)
	log := slog.New(st.LogHandler(slog.NewTextHandler(os.Stderr, nil), slog.LevelInfo))
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sched := scheduler.New(cfg, log)
	done := make(chan struct{})
	go func() {
		sched.Run(ctx)
		close(done)
	}()

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           byos.New(cfg, sched, st, log).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", cfg.Listen, "devices", len(cfg.Devices), "timezone", cfg.Location.String())

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done
	return nil
}
