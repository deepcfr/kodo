package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
)

// limit body size to 1mb
const maxJSONBodyBytes = 1024 * 1024

// we will encode json before calling w.WriteHeader(Status), because if we call it first and encoding fails. http headers are already sent on the wire and we cant change the status anymore

// encoding = go struct/map -> json bytes
// decoding = json bytes -> go struct
func WriteJSON(w http.ResponseWriter, status int, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		slog.Error("failed to marshal json", "err", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"internal server error"}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(b); err != nil {
		slog.Error("failed to write response", "err", err)
	}
}

func WriteError(w http.ResponseWriter, status int, msg string) {
	WriteJSON(w, status, map[string]string{"error": msg})
}

// dst -> where go puts the parsed data
// var body CreateMonitorReq
// err := ReadJSON(w, r, &body)
func ReadJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	defer r.Body.Close()

	// limit the size of the incoming request
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields() // reject extra keys/typos

	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("decode json: %w", err)
	}

	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("body must contain a single json object")
	}

	return nil
}
