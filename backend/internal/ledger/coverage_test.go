package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// A method added to Ledger without regenerating, or a generated entry that
// outlived its method, fails here as well as in the pre-commit generator check.
func TestEveryLedgerMethodIsGeneratedAndServed(t *testing.T) {
	iface := reflect.TypeOf((*Ledger)(nil)).Elem()
	declared := map[string]bool{}
	for i := 0; i < iface.NumMethod(); i++ {
		if name := iface.Method(i).Name; name != "Close" {
			declared[name] = true
		}
	}
	if len(declared) == 0 {
		t.Fatal("Ledger declares no operations; the gate would pass vacuously")
	}
	listed := map[string]bool{}
	for _, name := range Methods {
		listed[name] = true
	}
	for name := range declared {
		if !listed[name] {
			t.Errorf("%s is on Ledger but not in the generated method list; run go generate ./internal/ledger", name)
		}
		if _, ok := operations[name]; !ok {
			t.Errorf("%s has no generated server operation", name)
		}
	}
	for name := range listed {
		if !declared[name] {
			t.Errorf("generated %s is no longer on Ledger", name)
		}
	}
}

// Every operation must be reachable over the wire with a well-formed request,
// even an empty one: the answer may be a classified error, never an unknown
// route or a panic.
func TestEveryOperationAnswersAnEmptyRequest(t *testing.T) {
	s, err := work.Open(context.Background(), t.TempDir()+"/ledger.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	srv := httptest.NewServer(Handler(NewLocal(s), ServerOptions{}))
	t.Cleanup(srv.Close)
	for _, name := range Methods {
		resp, err := http.Post(srv.URL+PathPrefix+"/"+name, "application/json", bytes.NewReader([]byte("{}")))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound && strings.Contains(string(body), "no ledger operation") {
			t.Errorf("%s is listed but not routed", name)
		}
		if resp.StatusCode >= 500 {
			t.Errorf("%s answered %d to an empty request: %s", name, resp.StatusCode, body)
		}
		if !json.Valid(body) {
			t.Errorf("%s answered non-JSON: %s", name, body)
		}
	}
}
