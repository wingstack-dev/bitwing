package bitwingconfig

import "os"

// DashboardActor returns the configured dashboard actor or the CLI default.
func (c Config) DashboardActor() string {
	if c.OwnerActor != "" {
		return c.OwnerActor
	}
	return DefaultActor()
}

// DefaultActor returns the actor used when a caller supplies no name.
func DefaultActor() string {
	if a := os.Getenv("BITWING_AGENT"); a != "" {
		return a
	}
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return "unknown"
}
