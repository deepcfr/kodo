package main

import (
	"log/slog"
	"net/http"

	"github.com/deepcfr/kodo/internal/config"
	"github.com/deepcfr/kodo/internal/handler"
	"github.com/deepcfr/kodo/internal/middleware"
)

func buildRoutes(cfg config.Config, logger *slog.Logger) http.Handler {
	// mux is go's built-in url router that matches the incoming http methods and url paths to the right handler function
	mux := http.NewServeMux()

	mux.HandleFunc("GET /livez", handler.Livez)
	mux.HandleFunc("GET /readyz", handler.Readyz)
	mux.HandleFunc("GET /health", handler.Health(cfg.Env))

	// logger is outside recoverer, recoverer logs the crash and logger logs the http access summary
	return middleware.Chain(mux, middleware.RequestID, middleware.Logger(logger), middleware.Recoverer(logger))
}
