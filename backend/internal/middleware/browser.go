package middleware

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
)

// BrowserGuard rejects cross-site writes and loopback DNS rebinding before a
// handler can use local credentials. Non-browser clients need no extra headers.
func BrowserGuard(addr, dashboardPort string, next http.Handler) http.Handler {
	_, port, _ := net.SplitHostPort(addr)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		boundPort := port
		if port == "0" {
			if local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
				_, boundPort, _ = net.SplitHostPort(local.String())
			}
		}
		host, requestPort, err := net.SplitHostPort(r.Host)
		if config.LoopbackOnly(addr) && (err != nil || !loopbackHost(host) || requestPort != boundPort) {
			http.Error(w, "loopback Host with the listening port required", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			origins := r.Header.Values("Origin")
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" || len(origins) > 1 ||
				(len(origins) == 1 && !allowedWriteOrigin(origins[0], dashboardPort, r)) {
				http.Error(w, "cross-site write forbidden", http.StatusForbidden)
				return
			}
		}
		if r.ContentLength > 1<<20 {
			http.Error(w, "request body exceeds 1 MiB", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		next.ServeHTTP(w, r)
	})
}

func loopbackHost(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}

func allowedWriteOrigin(raw, dashboardPort string, r *http.Request) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		u.Path != "" || u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	api := &url.URL{Scheme: scheme, Host: r.Host}
	if u.Scheme == scheme && strings.EqualFold(u.Hostname(), api.Hostname()) && originPort(u) == originPort(api) {
		return true
	}
	return dashboardPort != "" && u.Scheme == "http" && loopbackHost(u.Hostname()) && originPort(u) == dashboardPort
}

func originPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}
