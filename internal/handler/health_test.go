package handler

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthHandlers(t *testing.T) {
	tests := []struct {
		name string
		// what changes from case to case
		handler http.HandlerFunc
		target  string
		// expected outputs
		wantStatus int
		wantBody   map[string]string
	}{
		{
			name:       "livez returns 200 alive",
			handler:    Livez,
			target:     "/livez",
			wantStatus: http.StatusOK,
			wantBody:   map[string]string{"status": "alive"},
		},
		{
			name:       "readyz returns 200 ready",
			handler:    Readyz,
			target:     "/readyz",
			wantStatus: http.StatusOK,
			wantBody:   map[string]string{"status": "ready"},
		},
		{
			name:       "health returns 200 ok with env",
			handler:    Health("dev"),
			target:     "/api/v1/health",
			wantStatus: http.StatusOK,
			wantBody: map[string]string{
				"status": "ok",
				"env":    "dev",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// creates a fake *http.Request
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)

			// creates a fake http.ResponseWriter
			rec := httptest.NewRecorder()

			tc.handler(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}

			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}

			var got map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("unmarshal response body: %v", err)
			}

			if !maps.Equal(got, tc.wantBody) {
				t.Errorf("body = %v, want %v", got, tc.wantBody)
			}
		})
	}
}
