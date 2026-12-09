package app

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// readEvent returns the next server-sent event as "<name> <data>", skipping the
// keepalive comments that carry no event.
func readEvent(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	name := ""
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read event: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			return name + " " + strings.TrimPrefix(line, "data: ")
		}
	}
}

// awaitEvent bounds the wait so a stream that never reports fails here rather
// than running out the package's own timeout. The bound is generous: it is a
// ceiling on a hang, not a measurement of how quickly a change arrives.
func awaitEvent(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	events := make(chan string, 1)
	go func() { events <- readEvent(t, reader) }()
	select {
	case event := <-events:
		return event
	case <-time.After(20 * changePollInterval):
		t.Fatal("the stream reported nothing")
		return ""
	}
}

func TestChangeStreamReportsWritesThroughTheAPI(t *testing.T) {
	ts := newTestServer(t)

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/changes", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := ts.Client().Do(request)
	if err != nil {
		t.Fatalf("open change stream: %v", err)
	}
	defer func() { _ = stream.Body.Close() }()
	if stream.StatusCode != http.StatusOK {
		t.Fatalf("change stream status = %d", stream.StatusCode)
	}
	if got := stream.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("content type = %q", got)
	}

	reader := bufio.NewReader(stream.Body)
	hello := readEvent(t, reader)
	if !strings.HasPrefix(hello, "hello ") {
		t.Fatalf("first event = %q, want a hello carrying the current token", hello)
	}

	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets",
		map[string]any{"title": "a change worth reporting"}, nil); code != http.StatusCreated {
		t.Fatalf("create ticket status = %d", code)
	}

	change := awaitEvent(t, reader)
	if !strings.HasPrefix(change, "change ") {
		t.Fatalf("second event = %q, want a change", change)
	}
	if change == strings.Replace(hello, "hello", "change", 1) {
		t.Fatalf("change carried the token the hello did (%q); a client compares tokens", change)
	}
}

func TestChangeStreamStaysSilentWithoutAWrite(t *testing.T) {
	ts := newTestServer(t)

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/changes", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := ts.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()

	reader := bufio.NewReader(stream.Body)
	readEvent(t, reader)

	var tickets []map[string]any
	getJSON(t, ts.URL+"/api/work/queue", &tickets)

	events := make(chan string, 1)
	go func() {
		line, err := reader.ReadString('\n')
		if err == nil && strings.HasPrefix(line, "event: ") {
			events <- line
		}
	}()
	select {
	case event := <-events:
		t.Fatalf("stream reported %q after a read of the board, which changes nothing",
			strings.TrimSpace(event))
	case <-time.After(3 * changePollInterval):
	}
}

func TestChangeFeedPollsOnlyWhileSomeoneListens(t *testing.T) {
	const interval = 10 * time.Millisecond
	var mu sync.Mutex
	reads := 0
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return reads
	}
	feed := newChangeFeed(func(context.Context) (int64, error) {
		mu.Lock()
		reads++
		mu.Unlock()
		return 1, nil
	}, interval)
	t.Cleanup(feed.close)

	time.Sleep(20 * interval)
	if count() != 0 {
		t.Fatalf("feed read the revision %d times with nobody subscribed", count())
	}

	_, _, release := feed.subscribe()
	time.Sleep(20 * interval)
	if count() == 0 {
		t.Fatal("feed never read the revision while a subscriber was listening")
	}
	release()

	// safety: a tick already in flight when the last subscriber leaves still
	// lands, so the property is that reads stop rather than that the last one
	// never happened.
	time.Sleep(20 * interval)
	settled := count()
	time.Sleep(40 * interval)
	if count() != settled {
		t.Fatalf("feed read the revision %d more times after its last subscriber left",
			count()-settled)
	}
}

func TestChangeFeedReportsAnotherProcessThroughTheRevision(t *testing.T) {
	var mu sync.Mutex
	revision := int64(1)
	read := func(context.Context) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		return revision, nil
	}
	set := func(next int64) {
		mu.Lock()
		revision = next
		mu.Unlock()
	}
	feed := newChangeFeed(read, time.Hour)
	t.Cleanup(feed.close)
	before, nudges, release := feed.subscribe()
	defer release()

	feed.observe()
	select {
	case <-nudges:
		t.Fatal("an unchanged revision reported a change")
	default:
	}

	set(2)
	feed.observe()
	select {
	case <-nudges:
	default:
		t.Fatal("a moved revision reported no change")
	}
	if feed.current() == before {
		t.Fatalf("token stayed at %d across a change", before)
	}
}

// A page whose stream drops for a few seconds must learn what it missed, or the
// signal is a promise the clock then has to keep for ten minutes.
func TestChangeFeedReportsAChangeThatLandedWhileNobodyListened(t *testing.T) {
	var mu sync.Mutex
	revision := int64(1)
	feed := newChangeFeed(func(context.Context) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		return revision, nil
	}, time.Hour)
	t.Cleanup(feed.close)

	firstToken, _, release := feed.subscribe()
	release()

	mu.Lock()
	revision = 2
	mu.Unlock()

	secondToken, _, releaseAgain := feed.subscribe()
	defer releaseAgain()
	if secondToken == firstToken {
		t.Fatalf("the reconnecting page was handed token %d again, so it decided it was current",
			firstToken)
	}
}

// A subscriber that leaves must not take the feed down with it: the poller ran
// on that request's context once, and every survivor stopped hearing about
// writes made by any other process.
func TestChangeFeedKeepsReportingAfterOneSubscriberLeaves(t *testing.T) {
	var mu sync.Mutex
	revision := int64(1)
	feed := newChangeFeed(func(ctx context.Context) (int64, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		mu.Lock()
		defer mu.Unlock()
		return revision, nil
	}, 5*time.Millisecond)
	t.Cleanup(feed.close)

	_, _, releaseFirst := feed.subscribe()
	_, survivor, releaseSurvivor := feed.subscribe()
	defer releaseSurvivor()

	releaseFirst()
	mu.Lock()
	revision = 2
	mu.Unlock()

	select {
	case <-survivor:
	case <-time.After(2 * time.Second):
		t.Fatal("the surviving subscriber never heard about a write after the first one left")
	}
}

// The daemon stops on a five-second budget, so a handler holding a stream open
// has to be released rather than waited out.
func TestChangeStreamReleasesOnShutdown(t *testing.T) {
	database := filepath.Join(t.TempDir(), "shutdown.db")
	t.Setenv("BITWING_DB", database)
	srv, err := NewServer(context.Background(), config.Config{DatabasePath: database})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL+"/api/changes", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := ts.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	readEvent(t, bufio.NewReader(stream.Body))

	released := make(chan struct{})
	go func() {
		_ = srv.Shutdown(context.Background())
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown waited on a held change stream")
	}
}

// The CLI is the ledger's other writer, and it writes over its own connection.
func TestChangeStreamReportsAWriteFromAnotherProcess(t *testing.T) {
	ts := newTestServer(t)

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/changes", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := ts.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()

	reader := bufio.NewReader(stream.Body)
	readEvent(t, reader)

	elsewhere, err := work.Open(context.Background(), work.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := elsewhere.CreateTicket(context.Background(), work.Ticket{Title: "written by the CLI"}); err != nil {
		t.Fatal(err)
	}
	if err := elsewhere.Close(); err != nil {
		t.Fatal(err)
	}

	if event := awaitEvent(t, reader); !strings.HasPrefix(event, "change ") {
		t.Fatalf("event = %q, want a change reported for another connection's write", event)
	}
}
