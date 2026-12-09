package sqlitepath

import (
	"net/url"
	"path/filepath"
	"strings"
)

// URI encodes a literal filesystem path as a SQLite file URI. Callers may append
// connection options after the returned path.
func URI(path string) string {
	encoded := (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	// safety: an unescaped leading // would name a URI authority.
	if strings.HasPrefix(encoded, "//") {
		encoded = "%2F" + encoded[1:]
	}
	return "file:" + encoded
}
