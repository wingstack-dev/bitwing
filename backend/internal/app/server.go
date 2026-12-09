package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime/debug"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/backup"
	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/httpjson"
	"github.com/wingstack-dev/bitwing/backend/internal/logger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// Server hosts the work ledger.
type Server struct {
	cfg     config.Config
	work    *work.Store
	watch   *work.Store
	http    *http.Server
	changes *changeFeed
}

// changePollInterval is how long a write by another process waits before the
// stream reports it. It is the server's clock, paid once for every client.
const changePollInterval = time.Second

// NewServer serves cfg.DatabasePath and opens nothing else, falling back to
// work.DBPath() only when that field is empty. Opening a database migrates it,
// so a caller pointing at a snapshot must be able to trust the live board.
func NewServer(ctx context.Context, cfg config.Config) (*Server, error) {
	dbPath := cfg.DatabasePath
	if dbPath == "" {
		dbPath = work.DBPath()
	}
	ws, err := work.Open(ctx, dbPath)
	if err != nil {
		return nil, fmt.Errorf("open work store: %w", err)
	}
	// safety: the change feed watches over a second, read-only connection. The
	// writable store keeps one connection whose own commits it cannot see, and a
	// read-only connection never upgrades a read into a write, which is what the
	// single-connection rule there exists to prevent.
	watch, err := work.OpenReadOnly(ctx, dbPath)
	if err != nil {
		_ = ws.Close()
		return nil, fmt.Errorf("open change watcher: %w", err)
	}
	s := &Server{
		cfg:   cfg,
		work:  ws,
		watch: watch,
	}
	s.changes = newChangeFeed(watch.Revision, changePollInterval)

	s.http = &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           s.buildRouter(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	return s, nil
}

// ListenAndServe blocks until the server stops.
func (s *Server) ListenAndServe() error {
	return s.http.ListenAndServe()
}

// Handler returns the routed handler the server serves, middleware included, so
// a caller reaches the real API without binding a port.
func (s *Server) Handler() http.Handler {
	return s.http.Handler
}

func (s *Server) Shutdown(ctx context.Context) error {
	defer func() {
		_ = s.work.Close()
		_ = s.watch.Close()
	}()
	s.changes.close()
	return s.http.Shutdown(ctx)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// A client compares vcs_revision + dirty against the binary on disk to detect a
// stale daemon still serving deleted in-memory code after a reinstall.
type serverBuildInfo struct {
	PID         int    `json:"pid"`
	VCSRevision string `json:"vcs_revision"`
	VCSTime     string `json:"vcs_time"`
	Dirty       bool   `json:"dirty"`
	GoVersion   string `json:"go_version"`
}

// RuntimeBuildInfo is this process's own build stamp. The daemon is the
// installed binary re-exec'd as `serve run`, so it is exactly the code the
// daemon is running.
func RuntimeBuildInfo() serverBuildInfo {
	b := serverBuildInfo{PID: os.Getpid()}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return b
	}
	b.GoVersion = bi.GoVersion
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			b.VCSRevision = s.Value
		case "vcs.time":
			b.VCSTime = s.Value
		case "vcs.modified":
			b.Dirty = s.Value == "true"
		}
	}
	return b
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, RuntimeBuildInfo())
}

// ledgerReport is what the dashboard shows about where the ledger lives.
type ledgerReport struct {
	Host     string `json:"host"`
	State    string `json:"state"`
	Holder   string `json:"holder,omitempty"`
	Since    string `json:"since,omitempty"`
	Released bool   `json:"released"`
	HeldHere bool   `json:"held_here"`
}

func (s *Server) handleLedger(w http.ResponseWriter, r *http.Request) {
	hold, err := s.work.LedgerHold(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "read ledger hold", err)
		return
	}
	host := backup.HostName()
	rep := ledgerReport{Host: host, State: hold.State, Holder: hold.Holder, Released: hold.Released(), HeldHere: hold.HeldBy(host)}
	if rep.State == "" {
		rep.State = "unmarked"
	}
	if !hold.Since.IsZero() {
		rep.Since = hold.Since.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, rep)
}

func writeJSON(w http.ResponseWriter, status int, v any) { httpjson.Write(w, status, v) }

func writeError(w http.ResponseWriter, r *http.Request, status int, op string, err error) {
	log := logger.FromContext(r.Context())
	log.Error(op+" failed", err, map[string]any{"status": status})
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func rejectUnknownQuery(w http.ResponseWriter, r *http.Request, op string, allowed ...string) bool {
	known := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		known[key] = struct{}{}
	}
	for key := range r.URL.Query() {
		if _, ok := known[key]; ok {
			continue
		}
		writeError(w, r, http.StatusBadRequest, op, fmt.Errorf("unknown query parameter %q", key))
		return true
	}
	return false
}
