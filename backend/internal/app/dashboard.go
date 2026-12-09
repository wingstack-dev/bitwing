package app

import (
	"net/http"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
)

// DashboardSettingsPath is served locally by both a ledger and its HTTP proxy.
const DashboardSettingsPath = "/api/dashboard/settings"

// DashboardSettings holds the settings a dashboard needs from its server.
type DashboardSettings struct {
	OwnerActor string `json:"owner_actor"`
}

// ServeHTTP writes the settings without exposing the rest of the user configuration.
func (s DashboardSettings) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	if s.OwnerActor == "" {
		s.OwnerActor = bitwingconfig.DefaultActor()
	}
	writeJSON(w, http.StatusOK, s)
}
