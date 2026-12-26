package app

import (
	"net/http"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/docs"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/middleware"
)

// The parity gate in cmd/bitwing finds a handler's method and path here, so a
// route that moves takes its declared field-parity check with it.
func (s *Server) buildRouter() http.Handler {
	r := http.NewServeMux()
	r.HandleFunc("GET /docs", route(docs.Handler().ServeHTTP))
	r.HandleFunc("GET /healthz", route(s.handleHealth))
	r.HandleFunc("GET /version", route(s.handleVersion))
	r.HandleFunc("GET "+DashboardSettingsPath, route(DashboardSettings{OwnerActor: s.cfg.OwnerActor}.ServeHTTP))
	r.HandleFunc("GET /api/ledger", route(s.handleLedger))
	r.HandleFunc("GET /api/changes", route(s.handleChanges))
	r.HandleFunc("GET /api/work/summary", route(s.handleWorkSummary))
	r.HandleFunc("GET /api/work/inbox", route(s.handleNeedsHumanInbox))
	r.HandleFunc("GET /api/work/queue", route(s.handleQueue))
	r.HandleFunc("GET /api/work/delivery-profiles", route(s.handleListDeliveryProfiles))
	r.HandleFunc("POST /api/work/delivery-profiles", route(s.handlePutDeliveryProfile))
	r.HandleFunc("GET /api/work/delivery-profiles/{key}", route(s.handleGetDeliveryProfile))
	r.HandleFunc("GET /api/work/tickets", route(s.handleListTickets))
	r.HandleFunc("POST /api/work/tickets", route(s.handleCreateTicket))
	r.HandleFunc("GET /api/work/tickets/{key}", route(s.handleGetTicket))
	r.HandleFunc("GET /api/work/tickets/{key}/delivery-contract", route(s.handleTicketDeliveryContract))
	r.HandleFunc("POST /api/work/tickets/{key}/delivery-contract/pins", route(s.handlePinTicketDeliveryProfile))
	r.HandleFunc("POST /api/work/tickets/{key}/delivery-contract/opt-outs", route(s.handleOptOutTicketDeliveryProfile))
	r.HandleFunc("GET /api/work/tickets/{key}/stages", route(s.handleListTicketStages))
	r.HandleFunc("PATCH /api/work/tickets/{key}", route(s.handlePatchTicket))
	r.HandleFunc("POST /api/work/tickets/{key}/comments", route(s.handleAddTicketComment))
	r.HandleFunc("POST /api/work/tickets/{key}/labels", route(s.handleTicketLabels))
	r.HandleFunc("POST /api/work/tickets/{key}/links", route(s.handleLinkTicket))
	r.HandleFunc("DELETE /api/work/tickets/{key}/links", route(s.handleUnlinkTicket))
	r.HandleFunc("POST /api/work/tickets/{key}/close", route(s.handleCloseTicket))
	r.HandleFunc("GET /api/work/tickets/{key}/revisions", route(s.handleTicketRevisions))
	r.HandleFunc("POST /api/work/tickets/{key}/escalation/resolve", route(s.handleResolveEscalation))
	r.HandleFunc("POST /api/work/tickets/{key}/escalation/handoff", route(s.handleHandOffEscalation))
	r.HandleFunc("GET /api/work/tickets/{key}/ext", route(s.handleListTicketExt))
	r.HandleFunc("GET /api/work/tickets/{key}/timeline", route(s.handleTicketTimeline))
	r.HandleFunc("GET /api/work/tickets/{key}/report", route(s.handleTicketReport))
	r.HandleFunc("POST /api/work/acks", route(s.handleAcknowledgeTickets))
	r.HandleFunc("GET /api/work/search", route(s.handleSearch))
	r.HandleFunc("GET /api/work/groups", route(s.handleListGroups))
	r.HandleFunc("POST /api/work/groups", route(s.handleCreateGroup))
	r.HandleFunc("GET /api/work/groups/{key}", route(s.handleGetGroup))
	r.HandleFunc("PATCH /api/work/groups/{key}", route(s.handlePatchGroup))
	r.HandleFunc("POST /api/work/groups/{key}/tickets", route(s.handleGroupTickets))
	r.HandleFunc("POST /api/work/groups/{key}/snooze", route(s.handleSnoozeGroup))
	r.HandleFunc("POST /api/work/tickets/{key}/snooze", route(s.handleSnoozeTicket))
	r.HandleFunc("GET /api/work/findings", route(s.handleListFindings))
	r.HandleFunc("GET /api/work/findings/facets", route(s.handleFindingFacets))
	r.HandleFunc("POST /api/work/findings", route(s.handleAddFinding))
	r.HandleFunc("GET /api/work/checks", route(s.handleListCheckSources))
	r.HandleFunc("GET /api/work/findings/{id}", route(s.handleGetFinding))
	r.HandleFunc("POST /api/work/findings/{id}/promote", route(s.handlePromoteFinding))
	r.HandleFunc("POST /api/work/findings/{id}/dismiss", route(s.handleDismissFinding))
	r.HandleFunc("GET /api/work/workflow-definitions", route(s.handleListChecklistDefinitions))
	r.HandleFunc("POST /api/work/workflow-definitions", route(s.handlePublishChecklist))
	r.HandleFunc("GET /api/work/workflow-definitions/{name}", route(s.handleGetChecklistDefinition))
	r.HandleFunc("GET /api/work/workflow-runs", route(s.handleListChecklistRuns))
	r.HandleFunc("POST /api/work/workflow-runs", route(s.handleStartChecklistRun))
	r.HandleFunc("GET /api/work/workflow-runs/{id}", route(s.handleGetChecklistRun))
	r.HandleFunc("GET /api/work/workflow-runs/{id}/next", route(s.handleNextChecklistStep))
	r.HandleFunc("PATCH /api/work/workflow-runs/{id}/steps/{key}", route(s.handleUpdateChecklistStep))
	r.HandleFunc("POST /api/work/workflow-runs/{id}/finish", route(s.handleFinishChecklistRun))
	r.HandleFunc("POST /api/work/workflow-runs/{id}/cancel", route(s.handleCancelChecklistRun))
	r.HandleFunc("GET /api/work/chore-definitions", route(s.handleListChores))
	r.HandleFunc("POST /api/work/chore-definitions", route(s.handleUpsertChore))
	r.HandleFunc("GET /api/work/chore-definitions/{name}", route(s.handleGetChore))
	r.HandleFunc("POST /api/work/chore-definitions/{name}/claim", route(s.handleClaimChore))
	r.HandleFunc("POST /api/work/chore-definitions/{name}/toggle", route(s.handleToggleChore))
	r.HandleFunc("GET /api/work/chore-runs", route(s.handleListChoreRuns))
	r.HandleFunc("GET /api/work/chore-runs/summary", route(s.handleChoreRunSummary))
	r.HandleFunc("GET /api/work/chore-runs/{id}/outcome", route(s.handleDescribeChoreOutcome))
	r.HandleFunc("POST /api/work/chore-runs/{id}/deliver", route(s.handleDeliverChoreOutcome))
	r.HandleFunc("GET /api/work/chore-outcomes", route(s.handleListChoreOutcomes))
	r.HandleFunc("GET /api/work/activity", route(s.handleActivityLog))
	r.HandleFunc("POST /api/work/activity", route(s.handleRecordActivity))
	r.HandleFunc("GET /api/work/brief", route(s.handleBrief))

	r.Handle(ledger.PathPrefix+"/", ledger.Handler(ledger.NewLocal(s.work), ledger.ServerOptions{RoutesAway: s.cfg.RoutesAway}))
	r.HandleFunc(ledger.PathPrefix, func(w http.ResponseWriter, req *http.Request) {
		target := *req.URL
		target.Path = ledger.PathPrefix + "/"
		http.Redirect(w, req, target.String(), http.StatusTemporaryRedirect)
	})

	return s.withMiddleware(routed(r))
}

func (s *Server) withMiddleware(handler http.Handler) http.Handler {
	handler = middleware.BrowserGuard(s.cfg.HTTPAddr, s.cfg.DashboardPort, handler)
	if s.cfg.APIToken != "" {
		handler = middleware.RequireToken(s.cfg.APIToken)(handler)
	}
	handler = middleware.HTTPLogging(handler)
	handler = withoutTimeout(changesPath, middleware.Timeout(30*time.Second))(handler)
	return handler
}
