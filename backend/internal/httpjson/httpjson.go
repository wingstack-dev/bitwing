// Package httpjson writes JSON responses the same way on every bitwing surface.
package httpjson

import (
	"encoding/json"
	"io"
	"net/http"
)

// Write encodes v as the response body with the given status. HTML escaping
// is off so a raw JSON payload crosses the wire with the bytes it was given.
func Write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = Encode(w, v)
}

// Encode writes v as JSON without HTML escaping, followed by a newline.
func Encode(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
