package wsdashboard

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func sceneryTestEvent(t *testing.T, events <-chan sceneryEvent, name string) sceneryEvent {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case event, ok := <-events:
		if !ok || event.name != name {
			t.Fatalf("wanted %s, received %s %s (open=%t)", name, event.name, event.data, ok)
		}
		return event
	case <-timer.C:
		t.Fatalf("waiting for %s event", name)
	}
	return sceneryEvent{}
}
func sceneryTestTick(t *testing.T, ticks chan<- time.Time, done <-chan struct{}) {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case ticks <- time.Now():
	case <-timer.C:
		t.Fatal("poller did not accept tick")
	}
	wstestutil.WaitSignal(t, "complete Dev poll", done)
}

func TestSceneryPackPollOperations(t *testing.T) {
	s, opts, dir := sceneryTestDev(t)
	sceneryTestOldTimes(t, dir)
	sceneryTestRegister(t, s, opts, dir)
	ops := map[string]int{}
	s.trace = func(op string) { ops[op]++ }
	s.pollDev(opts, nil)
	want := map[string]int{"open": 1, "stat": 3, "readdir": 1, "close": 1}
	if !reflect.DeepEqual(ops, want) {
		t.Fatalf("unchanged 2-file folder: %v, want %v", ops, want)
	}
	t.Logf("one registered unchanged folder, N=2 files: 6 file operations/tick: %v", ops)
	if _, err := s.changeDevFolder(opts, dir, true); err != nil {
		t.Fatal(err)
	}
	ops = map[string]int{}
	for i := 0; i < 5; i++ {
		s.pollDev(opts, nil)
	}
	if len(ops) != 0 {
		t.Fatalf("empty Dev poll touched files: %v", ops)
	}
	t.Log("no registered folders: 0 file operations/tick")
}

func TestSceneryPackPollLifecycle(t *testing.T) {
	s, opts, dir := sceneryTestDev(t)
	ticks := make(chan time.Time)
	started, stopped, polled := make(chan struct{}, 8), make(chan struct{}, 8), make(chan struct{}, 8)
	var starts atomic.Int32
	s.devTick = func() (<-chan time.Time, func()) {
		starts.Add(1)
		started <- struct{}{}
		return ticks, func() { stopped <- struct{}{} }
	}
	s.devPollDone = func() { polled <- struct{}{} }
	events, release := s.subscribeScenery(opts, nil)
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	s.events.mu.Lock()
	absent := s.events.run == nil
	s.events.mu.Unlock()
	if !absent || starts.Load() != 0 {
		t.Fatal("poller exists without folder")
	}
	sceneryTestRegister(t, s, opts, dir)
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	wstestutil.WaitSignal(t, "poll started on register", started)
	sceneryTestTick(t, ticks, polled)
	release()
	wstestutil.WaitSignal(t, "poll stopped on last unsubscribe", stopped)
	s.events.mu.Lock()
	absent = s.events.run == nil
	s.events.mu.Unlock()
	if !absent {
		t.Fatal("release did not join poller")
	}
	if starts.Load() != 1 {
		t.Fatal("unexpected poll restart")
	}
	events, release = s.subscribeScenery(opts, nil)
	defer release()
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	wstestutil.WaitSignal(t, "poll restarted on subscribe", started)
	if _, err := s.changeDevFolder(opts, dir, true); err != nil {
		t.Fatal(err)
	}
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	wstestutil.WaitSignal(t, "poll stopped on last unregister", stopped)
	wstestutil.Wait(t, "poll goroutine absent after unregister", func() (bool, string) {
		s.events.mu.Lock()
		defer s.events.mu.Unlock()
		return s.events.run == nil, fmt.Sprintf("run=%p", s.events.run)
	})
	sceneryTestRegister(t, s, opts, dir)
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	wstestutil.WaitSignal(t, "poll restarted on register", started)
	release()
	wstestutil.WaitSignal(t, "second poll stopped on unsubscribe", stopped)
	// A registered folder alone starts no poller.
	if starts.Load() != 3 {
		t.Fatalf("starts=%d", starts.Load())
	}
}

func TestSceneryPackEventsHTTP(t *testing.T) {
	d := authFixture(t)
	_, opts, dir := sceneryTestDev(t)
	d.config = &ConfigBackend{Options: opts}
	ticks := make(chan time.Time)
	started, polled := make(chan struct{}, 8), make(chan struct{}, 8)
	d.sceneryPacks.devTick = func() (<-chan time.Time, func()) {
		started <- struct{}{}
		return ticks, func() {}
	}
	d.sceneryPacks.devPollDone = func() { polled <- struct{}{} }
	d.stop = make(chan struct{})
	mux := http.NewServeMux()
	d.registerSceneryPackRoutes(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	response, err := server.Client().Get(server.URL + sceneryPacksRoute + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || response.Header.Get("Content-Type") != "text/event-stream" || response.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("SSE headers: %d %v", response.StatusCode, response.Header)
	}
	events := make(chan sceneryEvent, 64)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer close(events)
		scanner := bufio.NewScanner(response.Body)
		var event sceneryEvent
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				event.name = strings.TrimPrefix(line, "event: ")
			}
			if strings.HasPrefix(line, "data: ") {
				event.data = []byte(strings.TrimPrefix(line, "data: "))
			}
			if line == "" && event.name != "" {
				events <- event
				event = sceneryEvent{}
			}
		}
	}()
	defer func() { _ = response.Body.Close(); wstestutil.WaitSignal(t, "SSE reader exited", readerDone) }()
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	before := sceneryTestRegister(t, &d.sceneryPacks, opts, dir)
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	wstestutil.WaitSignal(t, "SSE subscriber starts poll", started)
	rev := before.byID["sample"].entry.Rev
	if err = os.WriteFile(filepath.Join(dir, "main.glsl"), []byte("// changed GLSL\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sceneryTestTick(t, ticks, polled)
	change := sceneryTestEvent(t, events, "scenery-pack")
	var payload struct {
		ID, Layer, Rev, PreviousRev string
		Files                       []string
	}
	if err = json.Unmarshal(change.data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ID != "sample" || payload.Layer != "dev" || payload.PreviousRev != rev || payload.Rev == rev || !reflect.DeepEqual(payload.Files, []string{"main.glsl"}) {
		t.Fatalf("revision event: %s", change.data)
	}
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	good := payload.Rev
	if err = os.WriteFile(filepath.Join(dir, sceneryPackManifestName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	sceneryTestTick(t, ticks, polled)
	invalid := sceneryTestEvent(t, events, "scenery-pack-error")
	var issue struct{ ID, File, Message string }
	if json.Unmarshal(invalid.data, &issue) != nil || issue.ID != "sample" || issue.File != sceneryPackManifestName || issue.Message == "" {
		t.Fatalf("error event: %s", invalid.data)
	}
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	serve := func() {
		r := httptest.NewRequest("GET", sceneryPacksRoute+"/sample/files/main.glsl?rev="+good, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 || w.Body.String() != "// changed GLSL\n" {
			t.Fatalf("last-good file lost: %d %s", w.Code, w.Body)
		}
	}
	serve()
	// The real explicit reload route retains last-good Dev data and emits even
	// when its resulting catalog is identical.
	r := httptest.NewRequest("POST", server.URL+sceneryPacksRoute+"/reload", nil)
	r.Host = strings.TrimPrefix(server.URL, "http://")
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Origin", server.URL)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("reload: %d %s", w.Code, w.Body)
	}
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	serve()
	// Recovery without a content revision change still publishes validity.
	if err = os.WriteFile(filepath.Join(dir, sceneryPackManifestName), sceneryTestFiles(t, "sample", "")[sceneryPackManifestName].Data, 0600); err != nil {
		t.Fatal(err)
	}
	sceneryTestTick(t, ticks, polled)
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	if _, err = d.sceneryPacks.changeDevFolder(opts, dir, true); err != nil {
		t.Fatal(err)
	}
	sceneryTestEvent(t, events, "scenery-pack-catalog")
}

func TestSceneryPackPollRacyAndAffectedOnly(t *testing.T) {
	s, opts, dir := sceneryTestDev(t)
	other := t.TempDir()
	sceneryTestWrite(t, other, sceneryTestFiles(t, "other", "unchanged"))
	sceneryTestOldTimes(t, dir)
	sceneryTestOldTimes(t, other)
	initial := sceneryTestRegister(t, s, opts, dir)
	sceneryTestRegister(t, s, opts, other)
	canonicalOther, _ := filepath.EvalSymlinks(other)
	var mu sync.Mutex
	readParents := []string{}
	s.open = func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		if parent != nil && !directory {
			mu.Lock()
			readParents = append(readParents, parent.Name())
			mu.Unlock()
		}
		return openCompanionPackEntry(parent, name, directory)
	}
	glsl := filepath.Join(dir, "main.glsl")
	data, err := os.ReadFile(glsl)
	if err != nil {
		t.Fatal(err)
	}
	// Equal-size and equal-mtime edit inside the two-second slack must reread.
	stamp := time.Unix(1700000000, 0)
	if err = os.Chtimes(glsl, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	s.devNow = func() time.Time { return stamp.Add(time.Second) }
	s.rebuildDev(opts, dir)
	data[len(data)-1] ^= 1
	if err = os.WriteFile(glsl, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(glsl, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	readParents = nil
	s.pollDev(opts, nil)
	current := s.active.Load()
	if current.byID["sample"].entry.Rev == initial.byID["sample"].entry.Rev {
		t.Fatal("racy same-size same-mtime edit lost")
	}
	if len(readParents) == 0 {
		t.Fatal("racy file not reread")
	}
	for _, parent := range readParents {
		if parent == canonicalOther {
			t.Fatal("unaffected pack reread")
		}
	}
}

func TestSceneryPackEventsSlowSubscriberAndStop(t *testing.T) {
	s, opts, dir := sceneryTestDev(t)
	ticks := make(chan time.Time)
	started := make(chan struct{}, 1)
	stopped := make(chan struct{}, 1)
	s.devTick = func() (<-chan time.Time, func()) {
		started <- struct{}{}
		return ticks, func() { stopped <- struct{}{} }
	}
	sceneryTestRegister(t, s, opts, dir)
	daemonStop := make(chan struct{})
	events, release := s.subscribeScenery(opts, daemonStop)
	defer release()
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	wstestutil.WaitSignal(t, "poll started", started)
	close(daemonStop)
	wstestutil.WaitSignal(t, "daemon stop stopped poll", stopped)
	// Overflow never blocks publication under scanMu.
	for i := 0; i < 70; i++ {
		s.reload(opts)
	}
	s.events.mu.Lock()
	count := len(s.events.subscribers)
	s.events.mu.Unlock()
	if count != 0 {
		t.Fatal("slow subscriber was not disconnected")
	}
}

func TestSceneryPackEventsMethods(t *testing.T) {
	d := authFixture(t)
	r := authRequest("POST", sceneryPacksRoute+"/events", "")
	w := httptest.NewRecorder()
	d.handleSceneryPackEvents(w, r)
	sceneryTestJSONError(t, w, 405)
	if d.sceneryPacks.active.Load() != nil {
		t.Fatal("wrong method scanned packs")
	}
}

func TestSceneryPackInvalidIDEventKeepsServingID(t *testing.T) {
	s, opts, dir := sceneryTestDev(t)
	initial := sceneryTestRegister(t, s, opts, dir)
	// Keep this unit independent of wall-clock polling; rebuild drives publication.
	s.devTick = func() (<-chan time.Time, func()) { return nil, func() {} }
	events, release := s.subscribeScenery(opts, nil)
	defer release()
	sceneryTestEvent(t, events, "scenery-pack-catalog")
	manifest := sceneryTestFiles(t, "sample", "")[sceneryPackManifestName].Data
	invalid := strings.ReplaceAll(string(manifest), `"sample"`, `"BadID"`)
	if err := os.WriteFile(filepath.Join(dir, sceneryPackManifestName), []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	current := s.rebuildDev(opts, dir)
	event := sceneryTestEvent(t, events, "scenery-pack-error")
	var payload struct{ ID string }
	if json.Unmarshal(event.data, &payload) != nil || payload.ID != "sample" {
		t.Fatalf("error must identify the retained serving pack: %s", event.data)
	}
	if current.byID["sample"].entry.Rev != initial.byID["sample"].entry.Rev {
		t.Fatal("invalid id discarded last-good bytes")
	}
}

func TestSceneryPackEventsWebSocket(t *testing.T) {
	d := authFixture(t)
	_, opts, dir := sceneryTestDev(t)
	d.config = &ConfigBackend{Options: opts}
	d.keepAlive = time.Minute
	d.sceneryPacks.devTick = func() (<-chan time.Time, func()) { return nil, func() {} }
	mux := http.NewServeMux()
	d.registerSceneryPackRoutes(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	path := sceneryPacksRoute + "/events"
	if code := handshake(t, server.URL, path, strings.TrimPrefix(server.URL, "http://"), map[string]string{"Origin": "https://foreign.example"}); code != http.StatusForbidden {
		t.Fatalf("foreign Origin: %d", code)
	}
	client := openWS(t, server.URL, path, server.URL, true)
	next := func(name string) sseEvent {
		t.Helper()
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		defer timer.Stop()
		select {
		case event := <-client.events:
			if event.name != name {
				t.Fatalf("wanted %s, got %+v", name, event)
			}
			return event
		case <-timer.C:
			t.Fatalf("waiting for %s", name)
		}
		return sseEvent{}
	}
	next("scenery-pack-catalog")
	sceneryTestRegister(t, &d.sceneryPacks, opts, dir)
	next("scenery-pack-catalog")
	if err := os.WriteFile(filepath.Join(dir, "main.glsl"), []byte("// websocket revision\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d.sceneryPacks.rebuildDev(opts, dir)
	event := next("scenery-pack")
	var payload struct{ ID, Rev string }
	if json.Unmarshal([]byte(event.data), &payload) != nil || payload.ID != "sample" || payload.Rev == "" {
		t.Fatalf("revision frame: %s", event.data)
	}
	next("scenery-pack-catalog")
	client.conn.Close()
	wstestutil.Wait(t, "WebSocket releases scenery subscriber and poller", func() (bool, string) {
		d.sceneryPacks.events.mu.Lock()
		defer d.sceneryPacks.events.mu.Unlock()
		h := &d.sceneryPacks.events
		return len(h.subscribers) == 0 && h.run == nil, fmt.Sprintf("subscribers=%d run=%p", len(h.subscribers), h.run)
	})
}
