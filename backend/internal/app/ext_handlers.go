package app

import (
	"net/http"
)

// handleListTicketExt serves a ticket's extension namespaces. The dashboard
// reads them and interprets none of them; see internal/work/ext.go for why
// bitwing may never branch on a value here.
func (s *Server) handleListTicketExt(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	if _, err := s.work.GetTicket(r.Context(), id); err != nil {
		writeError(w, r, http.StatusNotFound, "get ticket", err)
		return
	}
	fields, err := s.work.ListExt(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list extension fields", err)
		return
	}
	writeJSON(w, http.StatusOK, fields)
}
