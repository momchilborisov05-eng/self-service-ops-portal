// Command api serves the Ops Portal API. It reads its configuration from the
// environment (see internal/config) and stops cleanly on Ctrl+C or SIGTERM.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/app"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/config"
)

const shutdownTimeout = 10 * time.Second

func main() {
	os.Exit(run())
}

// run returns the exit code: 0 after a clean stop by signal, 1 when the
// configuration is invalid or the API cannot start or serve.
func run() int {
	cfg, err := config.FromEnv(os.Getenv)
	if err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("invalid configuration", "err", err.Error())
		return 1
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	log.Info("configuration", "config", cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		log.Error("listen", "addr", cfg.Addr, "err", err.Error())
		return 1
	}
	a, err := app.New(ctx, cfg, log, nil)
	if err != nil {
		ln.Close()
		log.Error("start", "err", err.Error())
		return 1
	}
	log.Info("listening", "addr", ln.Addr().String())

	var wg sync.WaitGroup
	if cfg.PollerEnabled {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.Poller.Run(ctx)
		}()
	}

	srv := &http.Server{
		Handler:           a.Handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	code := 0
	select {
	case err := <-errc:
		log.Error("serve", "err", err.Error())
		code = 1
		stop()
	case <-ctx.Done():
		log.Info("shutting down")
	}

	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("shutdown", "err", err.Error())
		srv.Close()
		code = 1
	}
	pollerDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(pollerDone)
	}()
	select {
	case <-pollerDone:
	case <-sctx.Done():
		log.Error("shutdown: the poller did not stop in time")
		code = 1
	}
	return code
}
