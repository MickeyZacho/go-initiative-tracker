package main

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// nextEvent reads one record from ch or fails the test.
func nextEvent(t *testing.T, ch chan eventRecord) eventRecord {
	t.Helper()
	select {
	case rec := <-ch:
		return rec
	case <-time.After(time.Second):
		t.Fatal("subscriber did not receive the published event")
		return eventRecord{}
	}
}

func TestEventHubDeliversToSubscriber(t *testing.T) {
	t.Parallel()
	h := newEventHub()
	ch, _ := h.subscribe(7, 0)
	defer h.unsubscribe(7, ch)

	h.publish(7, "combat")

	if rec := nextEvent(t, ch); rec.Name != "combat" {
		t.Errorf("got %q, want %q", rec.Name, "combat")
	}
}

func TestEventHubAssignsIncreasingIDs(t *testing.T) {
	t.Parallel()
	h := newEventHub()
	ch, _ := h.subscribe(7, 0)
	defer h.unsubscribe(7, ch)

	h.publish(7, "combat")
	h.publish(7, "character")

	first := nextEvent(t, ch)
	second := nextEvent(t, ch)
	if first.ID != 1 || second.ID != 2 {
		t.Errorf("ids = %d, %d; want 1, 2", first.ID, second.ID)
	}
}

func TestEventHubIsolatesEncounters(t *testing.T) {
	t.Parallel()
	h := newEventHub()
	ch, _ := h.subscribe(7, 0)
	defer h.unsubscribe(7, ch)

	// A publish to a different encounter must not reach this subscriber.
	h.publish(8, "combat")

	select {
	case rec := <-ch:
		t.Fatalf("received unexpected message for another encounter: %q", rec.Name)
	case <-time.After(50 * time.Millisecond):
		// expected: nothing delivered
	}
}

func TestEventHubPublishDoesNotBlockOnFullSubscriber(t *testing.T) {
	t.Parallel()
	h := newEventHub()
	ch, _ := h.subscribe(7, 0)
	defer h.unsubscribe(7, ch)

	// Overfill well past the channel buffer; the non-blocking send must drop
	// extras rather than deadlock the publisher.
	done := make(chan struct{})
	go func() {
		for range 1000 {
			h.publish(7, "spam")
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publish blocked on a full subscriber channel")
	}
}

func TestEventHubUnsubscribeStopsDelivery(t *testing.T) {
	t.Parallel()
	h := newEventHub()
	ch, _ := h.subscribe(7, 0)
	h.unsubscribe(7, ch)

	h.publish(7, "combat")

	select {
	case rec, ok := <-ch:
		if ok {
			t.Fatalf("received message after unsubscribe: %q", rec.Name)
		}
	case <-time.After(50 * time.Millisecond):
		// expected: no delivery to an unsubscribed channel
	}
}

func TestEventHubReplaysMissedEvents(t *testing.T) {
	t.Parallel()
	h := newEventHub()
	ch, replay := h.subscribe(7, 0)
	if len(replay) != 0 {
		t.Fatalf("fresh subscriber got %d replayed events, want 0", len(replay))
	}

	// Client drops after seeing event 1; two more nudges happen meanwhile.
	h.publish(7, "combat")
	h.publish(7, "character")
	h.publish(7, "combat")
	h.unsubscribe(7, ch)

	_, replay = h.subscribe(7, 1)
	if len(replay) != 2 {
		t.Fatalf("replayed %d events, want 2: %+v", len(replay), replay)
	}
	if replay[0].ID != 2 || replay[1].ID != 3 {
		t.Errorf("replayed ids = %d, %d; want 2, 3", replay[0].ID, replay[1].ID)
	}
}

func TestEventHubReplayCollapsesWhenClientFellBehindWindow(t *testing.T) {
	t.Parallel()
	h := newEventHub()
	for range eventHistorySize + 5 {
		h.publish(7, "combat")
	}

	// Id 1 has long since fallen out of the retained window; the client should
	// still be told to refresh via the single newest event.
	_, replay := h.subscribe(7, 1)
	if len(replay) != 1 {
		t.Fatalf("replayed %d events, want 1: %+v", len(replay), replay)
	}
	if replay[0].ID != eventHistorySize+5 {
		t.Errorf("replayed id = %d, want %d", replay[0].ID, eventHistorySize+5)
	}
}

func TestEventHubReplayIsEmptyWhenClientIsCurrent(t *testing.T) {
	t.Parallel()
	h := newEventHub()
	h.publish(7, "combat")

	_, replay := h.subscribe(7, 1)
	if len(replay) != 0 {
		t.Fatalf("replayed %d events for an up-to-date client, want 0", len(replay))
	}
}

// TestApiEncounterEventsHandlerStreamsPublishedEvents drives the handler over a
// real HTTP server: it connects, waits for the initial comment, publishes an
// event, and asserts the client receives it as an SSE data frame. This exercises
// the streaming path (flush + response controller) end to end.
func TestApiEncounterEventsHandlerStreamsPublishedEvents(t *testing.T) {
	t.Parallel()
	app := newTestServer(t)
	ts := httptest.NewServer(http.HandlerFunc(app.apiEncounterEventsHandler))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/encounters/events?encounter_id=4242", nil)
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	if got := resp.Header.Get("X-Accel-Buffering"); got != "no" {
		t.Errorf("X-Accel-Buffering = %q, want no", got)
	}

	reader := bufio.NewReader(resp.Body)
	// First line is the initial ": connected" comment, written before subscribe
	// completes — read it so the next publish is guaranteed to be delivered.
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatalf("failed to read initial stream line: %v", err)
	}

	// The handler subscribes to encounter 4242 on the global hub; publish there.
	// Retry briefly to remove any race between the read above and subscription.
	got := make(chan eventRecord, 1)
	go func() {
		id := 0
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if after, ok := strings.CutPrefix(line, "id: "); ok {
				id, _ = strconv.Atoi(strings.TrimSpace(after))
				continue
			}
			if after, ok := strings.CutPrefix(line, "data: "); ok {
				got <- eventRecord{ID: id, Name: strings.TrimSpace(after)}
				return
			}
		}
	}()

	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case rec := <-got:
			if rec.Name != "combat" {
				t.Fatalf("received %q, want %q", rec.Name, "combat")
			}
			if rec.ID == 0 {
				t.Error("event frame carried no id")
			}
			return
		case <-tick.C:
			events.publish(4242, "combat")
		case <-deadline:
			t.Fatal("did not receive the published event over the stream")
		}
	}
}

// TestApiEncounterEventsHandlerReplaysAfterReconnect connects with a
// Last-Event-ID that is behind the stream and asserts the missed nudge is
// replayed without waiting for a new publish.
func TestApiEncounterEventsHandlerReplaysAfterReconnect(t *testing.T) {
	t.Parallel()
	// Publish two nudges for a dedicated encounter id before connecting.
	events.publish(5151, "combat")
	events.publish(5151, "character")

	app := newTestServer(t)
	ts := httptest.NewServer(http.HandlerFunc(app.apiEncounterEventsHandler))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/encounters/events?encounter_id=5151", nil)
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}
	req.Header.Set("Last-Event-ID", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	reader := bufio.NewReader(resp.Body)
	done := make(chan []string, 1)
	go func() {
		var lines []string
		sawData := false
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				done <- lines
				return
			}
			lines = append(lines, line)
			if strings.HasPrefix(line, "data: ") {
				sawData = true
				continue
			}
			// A blank line terminates an SSE frame; wait for one that
			// actually carried the replayed nudge.
			if line == "\n" && sawData {
				done <- lines
				return
			}
		}
	}()

	var lines []string
	select {
	case lines = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out reading replayed frames")
	}

	var names []string
	for _, line := range lines {
		if after, ok := strings.CutPrefix(line, "data: "); ok {
			names = append(names, strings.TrimSpace(after))
		}
	}
	if len(names) != 1 || names[0] != "character" {
		t.Fatalf("replayed %v, want exactly [character] (event 1 already seen)", names)
	}
}

func TestApiEncounterEventsHandlerWrongMethod(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/encounters/events?encounter_id=1", nil)
	rr := httptest.NewRecorder()

	newRouter(srv).ServeHTTP(rr, req)

	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusMethodNotAllowed)
	}
}

func TestApiEncounterEventsHandlerRequiresEncounterID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/encounters/events", nil)
	rr := httptest.NewRecorder()

	srv.apiEncounterEventsHandler(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusBadRequest)
	}
}
