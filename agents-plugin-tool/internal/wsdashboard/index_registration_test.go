package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Sum every instrumented call site so moving an operation to a helper cannot
// make the hot-path regression disappear. Aggregate counters are not sites.
func registrationIO(before, after map[string]int64, file, op string) int64 {
	var n int64
	for site, count := range after {
		if strings.HasPrefix(site, "file_io_site:") && strings.Contains(site, file) &&
			(op == "" || strings.HasSuffix(site, ":"+op)) {
			n += count - before[site]
		}
	}
	return n
}

func registrationIndex(t *testing.T, dir string) *Index {
	t.Helper()
	x := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Now: func() time.Time { return testNow }, LabelLookup: func(string) string { return "" }})
	// Hold all listener-triggered rereads at their scheduling seam. Individual
	// tests explicitly release them through RefreshSession after assertions.
	x.registrationReread = func(string) {}
	x.listenRegistrations()
	t.Cleanup(x.Close)
	return x
}

func TestIndexRegistrationLockedWriteThroughAndRawClone(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	reg := register(t, dir, "lockedexit", project, testNow)
	x := registrationIndex(t, filepath.Join(dir, "."))
	x.opts.OwnedLive = func(string) bool { return true }
	x.Refresh()
	unlock, err := LockRegistration(dir, reg.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	reg.EndedAt, reg.HostStopped = stampFor(testNow), true
	exit := 7
	reg.HostExitCode = &exit
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	raw, ok := x.Registration(reg.ReplyID)
	row, found := x.Session(reg.ReplyID)
	if !ok || !found || !raw.equal(reg) || !row.HostStopped || row.EndedAt != reg.EndedAt {
		t.Fatalf("write-through: raw=%+v row=%+v found=%v/%v", raw, row, ok, found)
	}
	*raw.HostExitCode = 99
	if again, _ := x.Registration(reg.ReplyID); *again.HostExitCode != exit {
		t.Fatal("raw registration shares pointer fields")
	}
	if got := registrationIO(before, wsstate.FileIOCounters(), "", ""); got != 0 {
		t.Fatalf("RAM write-through lookup touched files: %d", got)
	}
	// Raw lookup never receives the runner's effective heartbeat/closure.
	reg.EndedAt, reg.HeartbeatAt = "", stampFor(testNow.Add(-time.Hour))
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	raw, _ = x.Registration(reg.ReplyID)
	row, _ = x.Session(reg.ReplyID)
	if raw.HeartbeatAt != reg.HeartbeatAt || row.HeartbeatAt == raw.HeartbeatAt {
		t.Fatalf("raw/effective heartbeat mixed: raw=%s effective=%s", raw.HeartbeatAt, row.HeartbeatAt)
	}
}

func TestIndexRegistrationRemovalVisibilityAndDeferredHooks(t *testing.T) {
	dir := t.TempDir()
	reg := register(t, dir, "removedrow", t.TempDir(), testNow)
	x := registrationIndex(t, dir)
	x.Refresh()
	removed, changed := 0, 0
	x.opts.OnRemove = func(id string, last Registration) {
		removed++
		if id != reg.ReplyID || !last.equal(reg) {
			t.Errorf("removal lost last registration: %s %+v", id, last)
		}
	}
	x.opts.OnChange = func(string) { changed++ }
	for i := 0; i < 2; i++ {
		if err := RemoveRegistration(dir, reg.ReplyID); err != nil {
			t.Fatal(err)
		}
		before := wsstate.FileIOCounters()
		if _, ok := x.Session(reg.ReplyID); ok {
			t.Fatal("removed row still indexed")
		}
		if _, ok := x.Registration(reg.ReplyID); ok || len(x.Sessions()) != 0 {
			t.Fatal("removed registration visible to a RAM reader")
		}
		if n := registrationIO(before, wsstate.FileIOCounters(), "", ""); n != 0 {
			t.Fatalf("removal lookup performed %d file operations", n)
		}
	}
	if removed != 0 || changed != 0 {
		t.Fatal("listener ran a lane hook synchronously")
	}
	x.Refresh()
	if removed != 1 || changed != 1 {
		t.Fatalf("deferred hooks: removed=%d changed=%d", removed, changed)
	}
}

func TestIndexRegistrationRefreshWaitsForRemovalHooks(t *testing.T) {
	dir := t.TempDir()
	reg := register(t, dir, "removalhook", t.TempDir(), testNow)
	x := registrationIndex(t, dir)
	x.Refresh()
	removed, entered, release, completed := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	releaseHook := func() { once.Do(func() { close(release) }) }
	t.Cleanup(releaseHook)
	x.opts.OnRemove = func(string, Registration) { close(removed) }
	x.opts.OnChange = func(string) {
		close(entered)
		<-release
		close(completed)
	}
	x.registrationReread = nil // Exercise the listener's actual async drain.
	if err := RemoveRegistration(dir, reg.ReplyID); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "listener removal hook entered", entered)
	wstestutil.WaitSignal(t, "listener OnRemove completed", removed)
	x.mu.Lock()
	pending, present := x.registrations[reg.ReplyID].removed != nil, x.sessions[reg.ReplyID] != nil
	x.mu.Unlock()
	if pending || present {
		t.Fatal("fixture has not consumed the removal tombstone")
	}
	done := make(chan struct{})
	go func() { x.Refresh(); close(done) }()
	t.Cleanup(func() {
		releaseHook()
		wstestutil.WaitSignal(t, "refresh exited", done)
	})
	// Two holders prove Refresh reached the occupied lane. Also observe an
	// early return so the broken implementation fails without a timing window.
	wstestutil.Wait(t, "refresh joined removal lane or returned", func() (bool, string) {
		select {
		case <-done:
			return true, "refresh returned"
		default:
		}
		x.lanesMu.Lock()
		l := x.lanes[reg.ReplyID]
		joined := l != nil && l.refs == 2
		x.lanesMu.Unlock()
		return joined, "waiting for refresh to hold removal lane"
	})
	select {
	case <-done:
		t.Fatal("refresh returned before the removal hook completed")
	default:
	}
	releaseHook()
	wstestutil.WaitSignal(t, "refresh completed after removal hook", done)
	select {
	case <-completed:
	default:
		t.Fatal("refresh did not wait for removal hook completion")
	}
}

func TestIndexRegistrationReadCannotOverwriteListener(t *testing.T) {
	for _, remove := range []bool{false, true} {
		for _, phase := range []string{"registration", "source", "sweep-registration", "sweep-source"} {
			t.Run(fmt.Sprintf("remove=%v/%s", remove, phase), func(t *testing.T) {
				dir := t.TempDir()
				reg := register(t, dir, "racingrow", t.TempDir(), testNow)
				x := registrationIndex(t, dir)
				x.Refresh()
				if phase == "sweep-registration" {
					// Unchanged sweeps reuse the listing. Revalidation keeps this
					// fixture on the fresh registration-read race it exercises.
					x.registrationList = func(dir string, failed func(string, error), row func(Registration, wsstate.DirStamp, bool, bool)) ([]Registration, error) {
						return readRegistrationsDetailed(dir, failed, func(reg Registration, stamp wsstate.DirStamp, changed, revalidated bool) {
							row(reg, stamp, changed, true)
						})
					}
				}
				entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
				if strings.HasSuffix(phase, "registration") {
					x.registrationRead = func(dir, id string) (Registration, error) {
						old, err := ReadRegistrationFresh(dir, id)
						close(entered)
						<-release
						return old, err
					}
				} else {
					x.opts.Source = registrationBlockedSource{entered: entered, release: release}
				}
				t.Cleanup(func() { close(release); wstestutil.WaitSignal(t, "blocked index read exit", done) })
				go func() {
					if strings.HasPrefix(phase, "sweep-") {
						x.Refresh()
					} else {
						x.RefreshSession(reg.ReplyID)
					}
					close(done)
				}()
				wstestutil.WaitSignal(t, "old registration captured", entered)
				if remove {
					if err := RemoveRegistration(dir, reg.ReplyID); err != nil {
						t.Fatal(err)
					}
				} else {
					reg.EndedAt, reg.HostStopped = stampFor(testNow), true
					if err := WriteRegistration(dir, reg); err != nil {
						t.Fatal(err)
					}
				}
				// Release exactly the captured read, then assert before any trailing
				// reread. The listener scheduling seam keeps that reread parked.
				release <- struct{}{}
				wstestutil.WaitSignal(t, "old index read applied or rejected", done)
				raw, ok := x.Registration(reg.ReplyID)
				row, found := x.Session(reg.ReplyID)
				if remove {
					if ok || found || len(x.Sessions()) != 0 {
						t.Fatal("old disk read resurrected removed row")
					}
				} else if !ok || !found || !raw.equal(reg) || !row.HostStopped {
					t.Fatalf("old disk read replaced listener row: raw=%+v row=%+v", raw, row)
				}
			})
		}
	}
}

type registrationBlockedSource struct{ entered, release chan struct{} }

func (s registrationBlockedSource) ReadSession(Registration) (SessionData, bool, error) {
	close(s.entered)
	<-s.release
	return SessionData{Fingerprint: "old-read"}, true, nil
}

func TestIndexRegistrationPruneHidesBeforeReread(t *testing.T) {
	dir := t.TempDir()
	reg := register(t, dir, "prunedrow", t.TempDir(), testNow.Add(-2*RegistryRetention))
	x := registrationIndex(t, dir)
	x.Refresh()
	x.Settle() // Join deferred cold hydration before installing the held reread seam.
	d := &Daemon{dir: dir, index: x}
	var scheduled atomic.Int32
	x.registrationReread = func(id string) {
		scheduled.Add(1)
		if _, ok := x.Session(id); ok {
			t.Error("prune scheduled reread before hiding row")
		}
	}
	if n, handled := d.PruneRegistrationsFor(dir, testNow, RegistryRetention); !handled || n != 1 {
		t.Fatalf("pruned=%d handled=%v", n, handled)
	}
	if scheduled.Load() == 0 {
		t.Fatal("prune did not reach held reread seam")
	}
	if _, ok := x.Session(reg.ReplyID); ok {
		t.Fatal("pruned row visible before held reread")
	}
	if _, ok := x.Registration(reg.ReplyID); ok {
		t.Fatal("pruned raw registration visible")
	}
}

func TestIndexRegistrationListenerIsolationAndClose(t *testing.T) {
	a, b, project := t.TempDir(), t.TempDir(), t.TempDir()
	reg := register(t, a, "sharedid", project, testNow)
	register(t, b, reg.ReplyID, project, testNow)
	x, y := registrationIndex(t, a), registrationIndex(t, b)
	x.Refresh()
	y.Refresh()
	reg.HostStopped = true
	if err := WriteRegistration(a, reg); err != nil {
		t.Fatal(err)
	}
	if row, _ := y.Registration(reg.ReplyID); row.HostStopped {
		t.Fatal("registration listener crossed registry roots")
	}
	x.Close()
	reg.HostStopped = false
	if err := WriteRegistration(a, reg); err != nil {
		t.Fatal(err)
	}
	if row, _ := x.Registration(reg.ReplyID); !row.HostStopped {
		t.Fatal("closed index still receives writes")
	}
	if row, ok := x.Registration("unknownrow"); ok || row.ReplyID != "" {
		t.Fatal("unknown row unexpectedly indexed")
	}
}

func TestIndexRegistrationExternalWriterConverges(t *testing.T) {
	dir := t.TempDir()
	reg := register(t, dir, "externalrow", t.TempDir(), testNow)
	x := registrationIndex(t, dir)
	x.Refresh()
	for _, nudge := range []bool{true, false} {
		reg.HostStopped = !reg.HostStopped
		raw, err := json.Marshal(reg)
		if err != nil {
			t.Fatal(err)
		}
		// Deliberately bypass WriteRegistration: represents another process.
		if err := os.WriteFile(RegistrationPath(dir, reg.ReplyID), raw, 0600); err != nil {
			t.Fatal(err)
		}
		if held, _ := x.Registration(reg.ReplyID); held.HostStopped == reg.HostStopped {
			t.Fatal("fixture unexpectedly notified listener")
		}
		if nudge {
			if !x.Nudge(reg.ReplyID, reg.Project) {
				t.Fatal("external session nudge rejected")
			}
			x.Settle()
		} else {
			x.Refresh()
		}
		if got, ok := x.Registration(reg.ReplyID); !ok || !got.equal(reg) {
			t.Fatalf("external registration failed to converge: %+v", got)
		}
	}
}

func TestIndexRegistrationRoutedReadersZeroIO(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	const count = 8
	for i := 0; i < count; i++ {
		register(t, dir, fmt.Sprintf("routed%03d", i), project, testNow)
	}
	x := registrationIndex(t, dir)
	x.Refresh()
	d := &Daemon{dir: dir, index: x}
	for _, caller := range []string{"lookup", "guide", "hiring", "readError"} {
		before := wsstate.FileIOCounters()
		for i := 0; i < count; i++ {
			id := fmt.Sprintf("routed%03d", i)
			switch caller {
			case "lookup":
				if _, err := d.readIndexedRegistration(id); err != nil {
					t.Fatal(err)
				}
			case "guide":
				d.guideOwnerLive(id)
			case "hiring":
				req := httptest.NewRequest(http.MethodGet, "/s/"+id+"/hiring", nil)
				req.RemoteAddr = "127.0.0.1:12345"
				req.Host = "localhost:12345"
				res := httptest.NewRecorder()
				d.handleHiringFlag(res, req, id)
				if res.Code != http.StatusOK {
					t.Fatalf("hiring status=%d", res.Code)
				}
			case "readError":
				if err := x.readError(id); err != nil {
					t.Fatal(err)
				}
			}
		}
		after := wsstate.FileIOCounters()
		if n := registrationIO(before, after, "", ""); n != 0 {
			t.Fatalf("%s: all-site I/O=%d", caller, n)
		}
		if n := registrationIO(before, after, "registry.go", "stat") + registrationIO(before, after, "registry.go", "read_file"); n != 0 {
			t.Fatalf("%s: registration I/O=%d", caller, n)
		}
	}
	reg := register(t, dir, "notindexed", project, testNow)
	if _, ok := x.Registration(reg.ReplyID); ok {
		t.Fatal("unindexed write inserted a row")
	}
	before := wsstate.FileIOCounters()
	if _, err := d.readIndexedRegistration(reg.ReplyID); err != nil {
		t.Fatal(err)
	}
	after := wsstate.FileIOCounters()
	if n := registrationIO(before, after, "", "stat"); n != 1 {
		t.Fatalf("fallback stats=%d", n)
	}
	if n := registrationIO(before, after, "", "read_file"); n != 1 {
		t.Fatalf("fallback reads=%d", n)
	}
	// The sweep's error map is authoritative once loaded, including absent IDs.
	x.retry("notindexed")
	before = wsstate.FileIOCounters()
	if x.readError("notindexed") == nil || x.readError("absentrow") != nil {
		t.Fatal("loaded read errors lost authority")
	}
	if n := registrationIO(before, wsstate.FileIOCounters(), "", ""); n != 0 {
		t.Fatalf("loaded errors touched %d files", n)
	}
}

func TestIndexRegistrationOwnedLivePassUsesRawRAM(t *testing.T) {
	dir := t.TempDir()
	reg := register(t, dir, "ownedlive", t.TempDir(), testNow)
	x := registrationIndex(t, dir)
	x.opts.OwnedLive = func(string) bool { return true }
	x.Refresh()
	// With a counted file seam, owned live-only and full reads must use raw
	// RAM; an unowned live-only read must reach the seam.
	reads := 0
	x.registrationRead = func(dir, id string) (Registration, error) {
		reads++
		return ReadRegistrationFresh(dir, id)
	}
	before := wsstate.FileIOCounters()
	x.RereadLive(reg.ReplyID)
	x.Settle()
	after := wsstate.FileIOCounters()
	// Project-existence validation is unchanged. Count it across all sites,
	// alongside the eliminated registration stat/read pair.
	if reads != 0 || registrationIO(before, after, "", "stat") != 1 || registrationIO(before, after, "", "read_file") != 0 || registrationIO(before, after, "registry.go", "stat") != 0 {
		t.Fatal("owned live-only pass read a registration")
	}
	x.RefreshSession(reg.ReplyID)
	if reads != 0 {
		t.Fatalf("owned full pass read a registration: reads=%d", reads)
	}
	x.opts.OwnedLive = nil
	x.RereadLive(reg.ReplyID)
	x.Close() // Flush the normal reread cooldown without a wall-clock wait.
	if reads != 1 {
		t.Fatalf("unowned live pass reads=%d, want 1", reads)
	}
}

// An owned FULL point read (RefreshSession) reuses the raw registration
// exactly like the live-only pass: no registration stat/read reaches disk,
// while the separate project-root existence stat stays. An unowned full
// read revalidates both from disk. The current in-process writer change
// is already visible in raw RAM before either read.
func TestOwnedLiveFullReadLaneReusesRawWithoutRegistrationIO(t *testing.T) {
	dir := t.TempDir()
	project := t.TempDir()
	reg := register(t, dir, "fullowned", project, testNow)
	x := registrationIndex(t, dir)
	owned := true
	var returns []bool
	x.opts.OwnedLive = func(string) bool { returns = append(returns, owned); return owned }
	x.Refresh()
	x.Settle()

	writer := reg
	writer.HostStopped = true
	if err := WriteRegistration(dir, writer); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	if raw, ok := x.Registration("fullowned"); !ok || !raw.HostStopped {
		t.Fatalf("in-process writer change not visible synchronously: %+v, %v", raw, ok)
	}
	if n := registrationIO(before, wsstate.FileIOCounters(), "", ""); n != 0 {
		t.Fatalf("raw RAM lookup touched files: %d", n)
	}

	reads := 0
	x.registrationRead = func(dir, id string) (Registration, error) {
		reads++
		return ReadRegistrationFresh(dir, id)
	}
	returns = nil
	before = wsstate.FileIOCounters()
	x.RefreshSession("fullowned")
	after := wsstate.FileIOCounters()
	if len(returns) < 2 || !returns[0] || !returns[1] {
		t.Fatalf("full read ownership returns=%v, want gate+recheck [true true ...]", returns)
	}
	if reads != 0 {
		t.Fatalf("owned full pass read a registration: reads=%d", reads)
	}
	// Exactly one stat remains: the separate project-root existence check.
	// The registration file's own stat (registry.go) and read are gone.
	if n := registrationIO(before, after, "", "stat"); n != 1 {
		t.Fatalf("owned full pass total stats=%d, want 1 (project root only)", n)
	}
	if n := registrationIO(before, after, "registry.go", "stat"); n != 0 {
		t.Fatalf("owned full pass registration stats=%d, want 0", n)
	}
	if n := registrationIO(before, after, "", "read_file"); n != 0 {
		t.Fatalf("owned full pass file reads=%d, want 0", n)
	}
	if raw, ok := x.Registration("fullowned"); !ok || !raw.HostStopped {
		t.Fatalf("owned full pass lost writer change: %+v, %v", raw, ok)
	}

	// Unowned, the same full pass must re-stat and re-read the registration.
	owned = false
	reads = 0
	before = wsstate.FileIOCounters()
	x.RefreshSession("fullowned")
	after = wsstate.FileIOCounters()
	if reads != 1 {
		t.Fatalf("unowned full pass reads=%d, want 1", reads)
	}
	if n := registrationIO(before, after, "registry.go", "stat"); n == 0 {
		t.Fatal("unowned full pass skipped the registration stat")
	}
	if n := registrationIO(before, after, "", "read_file"); n == 0 {
		t.Fatal("unowned full pass skipped the registration read")
	}
	if raw, ok := x.Registration("fullowned"); !ok || !raw.HostStopped {
		t.Fatalf("unowned full pass lost disk row: %+v, %v", raw, ok)
	}
}

func TestIndexRegistrationReadErrorBeforeLoadStaysFresh(t *testing.T) {
	dir := t.TempDir()
	reg := register(t, dir, "unreadablerow", t.TempDir(), testNow)
	x := registrationIndex(t, dir)
	if err := os.WriteFile(RegistrationPath(dir, reg.ReplyID), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	if x.readError(reg.ReplyID) == nil {
		t.Fatal("startup readError ignored unreadable registration")
	}
	after := wsstate.FileIOCounters()
	if registrationIO(before, after, "", "stat") != 1 || registrationIO(before, after, "", "read_file") != 1 {
		t.Fatal("startup readError did not read registration afresh")
	}
}

func TestIndexRegistrationStartupReconcileSchedulesFreshRead(t *testing.T) {
	dir := t.TempDir()
	reg := register(t, dir, "reconciledrow", t.TempDir(), testNow)
	x := registrationIndex(t, dir)
	scheduled := 0
	x.registrationReread = func(string) { scheduled++ }
	x.opts.ReconcileRegistration = func(reg Registration) Registration {
		reg.HostStopped = true
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		return reg
	}
	x.Refresh()
	// Reconciliation writes once before insertion (new-ID discovery), then
	// again during its lane read (freshness). Both writes must schedule a nudge.
	if scheduled != 2 {
		t.Fatalf("startup reconciliation trailing reads=%d", scheduled)
	}
	x.RefreshSession(reg.ReplyID)
	if row, ok := x.Registration(reg.ReplyID); !ok || !row.HostStopped {
		t.Fatalf("startup reconciliation failed to converge: %+v %v", row, ok)
	}
}

func TestIndexRegistrationHeartbeatAndNoopKeepRevision(t *testing.T) {
	dir := t.TempDir()
	reg := register(t, dir, "heartbeatrow", t.TempDir(), testNow)
	x := registrationIndex(t, dir)
	x.Refresh()
	before, _ := x.Session(reg.ReplyID)
	changes := 0
	x.opts.OnChange = func(string) { changes++ }
	for _, beat := range []time.Time{testNow, testNow.Add(time.Minute)} {
		reg.HeartbeatAt = stampFor(beat)
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		x.RefreshSession(reg.ReplyID)
		row, _ := x.Session(reg.ReplyID)
		if row.Rev != before.Rev || changes != 0 {
			t.Fatalf("heartbeat changed revision/hooks: rev=%d hooks=%d", row.Rev, changes)
		}
	}
	reg.HostStopped = true
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	x.RefreshSession(reg.ReplyID)
	if row, _ := x.Session(reg.ReplyID); row.Rev != before.Rev+1 || changes != 1 {
		t.Fatalf("write revision/hooks: rev=%d hooks=%d", row.Rev, changes)
	}
}

func TestIndexRegistrationFailedStartupUninstallsListener(t *testing.T) {
	dir := t.TempDir()
	_, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Sessions: newFakeSource(), OnMetaReady: func(d *Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
		if err := os.Mkdir(filepath.Join(dir, endpointFileName), 0700); err != nil {
			t.Fatal(err)
		}
	}})
	if err == nil {
		t.Fatal("fixture did not fail endpoint publication")
	}
	registrationListeners.Lock()
	defer registrationListeners.Unlock()
	if len(registrationListeners.byDir[filepath.Clean(dir)]) != 0 {
		t.Fatal("failed daemon retained registration listener")
	}
}
