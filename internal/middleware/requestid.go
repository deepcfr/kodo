// gives each incoming request an unique tracking id
package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
)

// avoid key collison, interface equality in go checks both type and value, so a private custom type guarantees no external package can accidentally overwrite the key
type ctxKey string

const requestIDKey ctxKey = "request_id"

// safely reads the request id from ctx (returns "" if missing)
func GetRequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// http.HandlerFunc converts our function so it satisfies http.Handler
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			b := make([]byte, 16)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}

		// set response header before next writes the body
		w.Header().Set("X-Request-ID", id)

		// context is immutable, create a child ctx and pass a shallow copy of r
		ctx := context.WithValue(r.Context(), requestIDKey, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
