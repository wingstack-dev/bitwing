package main

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/docs"
)

// TestDocsListingCarriesNoBody, and the checks below it, run the command rather
// than docsIndex: the helper being correct proves nothing about which renderer
// the JSON path calls.
func TestDocsListingCarriesNoBody(t *testing.T) {
	out := mustRunCLI(t, docsCmd(), "-o", "json")

	records := decodeNDJSON[map[string]any](t, out)
	if len(records) != len(docs.Pages()) {
		t.Fatalf("listing has %d records, want one per page (%d)", len(records), len(docs.Pages()))
	}
	for i, rec := range records {
		keys := make([]string, 0, len(rec))
		for k := range rec {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if got, want := strings.Join(keys, ","), "blurb,slug,title"; got != want {
			t.Errorf("record %d has fields %q, want %q", i, got, want)
		}
	}

	// safety: the keys could be renamed and the bodies still ride along, so check
	// the bytes as well as the shape.
	for _, p := range docs.Pages() {
		body := strings.TrimSpace(p.Body)
		if body == "" {
			t.Fatalf("page %q has an empty body; this check reads nothing", p.Slug)
		}
		if probe := bodyProbe(body, p.Blurb); probe != "" && strings.Contains(out, probe) {
			t.Errorf("the listing carries page %q's body: found %q in it", p.Slug, probe)
		}
	}
}

// The bound is loose on purpose: adding a page must not fail this, but
// re-admitting the bodies must.
func TestDocsListingIsAFractionOfTheCorpus(t *testing.T) {
	out := mustRunCLI(t, docsCmd(), "-o", "json")
	corpus := 0
	for _, p := range docs.Pages() {
		corpus += len(p.Body)
	}
	if corpus == 0 {
		t.Fatal("the embedded pages have no bodies; this check proves nothing")
	}
	if limit := corpus / 5; len(out) > limit {
		t.Errorf("the listing is %d bytes against a %d-byte corpus, over the %d-byte bound; "+
			"an index that approaches the size of what it indexes is the corpus",
			len(out), corpus, limit)
	}
}

// The pretty renderer decides what earns a line; the JSON path emits the fields
// it shows rather than re-deciding.
func TestDocsListingJSONMatchesThePrettyIndex(t *testing.T) {
	pretty := mustRunCLI(t, docsCmd(), "-o", "pretty")
	records := decodeNDJSON[docsIndexJSON](t, mustRunCLI(t, docsCmd(), "-o", "json"))

	for _, rec := range records {
		if rec.Slug == "" || rec.Title == "" || rec.Blurb == "" {
			t.Errorf("index record is hollow: %+v", rec)
			continue
		}
		for label, value := range map[string]string{"slug": rec.Slug, "title": rec.Title, "blurb": rec.Blurb} {
			if !strings.Contains(pretty, value) {
				t.Errorf("JSON record for %q carries a %s the pretty index does not show: %q",
					rec.Slug, label, value)
			}
		}
	}
}

// The index may drop bodies only because one page stays reachable in full by
// slug, in both output modes.
func TestDocsPageReadStillCarriesTheBody(t *testing.T) {
	for _, want := range docs.Pages() {
		t.Run(want.Slug, func(t *testing.T) {
			var got struct {
				Text string `json:"text"`
			}
			line := mustRunCLI(t, docsCmd(), want.Slug, "-o", "json")
			if err := json.Unmarshal([]byte(line), &got); err != nil {
				t.Fatalf("read %q as JSON: %v\n%s", want.Slug, err, line)
			}
			if got.Text != want.Body {
				t.Errorf("read %q returned %d body bytes, want %d", want.Slug, len(got.Text), len(want.Body))
			}

			if plain := mustRunCLI(t, docsCmd(), want.Slug, "-o", "pretty"); plain != want.Body {
				t.Errorf("read %q on a terminal returned %d bytes, want the %d-byte body",
					want.Slug, len(plain), len(want.Body))
			}
		})
	}
}

// Returns prose from the middle of a page body, long enough that finding it in
// the listing means the body is there rather than a phrase shared with a blurb.
func bodyProbe(body, blurb string) string {
	var candidates []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < 60 || strings.HasPrefix(line, "#") {
			continue
		}
		// safety: the blurb is drawn from the body and is allowed on an index line.
		if blurb != "" && strings.Contains(blurb, stripMarkers(line)) {
			continue
		}
		candidates = append(candidates, line)
	}
	if len(candidates) == 0 {
		return ""
	}
	return candidates[len(candidates)/2]
}

// Mirrors the blurb's inline-markdown stripping so the two can be compared.
func stripMarkers(s string) string {
	return strings.NewReplacer("**", "", "`", "").Replace(s)
}
