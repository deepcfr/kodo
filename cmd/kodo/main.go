package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/deepcfr/kodo/internal/config"
)

func main() {
	// os.Exit(1) terminates the programm immediately without running any defer statements
	// so we put the startup code in run() so that all defer calls can run cleanly
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "kodo: %v\n", err)

		os.Exit(1)
	}

}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger := newLogger(cfg)

	srv := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.Port),
		Handler:      buildRoutes(cfg, logger),
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
		IdleTimeout:  cfg.IdleTimeout,
	}

	// graceful shutdown

	// ctrl+c
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)

	// srv.ListenAndServe() is a blocking operation so put it in a separate goroutine
	go func() {
		logger.Info("server starting", slog.String("addr", srv.Addr), slog.String("env", cfg.Env))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			// put the error in the buffered channel and move on, dont wait
			errCh <- err
		}
	}()

	// pause the run() goroutine until either <-errCh gets an error or ctx.Done() closes
	select {
	case err := <-errCh:
		return fmt.Errorf("server error: %w", err)
	// ctx.Done() returns an empty channel = chan struct{}, it never sends data, it only signals by being closed
	// while the server is running the channel is open and empty, it blocks run()
	// the moment ctrl+c cancels ctx, the channel is closed and recieving from a closed channel immediately unblock run()
	case <-ctx.Done():
		logger.Info("shutdown signal recieved")
	}

	// create an another ctx for finishing the active requests
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}

	return nil
}

func newLogger(cfg config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}

	// log texts for local dev and json objects in prod
	if cfg.Env == "prod" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}

	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}
