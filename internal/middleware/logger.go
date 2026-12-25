package middleware

import (
	"log/slog"
	"net/http"
	"time"
)

// ResponseWriter doesnt have any status getter, so we save the status code in a struct for the logger
// http.ResponseWriter is embedded here, so its a valid ResponseWriter that can be used in next.ServeHTTP
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

// override the embedded http.ResponseWriter's  WriteHeader
func (s *statusRecorder) WriteHeader(code int) {
	if s.wroteHeader {
		return
	}
	s.wroteHeader = true
	s.status = code                    // capture the status code for logger
	s.ResponseWriter.WriteHeader(code) // forward to the real ResponseWriter
}

func (s *statusRecorder) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

func Logger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			logger.Info("http request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", rec.status),
				slog.Duration("duration", time.Since(start)),
			)
		})
	}
}
