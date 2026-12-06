package wsdashboard

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

type sceneryEvent struct {
	name string
	data []byte
}
type sceneryPollRun struct {
	stop, done chan struct{}
	stopping   bool
}
type sceneryEventHub struct {
	mu          sync.Mutex
	subscribers map[chan sceneryEvent]bool
	run         *sceneryPollRun
	folders     int
	opts        wsconfig.Options
	stop        <-chan struct{}
}

func (s *SceneryPackStore) sendSceneryEventLocked(name string, value any) {
	raw, _ := json.Marshal(value)
	for subscriber := range s.events.subscribers {
		select {
		case subscriber <- sceneryEvent{name, raw}:
		default:
			// Disconnect a slow client instead of dropping a revision it needs.
			delete(s.events.subscribers, subscriber)
			close(subscriber)
		}
	}
}
func (s *SceneryPackStore) catalogEventLocked(rev string) {
	s.sendSceneryEventLocked("scenery-pack-catalog", struct {
		Rev string `json:"rev"`
	}{rev})
}

func (s *SceneryPackStore) sceneryCatalogChanged(previous, current *scenerySnapshot) {
	h := &s.events
	h.mu.Lock()
	defer h.mu.Unlock()
	h.folders = len(current.dev)
	before := map[string]sceneryPackResult{}
	if previous != nil {
		for _, result := range previous.dev {
			before[result.folder] = result
		}
	}
	for _, result := range current.dev {
		old := before[result.folder]
		issues := sceneryDevIssues(current, result.folder)
		oldIssues := sceneryDevIssues(previous, result.folder)
		if len(issues) > 0 && !reflect.DeepEqual(oldIssues, issues) {
			for _, issue := range issues {
				id := issue.ID
				if result.pack != nil {
					id = result.pack.entry.ID
				}
				s.sendSceneryEventLocked("scenery-pack-error", struct {
					ID      string `json:"id"`
					File    string `json:"file,omitempty"`
					Message string `json:"message"`
				}{id, issue.File, issue.Message})
			}
		}
		if old.pack != nil && result.pack != nil && len(issues) == 0 &&
			(old.pack.entry.Rev != result.pack.entry.Rev || old.pack.entry.ID != result.pack.entry.ID) {
			s.sendSceneryEventLocked("scenery-pack", struct {
				ID          string   `json:"id"`
				Layer       string   `json:"layer"`
				Rev         string   `json:"rev"`
				PreviousRev string   `json:"previousRev"`
				Files       []string `json:"files"`
			}{result.pack.entry.ID, "dev", result.pack.entry.Rev, old.pack.entry.Rev, sceneryChangedFiles(old.pack, result.pack)})
		}
	}
	s.catalogEventLocked(current.catalog.Rev)
	s.reconcileSceneryPollLocked()
}

func sceneryDevIssues(snapshot *scenerySnapshot, folder string) []sceneryPackError {
	if snapshot == nil {
		return nil
	}
	var issues []sceneryPackError
	for _, issue := range snapshot.catalog.Errors {
		if issue.Layer == "dev" && issue.Path == folder {
			issues = append(issues, issue)
		}
	}
	return issues
}

// Called only with the hub lock, never waits for scanMu or a goroutine.
func (s *SceneryPackStore) reconcileSceneryPollLocked() {
	h := &s.events
	enabled := h.folders > 0 && len(h.subscribers) > 0
	select {
	case <-h.stop:
		enabled = false
	default:
	}
	if !enabled {
		if h.run != nil && !h.run.stopping {
			h.run.stopping = true
			close(h.run.stop)
		}
		return
	}
	if h.run != nil {
		return
	}
	run := &sceneryPollRun{stop: make(chan struct{}), done: make(chan struct{})}
	h.run = run
	opts, daemonStop := h.opts, h.stop
	go func() {
		ticks, stop := s.sceneryTicks()
		defer func() {
			stop()
			h.mu.Lock()
			h.run = nil
			close(run.done)
			s.reconcileSceneryPollLocked()
			h.mu.Unlock()
		}()
		for {
			select {
			case <-run.stop:
				return
			case <-daemonStop:
				return
			case <-ticks:
				s.pollDev(opts, run.stop)
				if s.devPollDone != nil {
					s.devPollDone()
				}
			}
		}
	}()
}

func (s *SceneryPackStore) sceneryTicks() (<-chan time.Time, func()) {
	if s.devTick != nil {
		return s.devTick()
	}
	ticker := time.NewTicker(time.Second)
	return ticker.C, ticker.Stop
}

func (s *SceneryPackStore) subscribeScenery(opts wsconfig.Options, stop <-chan struct{}) (<-chan sceneryEvent, func()) {
	s.snapshot(opts)
	s.scanMu.Lock()
	h := &s.events
	h.mu.Lock()
	if h.subscribers == nil {
		h.subscribers = map[chan sceneryEvent]bool{}
	}
	events := make(chan sceneryEvent, 64)
	h.subscribers[events] = true
	h.opts, h.stop = opts, stop
	h.folders = len(s.active.Load().dev)
	raw, _ := json.Marshal(struct {
		Rev string `json:"rev"`
	}{s.active.Load().catalog.Rev})
	events <- sceneryEvent{"scenery-pack-catalog", raw}
	s.reconcileSceneryPollLocked()
	h.mu.Unlock()
	s.scanMu.Unlock()
	return events, func() {
		h.mu.Lock()
		delete(h.subscribers, events)
		s.reconcileSceneryPollLocked()
		var done <-chan struct{}
		if h.run != nil && h.run.stopping {
			done = h.run.done
		}
		h.mu.Unlock()
		// The route releases outside scanMu, so joining a stopped poll is safe.
		if done != nil {
			<-done
		}
	}
}

func (d *Daemon) handleSceneryPackEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		sceneryWriteError(w, 405, "method not allowed")
		return
	}
	upgrade := wsUpgrade(r)
	if upgrade && !wsOriginAllowed(r) {
		http.Error(w, "cross-origin stream refused", http.StatusForbidden)
		return
	}
	flusher, canFlush := w.(http.Flusher)
	_, canHijack := w.(http.Hijacker)
	if (upgrade && !canHijack) || (!upgrade && !canFlush) {
		sceneryWriteError(w, 500, "streaming unsupported")
		return
	}
	events, release := d.sceneryPacks.subscribeScenery(d.companionOptions(), d.stop)
	defer release()
	run := func(sink streamSink) {
		interval := d.keepAlive
		if interval <= 0 {
			interval = 15 * time.Second
		}
		keepAlive := time.NewTicker(interval)
		defer keepAlive.Stop()
		for {
			select {
			case <-sink.gone():
				return
			case <-d.stop:
				return
			case <-keepAlive.C:
				if sink.keepAlive() != nil {
					return
				}
			case event, ok := <-events:
				if !ok || sink.event(event.name, event.data) != nil || sink.flush() != nil {
					return
				}
			}
		}
	}
	if upgrade {
		d.serveWebSocket(w, r, run)
		return
	}
	sink := newSSESink(w, r, flusher)
	defer func() { _ = sink.rc.SetWriteDeadline(time.Time{}) }()
	run(sink)
}
