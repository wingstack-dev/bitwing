package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// changesPath is the change stream, mounted outside the request timeout because
// the stream is long-lived by design.
const changesPath = "/api/changes"

// changeKeepalive keeps an idle stream from being reclaimed by a browser or a
// proxy that reads silence as a dead connection.
const changeKeepalive = 25 * time.Second

// changeWriteTimeout bounds a write to a client that has stopped reading. The
// route is deliberately outside the request timeout, so without this a stalled
// reader parks a goroutine for as long as the server lives.
const changeWriteTimeout = 10 * time.Second

// changeFeed reports that the ledger moved. The token it publishes is opaque and
// only ever compared for equality: a restart begins counting again, and a client
// treats a token it does not recognize as a change.
//
// Movement is found by polling the store's revision over a connection that makes
// no writes of its own, so a write reaches the feed whichever process made it.
// Polling runs only while someone is subscribed, so a server nobody is watching
// does no work.
type changeFeed struct {
	revision func(context.Context) (int64, error)
	interval time.Duration
	// ctx belongs to the feed rather than to whichever client happened to
	// subscribe first, whose cancellation would otherwise end everyone's reads.
	ctx    context.Context
	cancel context.CancelFunc
	// done releases a handler that is holding a stream open when the server stops.
	done chan struct{}

	mu          sync.Mutex
	token       uint64
	seen        int64
	seeded      bool
	closed      bool
	subscribers map[chan struct{}]struct{}
	stop        chan struct{}
}

func newChangeFeed(revision func(context.Context) (int64, error), interval time.Duration) *changeFeed {
	ctx, cancel := context.WithCancel(context.Background())
	return &changeFeed{
		revision: revision,
		interval: interval,
		ctx:      ctx,
		cancel:   cancel,
		done:     make(chan struct{}),
		// safety: seeded from the clock so a restart cannot hand a client the
		// token it already holds, which would read as "nothing changed".
		token:       uint64(time.Now().UnixNano()),
		subscribers: map[chan struct{}]struct{}{},
	}
}

// subscribe returns the current token, a channel that carries one nudge per
// change, and the release the caller must run when it stops reading.
func (f *changeFeed) subscribe() (uint64, <-chan struct{}, func()) {
	nudges := make(chan struct{}, 1)

	f.mu.Lock()
	first := len(f.subscribers) == 0
	f.subscribers[nudges] = struct{}{}
	closed := f.closed
	f.mu.Unlock()

	release := func() {
		f.mu.Lock()
		delete(f.subscribers, nudges)
		idle := len(f.subscribers) == 0
		stop := f.stop
		if idle {
			f.stop = nil
		}
		f.mu.Unlock()
		if idle && stop != nil {
			close(stop)
		}
	}
	if first && !closed {
		f.startPolling()
	}

	f.mu.Lock()
	token := f.token
	f.mu.Unlock()
	return token, nudges, release
}

// bump publishes a change to every subscriber.
func (f *changeFeed) bump() {
	f.mu.Lock()
	f.token++
	subscribers := make([]chan struct{}, 0, len(f.subscribers))
	for nudge := range f.subscribers {
		subscribers = append(subscribers, nudge)
	}
	f.mu.Unlock()

	for _, nudge := range subscribers {
		// safety: a pending nudge already says "read the token again", so dropping
		// one on a full channel loses no change.
		select {
		case nudge <- struct{}{}:
		default:
		}
	}
}

func (f *changeFeed) current() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.token
}

// startPolling arms the poller for the first subscriber. A revision that moved
// while nobody was subscribed is published rather than absorbed, because the
// page reconnecting is exactly the one that needs to hear about it.
func (f *changeFeed) startPolling() {
	stop := make(chan struct{})
	f.mu.Lock()
	if f.stop != nil || f.closed {
		f.mu.Unlock()
		return
	}
	f.stop = stop
	f.mu.Unlock()

	f.observe()

	go func() {
		ticker := time.NewTicker(f.interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-f.ctx.Done():
				return
			case <-ticker.C:
				f.observe()
			}
		}
	}()
}

// observe reads the store's revision and publishes a change when it has moved
// since the last reading. A failed read is left for the next tick: the stream is
// a hint, and a client that misses one still has its clock.
func (f *changeFeed) observe() {
	revision, err := f.revision(f.ctx)
	if err != nil {
		return
	}
	f.mu.Lock()
	moved := f.seeded && revision != f.seen
	f.seen = revision
	f.seeded = true
	f.mu.Unlock()
	if moved {
		f.bump()
	}
}

// close stops polling and releases every handler still holding a stream open.
func (f *changeFeed) close() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	stop := f.stop
	f.stop = nil
	f.mu.Unlock()

	if stop != nil {
		close(stop)
	}
	f.cancel()
	close(f.done)
}

// handleChanges streams ledger changes as server-sent events: one hello carrying
// the current token, then one change per movement. A client refreshes when the
// token it reads differs from the last one it stored, so a reconnection that
// spans a change is caught by the hello alone.
func (s *Server) handleChanges(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "stream changes",
			fmt.Errorf("the response writer cannot flush, so a stream would never reach the client"))
		return
	}

	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("Connection", "keep-alive")
	// safety: a proxy that buffers a response holds every event until the stream
	// ends, which is never.
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	token, nudges, release := s.changes.subscribe()
	defer release()

	control := http.NewResponseController(w)
	write := func(text string) bool {
		if err := control.SetWriteDeadline(time.Now().Add(changeWriteTimeout)); err != nil &&
			!errors.Is(err, http.ErrNotSupported) {
			return false
		}
		if _, err := io.WriteString(w, text); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	send := func(event string, token uint64) bool {
		return write(fmt.Sprintf("event: %s\ndata: %d\n\n", event, token))
	}
	if !send("hello", token) {
		return
	}

	keepalive := time.NewTicker(changeKeepalive)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		// safety: http.Server.Shutdown waits for handlers and cancels no request
		// context, so a stream that watched only its client would hold the server
		// open until the shutdown deadline expired.
		case <-s.changes.done:
			return
		case <-nudges:
			if !send("change", s.changes.current()) {
				return
			}
		case <-keepalive.C:
			if !write(": keepalive\n\n") {
				return
			}
		}
	}
}

// withoutTimeout applies mw to every request but the one path named, so a
// long-lived stream keeps the protections that do not assume a request ends.
func withoutTimeout(path string, mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		timed := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.TrimSuffix(r.URL.Path, "/") == path {
				next.ServeHTTP(w, r)
				return
			}
			timed.ServeHTTP(w, r)
		})
	}
}
