package middleware

import (
	"log/slog"
	"net/http"
	"runtime/debug"
)

// recoverer catches panics in downstream handlers, logs the stack trace and returns a 500 json error response
// net/http also catches panics but it closes the tcp conncetion without sending any status code
func Recoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// runs when the request handler exits
			defer func() {
				if err := recover(); err != nil {
					// dont do anything for intentionally aborted connections
					if err == http.ErrAbortHandler {
						panic(err)
					}

					logger.Error("panic recovered",
						slog.Any("panic", err),
						slog.String("request_id", GetRequestID(r.Context())),
						slog.String("method", r.Method),
						slog.String("path", r.URL.Path),
						slog.String("stack", string(debug.Stack())),
					)

					// setting the status first freezes any headers so set the headers first, then set the statuscode, then write the json body
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"error":"internal server error"}`))
				}
			}()

			next.ServeHTTP(w, r)
		})
	}
}
