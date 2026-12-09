// Package ledgerproxy serves a remote bitwing API on loopback for a browser
// that cannot carry the bearer token itself. The dashboard keeps opening at
// its usual local address; the credential stays in this process.
package ledgerproxy

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"

	"github.com/wingstack-dev/bitwing/backend/internal/httpjson"
)

// Options configures Handler.
type Options struct {
	// Remote is the scheme and host of the API being served, for example
	// http://desktop:3201. Its path is ignored.
	Remote *url.URL
	// Token is sent as the bearer credential on every forwarded request.
	Token string
	// Self answers /version for the process running the proxy, so the serve
	// supervisor identifies this daemon rather than the remote one.
	Self func() any
}

// Handler forwards every request to the remote except the two the local
// supervisor reads, /healthz and /version, which describe this process.
func Handler(o Options) http.Handler {
	target := &url.URL{Scheme: o.Remote.Scheme, Host: o.Remote.Host}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.SetXForwarded()
			// safety: the credential is this process's alone; a caller's header
			// must never reach the remote, with or without a token of our own.
			pr.Out.Header.Del("Authorization")
			if o.Token != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+o.Token)
			}
		},
		// safety: the change feed is a long-lived response; buffering it would
		// hold every ledger change until the connection closed.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				httpjson.Write(w, http.StatusRequestEntityTooLarge, map[string]string{"kind": "too_large", "error": tooLarge.Error()})
				return
			}
			httpjson.Write(w, http.StatusBadGateway, map[string]string{
				"kind":  "unreachable",
				"error": fmt.Sprintf("%s: %v", target.Host, err),
			})
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		httpjson.Write(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		httpjson.Write(w, http.StatusOK, o.Self())
	})
	mux.Handle("/", proxy)
	return mux
}
