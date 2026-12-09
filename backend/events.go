package main

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

// eventHistorySize is how many recent nudges the hub retains per encounter so a
// client that reconnects can be told what it missed. Nudges are idempotent
// ("something changed, re-fetch"), so a short window is enough: anything older
// simply collapses into one replay of the newest retained event.
const eventHistorySize = 32

// eventRecord is one published nudge. ID is per-encounter and strictly
// increasing, so it doubles as the SSE event id and lets a reconnecting client
// ask for everything after it via the Last-Event-ID header.
type eventRecord struct {
	ID   int
	Name string
}

// encounterLog is the replay window for a single encounter.
type encounterLog struct {
	nextID  int
	history []eventRecord
}

// eventHub is a tiny in-memory pub/sub keyed by encounter id. Each subscriber
// (an open SSE connection) gets its own buffered channel; publish fans a message
// out to every subscriber of that encounter with a non-blocking send, so a slow
// or stuck client can never block a mutation handler. A single backend process
// runs in production, so in-memory state is sufficient; scaling to multiple
// backends would require Postgres LISTEN/NOTIFY or similar here instead.
type eventHub struct {
	mu   sync.Mutex
	subs map[int]map[chan eventRecord]struct{}
	logs map[int]*encounterLog
}

func newEventHub() *eventHub {
	return &eventHub{
		subs: make(map[int]map[chan eventRecord]struct{}),
		logs: make(map[int]*encounterLog),
	}
}

var events = newEventHub()

// subscribe registers a subscriber for encounterID and returns its channel plus
// the events it missed. lastID is the client's Last-Event-ID (0 for a fresh
// connection). Registration and replay happen under one lock, so a concurrent
// publish can neither be lost nor delivered twice.
//
// The small channel buffer means a brief scheduling gap between publishes does
// not drop anything; publish still never blocks if it fills up.
func (h *eventHub) subscribe(encounterID, lastID int) (chan eventRecord, []eventRecord) {
	ch := make(chan eventRecord, 8)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[encounterID] == nil {
		h.subs[encounterID] = make(map[chan eventRecord]struct{})
	}
	h.subs[encounterID][ch] = struct{}{}
	return ch, h.replayLocked(encounterID, lastID)
}

// replayLocked returns the retained events newer than lastID. The caller holds
// h.mu.
func (h *eventHub) replayLocked(encounterID, lastID int) []eventRecord {
	log := h.logs[encounterID]
	// A fresh connection gets no replay: the client fetches full state on mount
	// anyway, and replaying everything would only duplicate that fetch.
	if log == nil || lastID <= 0 || lastID >= log.nextID {
		return nil
	}
	start := -1
	for i, rec := range log.history {
		if rec.ID > lastID {
			start = i
			break
		}
	}
	if start == -1 {
		return nil
	}
	if log.history[start].ID != lastID+1 {
		// The client fell further behind than the retained window. Because
		// nudges carry no state, replaying the latest one is enough to force a
		// refresh without recounting every intermediate change.
		return []eventRecord{log.history[len(log.history)-1]}
	}
	out := make([]eventRecord, len(log.history)-start)
	copy(out, log.history[start:])
	return out
}

func (h *eventHub) unsubscribe(encounterID int, ch chan eventRecord) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if subs := h.subs[encounterID]; subs != nil {
		delete(subs, ch)
		if len(subs) == 0 {
			delete(h.subs, encounterID)
		}
	}
	// The replay log deliberately outlives the last subscriber: it is what lets
	// a client that dropped off the network catch up when it reconnects. It is
	// capped at eventHistorySize entries per encounter a process has served.
}

// publish delivers msg to every current subscriber of encounterID, recording it
// in the replay log first. The send is non-blocking: if a subscriber's buffer is
// full it is skipped, but the event stays in the log so that client can pick it
// up on its next reconnect.
func (h *eventHub) publish(encounterID int, msg string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	log := h.logs[encounterID]
	if log == nil {
		log = &encounterLog{}
		h.logs[encounterID] = log
	}
	log.nextID++
	rec := eventRecord{ID: log.nextID, Name: msg}
	log.history = append(log.history, rec)
	if len(log.history) > eventHistorySize {
		log.history = log.history[len(log.history)-eventHistorySize:]
	}

	for ch := range h.subs[encounterID] {
		select {
		case ch <- rec:
		default:
		}
	}
}

// writeEvent frames one nudge as an SSE event carrying its id, which the browser
// echoes back in Last-Event-ID when it reconnects.
func writeEvent(w http.ResponseWriter, rec eventRecord) error {
	_, err := w.Write([]byte("id: " + strconv.Itoa(rec.ID) + "\ndata: " + rec.Name + "\n\n"))
	return err
}

// lastEventIDFromRequest reads the id the browser last saw: the standard
// Last-Event-ID header on a native EventSource reconnect, or a last_event_id
// query parameter for clients/proxies that cannot set headers.
func lastEventIDFromRequest(r *http.Request) int {
	raw := r.Header.Get("Last-Event-ID")
	if raw == "" {
		raw = r.URL.Query().Get("last_event_id")
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// apiEncounterEventsHandler streams encounter change notifications to a viewer as
// Server-Sent Events. It broadcasts a nudge ("something changed"), not state; the
// client responds by re-fetching characters and the ledger. Access is gated the
// same way as apiCharactersHandler: logged-in callers must own or be a shared-edit
// member of the encounter, while logged-out callers keep the lenient read behavior.
func (srv *server) apiEncounterEventsHandler(w http.ResponseWriter, r *http.Request) {
	encounterID, err := strconv.Atoi(r.URL.Query().Get("encounter_id"))
	if err != nil || encounterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid encounter id")
		return
	}
	if srv.getDiscordIDFromRequest(r) != "" {
		if !srv.requireEncounterAccess(w, r, encounterID) {
			return
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Tell buffering proxies (nginx, Caddy unless configured otherwise) not to
	// hold the stream until a large chunk fills; SSE needs unbuffered flushes.
	w.Header().Set("X-Accel-Buffering", "no")

	// The server sets a 30s WriteTimeout for slow-client protection; clear the
	// write deadline on this connection so the long-lived stream is not killed.
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Time{}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Streaming unsupported")
		return
	}

	// Subscribe before writing anything so no publish can slip through between
	// opening the stream and registering this connection.
	ch, replay := events.subscribe(encounterID, lastEventIDFromRequest(r))
	defer events.unsubscribe(encounterID, ch)

	// Flush headers (and an initial comment) immediately so intermediary proxies
	// open the stream to the client right away. The retry hint keeps reconnects
	// after a dropped connection predictable (~2s) instead of browser defaults.
	if _, err := w.Write([]byte("retry: 2000\n: connected\n\n")); err != nil {
		return
	}
	rc.Flush()

	// Catch this client up on anything published while it was disconnected.
	for _, rec := range replay {
		if err := writeEvent(w, rec); err != nil {
			return
		}
	}
	rc.Flush()

	// Heartbeat below Cloudflare's ~100s idle timeout keeps the connection open
	// through the tunnel when no real events are flowing.
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case rec := <-ch:
			if err := writeEvent(w, rec); err != nil {
				return
			}
			rc.Flush()
		case <-ticker.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			rc.Flush()
		}
	}
}
