package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/app"
	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/ledgerproxy"
	"github.com/wingstack-dev/bitwing/backend/internal/middleware"
)

// proxyProbeTimeout allows for the round trip a forwarded probe adds.
const proxyProbeTimeout = 3 * time.Second

// ledgerServer is what serve run keeps alive: the local API, or the loopback
// proxy that stands in for a remote one.
type ledgerServer interface {
	ListenAndServe() error
	Shutdown(ctx context.Context) error
}

// serveProxyRemote names the remote whose API this start proxies, or nil when
// the start serves the local file: no remote, a bypassed one, or a database
// named on the command line.
func serveProxyRemote(o *serveOptions) (*bitwingconfig.HTTPRemote, error) {
	if o.localDB || remoteBypassed() {
		return nil, nil
	}
	cfg, err := bitwingconfig.Load()
	if err != nil {
		return nil, err
	}
	return cfg.HTTPRoute()
}

// newProxyServer serves the remote API on o.addr with the profile's token
// added, so the dashboard here opens at its usual address and the browser
// never holds the credential.
// proxyAddrAllowed refuses to stand in for a remote on anything but loopback:
// the proxy adds the token to every request it forwards, so exposing it would
// expose the ledger.
func proxyAddrAllowed(addr, remote string) error {
	if config.LoopbackOnly(addr) {
		return nil
	}
	return fmt.Errorf("the proxy to %s binds loopback only; addr %q is not loopback (BITWING_REMOTE=off serves the local file)", remote, addr)
}

func newProxyServer(o *serveOptions) (ledgerServer, error) {
	if err := proxyAddrAllowed(o.addr, o.proxy); err != nil {
		return nil, err
	}
	target, err := url.Parse(o.proxy)
	if err != nil || target.Scheme == "" || target.Host == "" {
		return nil, fmt.Errorf("proxy url %q must be http(s)://host[:port]", o.proxy)
	}
	cfg, err := bitwingconfig.Load()
	if err != nil {
		return nil, err
	}
	var token string
	if remote, err := cfg.HTTPRoute(); err == nil && remote != nil && remote.URL == o.proxy {
		token = remoteToken(remote)
	}
	if token == "" {
		token = remoteToken(nil)
	}
	handler, cancel := withLifetime(ledgerproxy.Handler(ledgerproxy.Options{Remote: target, Token: token, Self: func() any { return app.RuntimeBuildInfo() }}))
	mux := http.NewServeMux()
	mux.Handle("GET "+app.DashboardSettingsPath, app.DashboardSettings{OwnerActor: cfg.DashboardActor()})
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// safety: BrowserGuard has already checked these headers, and the upstream API would refuse this port.
		req := r.Clone(r.Context())
		req.Header.Del("Origin")
		req.Header.Del("Sec-Fetch-Site")
		handler.ServeHTTP(w, req)
	}))
	return &proxyServer{srv: &http.Server{Addr: o.addr, Handler: middleware.BrowserGuard(o.addr, o.dashboardPort(), mux), ReadHeaderTimeout: 10 * time.Second}, cancel: cancel}, nil
}

// proxyServer is the loopback proxy with a shutdown that ends its streams. The
// local API server closes its change feed before shutting down; the proxy has
// no feed of its own, only forwarded responses that never finish, and
// http.Server.Shutdown would wait for every one of them.
type proxyServer struct {
	srv    *http.Server
	cancel context.CancelFunc
}

func (p *proxyServer) ListenAndServe() error { return p.srv.ListenAndServe() }

func (p *proxyServer) Shutdown(ctx context.Context) error {
	p.cancel()
	return p.srv.Shutdown(ctx)
}

// withLifetime ties every request's context to one the returned cancel ends,
// so a forwarded stream stops when the server does.
func withLifetime(next http.Handler) (http.Handler, context.CancelFunc) {
	lifetime, cancel := context.WithCancel(context.Background())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, stop := context.WithCancel(r.Context())
		defer stop()
		defer context.AfterFunc(lifetime, stop)()
		next.ServeHTTP(w, r.WithContext(ctx))
	}), cancel
}

// proxyForOwner names the remote API the owner's daemon stands in for, from
// its own run record only: serve.json remembers the last start, which may not
// be this daemon.
func proxyForOwner(paths servePaths, owner serveOwner) string {
	if rec, ok := runRecordFor(paths.runs, owner.pid); ok {
		return rec.Proxy
	}
	return ""
}
