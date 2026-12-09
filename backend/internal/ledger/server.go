package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/httpjson"
)

// ServerOptions tunes Handler.
type ServerOptions struct {
	// RoutesAway reports whether this machine forwards its own ledger
	// operations elsewhere. A forwarded call arriving at such a machine is
	// refused rather than forwarded again.
	RoutesAway func() bool
}

// Handler serves every generated operation as POST PathPrefix/<Name>, JSON in
// and JSON out. Mount it at PathPrefix behind the API's own authentication.
func Handler(l Ledger, opts ServerOptions) http.Handler {
	mux := http.NewServeMux()
	for name, build := range operations {
		mux.Handle("POST "+PathPrefix+"/"+name, build(l))
	}
	mux.HandleFunc(PathPrefix+"/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, PathPrefix+"/")
		if _, known := operations[name]; known {
			writeError(w, &Error{Kind: KindInvalid, Message: fmt.Sprintf("%s is POST only", name)})
			return
		}
		writeError(w, &Error{Kind: KindNotFound, Message: fmt.Sprintf("no ledger operation %q on this server", name)})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if from := r.Header.Get(RoutedFromHeader); from != "" && opts.RoutesAway != nil && opts.RoutesAway() {
			writeError(w, &Error{Kind: KindRoutingLoop, Message: fmt.Sprintf(
				"routing loop: %s sent this ledger operation here, but this machine routes ledger operations elsewhere. "+
					"Neither side holds the ledger; take it with bitwing switch --profile local on the machine that should.", from)})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// serve adapts one operation to HTTP. Unknown request fields are rejected so a
// newer client's field is a loud error rather than a silently ignored one.
func serve[Req, Resp any](l Ledger, op func(Ledger, context.Context, Req) (Resp, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req Req
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeError(w, Invalid(fmt.Errorf("decode request: %w", err)))
			return
		}
		resp, err := op(l, r.Context(), req)
		if err != nil {
			writeError(w, err)
			return
		}
		httpjson.Write(w, http.StatusOK, resp)
	}
}

func writeError(w http.ResponseWriter, err error) {
	kind := KindOf(err)
	var e *Error
	if !errors.As(err, &e) {
		e = &Error{Kind: kind, Message: err.Error()}
	}
	httpjson.Write(w, statusOf(kind), Error{Kind: kind, Message: e.Message})
}
