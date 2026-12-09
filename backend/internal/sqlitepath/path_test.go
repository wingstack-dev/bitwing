package sqlitepath

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestURIKeepsPathOutOfAuthorityAndOptions(t *testing.T) {
	for _, path := range []string{"relative.db", "dir/ledger #?%23 &日本語.db", "/tmp/ledger.db", "//server/share/ledger #.db", `C:\dir\ledger.db`, `\\server\share\ledger #?.db`} {
		encoded := URI(path)
		parsed, err := url.Parse(encoded)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Scheme != "file" || parsed.Host != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			t.Fatalf("path %q became URI components: %+v", path, parsed)
		}
		decoded, err := url.PathUnescape(strings.TrimPrefix(encoded, "file:"))
		if err != nil || decoded != filepath.ToSlash(path) {
			t.Fatalf("path %q decoded as %q: %v", path, decoded, err)
		}
	}
}
