package app

import (
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/docs"
)

// TestDocsRouteServesPagesNotAShell reads bodies, never status codes alone: a
// router answering every unmatched path with an application shell returns 200
// for `/docs`, `/`, and `/docs?p=nonsense` alike, so a status-only test would
// pass with the docs route deleted.
func TestDocsRouteServesPagesNotAShell(t *testing.T) {
	ts := newTestServer(t)
	pages := docs.Pages()
	if len(pages) < 2 {
		t.Fatal("fewer than two pages embedded; the distinct-body check proves nothing")
	}

	body := func(path string) (int, string) {
		t.Helper()
		resp, err := ts.Client().Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return resp.StatusCode, string(b)
	}
	digest := func(s string) string {
		sum := md5.Sum([]byte(s))
		return hex.EncodeToString(sum[:])
	}

	t.Run("the index lists every page", func(t *testing.T) {
		code, got := body("/docs")
		if code != http.StatusOK {
			t.Fatalf("status %d, want 200", code)
		}
		for _, p := range pages {
			if !strings.Contains(got, "?p="+p.Slug) {
				t.Errorf("the index does not link page %q", p.Slug)
			}
		}
	})

	t.Run("each page carries its own heading", func(t *testing.T) {
		for _, p := range pages {
			code, got := body("/docs?p=" + p.Slug)
			if code != http.StatusOK {
				t.Errorf("%s: status %d, want 200", p.Slug, code)
				continue
			}
			if !strings.Contains(got, "<h1>"+p.Title+"</h1>") {
				t.Errorf("%s: the response does not render %q as its heading", p.Slug, p.Title)
			}
		}
	})

	// safety: a shell answers every slug with the same bytes, so distinct
	// digests are what separates serving documents from serving one page under
	// N names.
	t.Run("different slugs return different documents", func(t *testing.T) {
		seen := map[string]string{}
		for _, p := range pages {
			_, got := body("/docs?p=" + p.Slug)
			d := digest(got)
			if other, dup := seen[d]; dup {
				t.Errorf("pages %q and %q return byte-identical bodies (%s)", other, p.Slug, d)
			}
			seen[d] = p.Slug
		}
	})

	t.Run("an unknown slug is a 404", func(t *testing.T) {
		code, got := body("/docs?p=nope")
		if code != http.StatusNotFound {
			t.Errorf("status %d, want 404", code)
		}
		if strings.Contains(got, "<h1>"+pages[0].Title+"</h1>") {
			t.Errorf("the unknown-slug response carries page %q, so it is answering everything alike",
				pages[0].Slug)
		}
	})

	t.Run("the root and the docs index are different bytes", func(t *testing.T) {
		_, index := body("/docs")
		_, root := body("/")
		if digest(root) == digest(index) {
			t.Errorf("/ and /docs return the same bytes (%s), so one route is answering both",
				digest(root))
		}
	})

	t.Run("an unrelated path is not the docs page", func(t *testing.T) {
		code, got := body("/no-such-route")
		if code == http.StatusOK {
			t.Errorf("status %d for an unrouted path, want a failure status", code)
		}
		if strings.Contains(got, "<h1>"+pages[0].Title+"</h1>") {
			t.Error("an unrouted path returns the docs page, so the router answers everything alike")
		}
	})
}

// The docs share the ledger's listener, so a token-gated server that let /docs
// through would publish them to anyone who can reach the protected port.
func TestDocsRouteSitsBehindTheAPIToken(t *testing.T) {
	ts := newTokenServer(t, "s3cret")
	resp, err := ts.Client().Get(ts.URL + "/docs")
	if err != nil {
		t.Fatalf("GET /docs: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d, want 401 without the token", resp.StatusCode)
	}
}
