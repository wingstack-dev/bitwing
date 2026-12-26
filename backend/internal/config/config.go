package config

import "net"

// Config holds runtime configuration for the bitwing backend server.
type Config struct {
	HTTPAddr      string
	DashboardPort string
	DatabasePath  string
	OwnerActor    string
	// APIToken gates every API route behind a bearer token. Loopback-only
	// servers leave it empty; exposing the API beyond loopback requires it.
	APIToken string
	// RoutesAway reports whether this machine forwards its own ledger operations
	// to another bitwing; nil means it never does. The ledger surface refuses a
	// forwarded call while it is true, so two machines pointed at each other fail
	// loudly instead of bouncing a call forever.
	RoutesAway func() bool
}

// LoopbackOnly reports whether addr binds only the loopback interface. An empty
// host (":3201"), "0.0.0.0", and "::" are not; a non-localhost hostname is not,
// since it can resolve anywhere.
func LoopbackOnly(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback()
}
