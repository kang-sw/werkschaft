package wslockview

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

const unknownCount = -1

func checkQueueCounts(t *testing.T, counts execjob.LockQueueCounts, active, queued, ahead int) {
	t.Helper()
	value := func(n *int) int {
		if n == nil {
			return unknownCount
		}
		return *n
	}
	got := [3]int{value(counts.NonExclusiveActive), value(counts.NonExclusiveQueued), value(counts.ExclusiveAhead)}
	if want := [3]int{active, queued, ahead}; got != want {
		t.Fatalf("active, queued, ahead = %v, want %v (-1 means unknown)", got, want)
	}
}

func queueWake(t *testing.T, p *Projector, w WakeMeta) {
	t.Helper()
	if err := p.Wake(w); err != nil {
		t.Fatal(err)
	}
}

func TestExclusiveWaitLocalQueue(t *testing.T) {
	p, f := fixture(t)
	f.attempts = []wslock.Attempt{
		{ID: "active", Phase: "held", Slots: []int{0, 1}},
		{ID: "active", Phase: "waiting"},
		{ID: "exclusive", Phase: "held", Exclusive: true},
		{ID: "gone", Phase: "held", Liveness: wslock.Dead},
		{ID: "remote", Phase: "held"},
		{ID: "earlier", Phase: "waiting", Exclusive: true, Position: 9},
		{ID: "earlier", Phase: "waiting", Exclusive: true},
		{ID: "dead", Phase: "waiting", Exclusive: true, Liveness: wslock.Dead},
		{ID: "self", Phase: "waiting", Exclusive: true},
		{ID: "barrier", Phase: "waiting", Exclusive: true, Priority: wslock.PriorityUser, Position: 1},
		{ID: "later", Phase: "waiting"},
		{ID: "later", Phase: "waiting"},
		{ID: "gone-waiter", Phase: "waiting", Liveness: wslock.Dead},
	}
	p.Track("remote", execjob.LockMeta{Profile: "target", Lane: "build"})
	p.Track("self", execjob.LockMeta{Lane: "build", StartedAt: 11, Exclusive: true})
	before, _ := p.CountFileIO()
	got := p.CachedLockQueue("", "BUILD", "self")
	if got.State != "queued" || !got.ObservedWaiting || got.Position != 0 || got.EnqueuedAt != 11 {
		t.Fatalf("local waiter = %+v", got)
	}
	// Local slice order wins over display positions. Even work behind
	// a drain barrier belongs in the visible job count.
	checkQueueCounts(t, got.Counts, 1, 1, 1)
	if after, _ := p.CountFileIO(); after != before {
		t.Fatal("cached observation refreshed the lane")
	}
	if !p.BeginFence("self") || p.CachedLockQueue("", "build", "self").ObservedWaiting {
		t.Fatal("pending fence still permits a reminder")
	}
	p.EndFence("self", false)
	if !p.CachedLockQueue("", "build", "self").ObservedWaiting {
		t.Fatal("failed fence hid the current waiter")
	}

	refused := errors.New("snapshot unavailable")
	p.lanes["build"] = &hudChangesFailObserver{err: refused}
	if err := p.Refresh(); !errors.Is(err, refused) {
		t.Fatalf("failed refresh = %v", err)
	}
	if state, _ := p.CachedStatus("build", "self"); state != "queued" {
		t.Fatalf("expected retained display state, got %q", state)
	}
	got = p.CachedLockQueue("", "build", "self")
	if got.ObservedWaiting {
		t.Fatal("stale waiter authorized a reminder")
	}
	checkQueueCounts(t, got.Counts, unknownCount, unknownCount, unknownCount)
	p.lanes["build"] = f
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	if !p.CachedLockQueue("", "build", "self").ObservedWaiting {
		t.Fatal("refresh failed to restore waiting evidence")
	}
	f.attempts = append(f.attempts, wslock.Attempt{ID: "self", Phase: "held", Exclusive: true})
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got = p.CachedLockQueue("", "build", "self"); got.ObservedWaiting || got.State != "running" {
		t.Fatalf("holder also listed as waiting = %+v", got)
	}
}

func TestExclusiveWaitLocalFallback(t *testing.T) {
	p, requested := fixture(t)
	requested.attempts = []wslock.Attempt{{ID: "other", Phase: "waiting"}}
	if err := os.Mkdir(filepath.Join(p.root, wslock.DefaultLane), 0700); err != nil {
		t.Fatal(err)
	}
	p.lanes[wslock.DefaultLane] = &fakeObserver{attempts: []wslock.Attempt{
		{ID: "active", Phase: "held"},
		{ID: "self", Phase: "waiting", Position: 2},
	}}
	p.Track("self", execjob.LockMeta{Lane: "build", Exclusive: true})
	if got := p.CachedLockQueue("", "build", "self"); got.ObservedWaiting {
		t.Fatalf("inferred fallback before wake: %+v", got)
	}
	queueWake(t, p, WakeMeta{Domain: "self", Lane: wslock.DefaultLane, Event: "queued", Details: Details{LaneFallback: true, RequestedLane: "BUILD", EnqueuedAt: 77}})
	got := p.CachedLockQueue("", "build", "self")
	if !got.ObservedWaiting || got.Position != 2 || got.EnqueuedAt != 77 {
		t.Fatalf("fallback = %+v", got)
	}
	checkQueueCounts(t, got.Counts, 1, 0, 0)
	for _, status := range []func(string, string) (string, int){p.Status, p.CachedStatus} {
		if state, pos := status("build", "self"); state != "queued" || pos != 2 {
			t.Fatalf("effective status = %q %d", state, pos)
		}
	}
}

func TestExclusiveWaitRemoteQueue(t *testing.T) {
	p, _ := fixture(t)
	self, active, peer := uuid.NewString(), uuid.NewString(), uuid.NewString()
	p.Track(self, execjob.LockMeta{Profile: "target", Lane: "build", Exclusive: true, StartedAt: 12})
	observe := func() execjob.LockQueueObservation { return p.CachedLockQueue("target", "build", self) }
	got := observe()
	if got.State != "queued" || got.ObservedWaiting || got.EnqueuedAt != 12 {
		t.Fatalf("synthetic self = %+v", got)
	}
	checkQueueCounts(t, got.Counts, unknownCount, unknownCount, unknownCount)

	p.Track(peer, execjob.LockMeta{Profile: "target", Lane: "build"}) // No peer wake yet.
	p.Track("other-profile", execjob.LockMeta{Profile: "other", Lane: "build"})
	p.Track("other-lane", execjob.LockMeta{Profile: "target", Lane: "other"})
	checkQueueCounts(t, observe().Counts, 0, 1, unknownCount)
	for _, phase := range []string{"syncing", "running", "fetching"} {
		queueWake(t, p, WakeMeta{Domain: phase, Profile: "target", Lane: "build", Event: phase})
	}
	p.Track(active, execjob.LockMeta{Profile: "target", Lane: "build"})
	queueWake(t, p, WakeMeta{Domain: active, Profile: "target", Lane: "build", Event: "running"})
	for _, tc := range []struct {
		name                    string
		selfPos, peerPos, ahead int
	}{
		{"earlier", 3, 1, 1}, {"later", 3, 4, 0}, {"tie", 3, 3, unknownCount},
		{"missing peer position", 3, 0, unknownCount}, {"missing self position", 0, 1, unknownCount},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{"state": "queued", "position": tc.selfPos, "lanes": map[string]wslock.Snapshot{
				"build": {Attempts: []wslock.Attempt{
					{ID: active, Phase: "held"},
					{ID: uuid.NewString(), Phase: "held", Exclusive: true},
					{ID: uuid.NewString(), Phase: "held", Liveness: wslock.Dead},
					{ID: self, Phase: "waiting", Position: tc.selfPos, Exclusive: true},
					{ID: uuid.NewString(), Phase: "waiting", Position: tc.peerPos, Exclusive: true},
					{ID: uuid.NewString(), Phase: "waiting", Liveness: wslock.Dead},
					{ID: uuid.NewString(), Phase: "waiting", Position: 6},
				}},
				"other": {Attempts: []wslock.Attempt{{ID: uuid.NewString(), Phase: "held"}}},
			}})
			if err != nil {
				t.Fatal(err)
			}
			queueWake(t, p, WakeMeta{Domain: self, Profile: "target", Lane: "build", Event: "queued", Remote: raw})
			before, _ := p.CountFileIO()
			got := observe()
			if !got.ObservedWaiting || got.Position != tc.selfPos || got.State != "queued" {
				t.Fatalf("remote waiter = %+v", got)
			}
			checkQueueCounts(t, got.Counts, 4, 2, tc.ahead)
			if after, _ := p.CountFileIO(); after != before {
				t.Fatal("remote observation refreshed the projection")
			}
		})
	}
}

func TestExclusiveWaitRemoteFallback(t *testing.T) {
	p, _ := fixture(t)
	p.Track("self", execjob.LockMeta{Profile: "target", Lane: "build", Exclusive: true, StartedAt: 10})
	p.Track("requested", execjob.LockMeta{Profile: "target", Lane: "build"})
	p.Track("effective", execjob.LockMeta{Profile: "target", Lane: wslock.DefaultLane})
	p.Track("other", execjob.LockMeta{Profile: "other", Lane: wslock.DefaultLane})
	queueWake(t, p, WakeMeta{Domain: "effective", Profile: "target", Lane: wslock.DefaultLane, Event: "running"})
	observe := func() execjob.LockQueueObservation { return p.CachedLockQueue("target", "build", "self") }
	w := WakeMeta{Domain: "self", Profile: "target", Lane: wslock.DefaultLane, Event: "queued", Details: Details{EnqueuedAt: 20}, Remote: json.RawMessage(`{"state":"queued","position":2}`)}
	for _, bad := range []WakeMeta{
		w,
		{Domain: "self", Profile: "other", Lane: "build", Event: "queued"},
		{Domain: "self", Profile: "target", Lane: wslock.DefaultLane, Event: "queued", Details: Details{LaneFallback: true, RequestedLane: "another"}},
	} {
		queueWake(t, p, bad)
		if got := observe(); got.ObservedWaiting || got.EnqueuedAt != 10 {
			t.Fatalf("unmatched wake %+v authorized %+v", bad, got)
		}
	}
	w.RequestedLane, w.LaneFallback = "build", true
	queueWake(t, p, w)
	got := observe()
	if !got.ObservedWaiting || got.State != "queued" || got.Position != 2 || got.EnqueuedAt != 20 {
		t.Fatalf("matching wake = %+v", got)
	}
	checkQueueCounts(t, got.Counts, 1, 0, 0)
	for _, wrong := range [][2]string{{"other", "build"}, {"target", "another"}} {
		if q := p.CachedLockQueue(wrong[0], wrong[1], "self"); q.ObservedWaiting || q.State != "" {
			t.Fatalf("unrelated lookup %v = %+v", wrong, q)
		}
	}
	before, _ := p.CountFileIO()
	for _, status := range []func(string, string) (string, int){p.Status, p.CachedStatus} {
		if state, pos := status("build", "self"); state != "queued" || pos != 2 {
			t.Fatalf("fallback status = %s %d", state, pos)
		}
	}
	if after, _ := p.CountFileIO(); after != before {
		t.Fatal("remote status touched local lanes")
	}
	w.Event, w.Remote = "released", nil
	queueWake(t, p, w)
	if got = observe(); got.State != "done" || got.ObservedWaiting {
		t.Fatalf("released fallback = %+v", got)
	}
	if state, pos := p.CachedStatus("build", "self"); state != "done" || pos != 0 {
		t.Fatalf("released status = %s %d", state, pos)
	}
}

func TestExclusiveWaitRemoteSnapshotFreshness(t *testing.T) {
	p, _ := fixture(t)
	self := uuid.NewString()
	p.Track(self, execjob.LockMeta{Profile: "target", Lane: "build", Exclusive: true})
	observe := func() execjob.LockQueueObservation { return p.CachedLockQueue("target", "build", self) }
	report := func(reporter string, attempts ...wslock.Attempt) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"state": "running", "lanes": map[string]wslock.Snapshot{"build": {Attempts: attempts}}})
		if err != nil {
			t.Fatal(err)
		}
		queueWake(t, p, WakeMeta{Domain: reporter, Profile: "target", Lane: "build", Event: "running", Remote: raw})
	}
	waiter := wslock.Attempt{ID: self, Phase: "waiting", Position: 3, Exclusive: true, Liveness: wslock.Alive}
	p.Track("old", execjob.LockMeta{Profile: "target", Lane: "build"})
	p.Track("new", execjob.LockMeta{Profile: "target", Lane: "build"})
	report("old", waiter)
	if got := observe(); !got.ObservedWaiting || got.Position != 3 {
		t.Fatalf("snapshot before self wake = %+v", got)
	}
	report("new")
	if got := observe(); got.ObservedWaiting {
		t.Fatalf("new snapshot omitted self: %+v", got)
	}
	p.Untrack("new")
	if got := observe(); got.ObservedWaiting {
		t.Fatalf("older reporter resurrected stale proof: %+v", got)
	}
	queueWake(t, p, WakeMeta{Domain: self, Profile: "target", Lane: "build", Event: "queued", PID: 42})
	if got := observe(); !got.ObservedWaiting || got.Position != 0 || got.State != "queued" {
		t.Fatalf("fresh controller wake = %+v", got)
	}
	report("new")
	if got := observe(); got.ObservedWaiting {
		t.Fatalf("omitted from snapshot after matching wake = %+v", got)
	}
	waiter.Liveness = wslock.Dead
	report("new", waiter)
	if got := observe(); got.ObservedWaiting {
		t.Fatalf("dead waiter = %+v", got)
	}
	waiter.Liveness = wslock.Alive
	report("new", waiter)
	if got := observe(); !got.ObservedWaiting || got.Position != 3 {
		t.Fatalf("reconfirmed waiter = %+v", got)
	}
	// The matching queued wake is older than a slot claim, even when the
	// snapshot still says waiting and the first claimed slot is zero.
	waiter.Slots = []int{0}
	report("new", waiter)
	if got := observe(); got.State != "running" || got.Position != 0 || got.ObservedWaiting {
		t.Fatalf("slot claim = %+v", got)
	}
	if state, pos := p.CachedStatus("build", self); state != "running" || pos != 0 {
		t.Fatalf("slot status = %q %d", state, pos)
	}
}

func TestExclusiveWaitRemoteAdmissionEvidence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		wake  WakeMeta
		state string
	}{
		{"payload clock", WakeMeta{Event: "queued", Details: Details{StartedAt: 21}}, "running"},
		{"slot", WakeMeta{Event: "queued", Slot: 1}, "running"},
		{"worker slots", WakeMeta{Event: "queued", Remote: json.RawMessage(`{"state":"queued","position":2,"slots":[0]}`)}, "running"},
		{"worker tier", WakeMeta{Event: "queued", Remote: json.RawMessage(`{"state":"queued","tier":"base"}`)}, "running"},
		{"acquired", WakeMeta{Event: "acquired"}, "running"},
		{"canceled", WakeMeta{Event: "canceled"}, "stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := fixture(t)
			p.Track("self", execjob.LockMeta{Profile: "target", Lane: "build", Exclusive: true})
			w := tc.wake
			w.Domain, w.Profile, w.Lane = "self", "target", "build"
			queueWake(t, p, w)
			if got := p.CachedLockQueue("target", "build", "self"); got.State != tc.state || got.ObservedWaiting || got.Position != 0 {
				t.Fatalf("observation = %+v", got)
			}
		})
	}
}

func TestExclusiveWaitRetainedLaneEvidence(t *testing.T) {
	p, _ := fixture(t)
	self, peer := uuid.NewString(), uuid.NewString()
	p.Track(self, execjob.LockMeta{Profile: "target", Lane: "build", Exclusive: true})
	observe := func() execjob.LockQueueObservation { return p.CachedLockQueue("target", "build", self) }
	laneBytes := func(attempts ...wslock.Attempt) json.RawMessage {
		raw, err := json.Marshal(wslock.Snapshot{Capacity: 1, Attempts: attempts})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	report := func(reporter, event, state string, lanes map[string]json.RawMessage) {
		remote, err := json.Marshal(map[string]any{"state": state, "lanes": lanes})
		if err != nil {
			t.Fatal(err)
		}
		queueWake(t, p, WakeMeta{Domain: reporter, Profile: "target", Lane: "build", Event: event, Remote: remote})
	}
	preSync := laneBytes(wslock.Attempt{ID: peer, Phase: "waiting", Position: 1, Liveness: wslock.Alive})
	positive := laneBytes(wslock.Attempt{ID: self, Phase: "waiting", Position: 3, Exclusive: true, Liveness: wslock.Alive})
	changedOmit := laneBytes(wslock.Attempt{ID: peer, Phase: "waiting", Position: 2, Liveness: wslock.Alive})
	other := laneBytes(wslock.Attempt{ID: uuid.NewString(), Phase: "waiting", Liveness: wslock.Alive})

	report("old", "queued", "queued", map[string]json.RawMessage{"build": preSync})
	if got := observe(); got.ObservedWaiting {
		t.Fatalf("pre-sync snapshot omits self: %+v", got)
	}
	report("new", "queued", "queued", map[string]json.RawMessage{"build": positive})
	if got := observe(); !got.ObservedWaiting || got.Position != 3 {
		t.Fatalf("newer positive snapshot = %+v", got)
	}
	// A phase change that retains identical lane bytes, even with another
	// lane changed, must not age the unchanged lane past the positive proof.
	report("old", "running", "running", map[string]json.RawMessage{"build": preSync, "other": other})
	if got := observe(); !got.ObservedWaiting || got.Position != 3 {
		t.Fatalf("retained pre-sync snapshot after phase or other-lane change = %+v", got)
	}
	// Genuinely changed bytes omitting self are newer and suppress waiting.
	report("old", "running", "running", map[string]json.RawMessage{"build": changedOmit})
	if got := observe(); got.ObservedWaiting {
		t.Fatalf("genuine newer omission = %+v", got)
	}
	// The older reporter's positive bytes are retained at their old age, so
	// they cannot override the newer omission.
	report("new", "running", "running", map[string]json.RawMessage{"build": positive})
	if got := observe(); got.ObservedWaiting {
		t.Fatalf("older retained positive proof after newer omission = %+v", got)
	}
	// Removing the omission reporter still leaves the newer evidence age in
	// force; an older retained positive update stays suppressed.
	p.Untrack("old")
	if got := observe(); got.ObservedWaiting {
		t.Fatalf("older positive proof after removal of the newer omission reporter = %+v", got)
	}
	report("new", "fetching", "fetching", map[string]json.RawMessage{"build": positive})
	if got := observe(); got.ObservedWaiting {
		t.Fatalf("retained positive update after removal of the newer omission reporter = %+v", got)
	}
}

// Full observations include the caller, peers and exclusives across all lanes.
func TestLockHostLocalSnapshot(t *testing.T) {
	p, f := fixture(t)
	now := time.Unix(1000, 0)
	p.now = func() time.Time { return now }
	profiles := []string{"builder"}
	local := func() execjob.LockHost { return p.CachedLockHosts(profiles, p.now)[0] }
	unknown := execjob.LockHost{Profile: "local"}
	if got := local(); got != unknown {
		t.Fatal("unscanned", got)
	}
	refresh := func() {
		t.Helper()
		if err := p.Refresh(); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	if got := local(); !got.Fresh || got.Waiting != 0 || got.Running != 0 {
		t.Fatal("idle", got)
	}
	f.attempts = []wslock.Attempt{
		{ID: "busy", Phase: "held", Exclusive: true, Slots: []int{0, 1}},
		{ID: "busy", Phase: "waiting"},
		{ID: "self", Phase: "waiting"},
		{ID: "dead", Phase: "held", Liveness: wslock.Dead},
		{ID: "remote", Phase: "waiting"},
	}
	if err := os.Mkdir(filepath.Join(p.root, "other"), 0700); err != nil {
		t.Fatal(err)
	}
	p.lanes["other"] = &fakeObserver{attempts: []wslock.Attempt{{ID: "peer", Phase: "waiting", Exclusive: true}}}
	p.Track("self", execjob.LockMeta{Lane: "build"})
	p.Track("remote", execjob.LockMeta{Lane: "build", Profile: "builder"})
	want := execjob.LockHost{Profile: "local", Fresh: true, Running: 1, Waiting: 2}
	before, _ := p.CountFileIO()
	now = now.Add(15 * time.Second)
	if got := local(); got != want {
		t.Fatal("at boundary", got)
	}
	now = now.Add(time.Nanosecond)
	if got := local(); got.Fresh || got.Age != 15*time.Second+time.Nanosecond {
		t.Fatal("expired", got)
	}
	if after, _ := p.CountFileIO(); before != after {
		t.Fatal("host read refreshed lanes")
	}
	refresh()
	if got := local(); got != want {
		t.Fatal("unchanged refresh", got)
	}
	p.lanes["build"] = &hudChangesFailObserver{err: errors.New("failed scan")}
	if p.Refresh() == nil || local() != unknown {
		t.Fatal("failed scan retained totals", local())
	}
}

func TestLockHostRemoteSnapshot(t *testing.T) {
	p, _ := fixture(t)
	now := time.Unix(1000, 0)
	p.now = func() time.Time { return now }
	profiles := []string{"builder", "unseen"}
	p.SetProfileFingerprints(map[string]string{"builder": "current", "unseen": "other"})
	read := func() execjob.LockHost {
		t.Helper()
		hosts := p.CachedLockHosts(profiles, p.now)
		if len(hosts) != 3 || hosts[2] != (execjob.LockHost{Profile: "unseen"}) {
			t.Fatalf("configured hosts: %+v", hosts)
		}
		return hosts[1]
	}
	unknown := execjob.LockHost{Profile: "builder"}
	self := uuid.NewString()
	p.Track(self, execjob.LockMeta{Profile: "builder", Lane: "build"})
	lanes := map[string]wslock.Snapshot{"build": {Attempts: []wslock.Attempt{
		{ID: self, Phase: "waiting", Exclusive: true},
		{ID: "gone", Phase: "waiting", Liveness: wslock.Dead},
		{ID: "busy", Phase: "held", Exclusive: true, Slots: []int{0, 1}},
	}}}
	raw, err := json.Marshal(map[string]any{"state": "queued", "lanes": lanes})
	if err != nil {
		t.Fatal(err)
	}
	w := WakeMeta{Profile: "builder", ProfileFingerprint: "current", Lane: "build", Domain: self, Event: "queued", Remote: raw}
	queueWake(t, p, w)
	if got := read(); got != unknown {
		t.Fatal("partial wake", got)
	}
	lanes["other"] = wslock.Snapshot{Attempts: []wslock.Attempt{{ID: "peer", Phase: "held"}, {ID: "peer", Phase: "waiting"}}}
	p.ObserveRemoteLanes("builder", "current", lanes, now)
	want := execjob.LockHost{Profile: "builder", Fresh: true, Running: 2, Waiting: 1}
	now = now.Add(15 * time.Second)
	if got := read(); got != want {
		t.Fatal("full snapshot", got)
	}
	p.ObserveRemoteLanes("builder", "current", lanes, now)
	p.ObserveRemoteLanes("builder", "current", map[string]wslock.Snapshot{}, now.Add(-time.Second))
	now = now.Add(10 * time.Second)
	if got := read(); got != want {
		t.Fatal("steady snapshot", got)
	}
	queueWake(t, p, w)
	now = now.Add(32 * time.Second)
	w.Event = "running"
	queueWake(t, p, w)
	p.ObserveRemoteLanes("builder", "current", nil, now)
	p.ObserveRemoteLanes("builder", "stale", lanes, now)
	if got := read(); got.Fresh || got.Age != 42*time.Second {
		t.Fatal("replay renewed the host", got)
	}
	p.SetProfileFingerprints(map[string]string{"builder": "new", "unseen": "other"})
	p.ObserveRemoteLanes("builder", "current", lanes, now)
	if got := read(); got != unknown {
		t.Fatal("old configuration", got)
	}
}

func TestLockHostsConcurrentSnapshot(t *testing.T) {
	p, _ := fixture(t)
	p.SetProfileFingerprints(map[string]string{"builder": "current"})
	now := time.Unix(1000, 0)
	p.now = func() time.Time { return now }
	profiles := []string{"builder"}
	lanes := map[string]wslock.Snapshot{"build": {Attempts: []wslock.Attempt{{ID: "job", Phase: "waiting"}}}}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			p.ObserveRemoteLanes("builder", "current", lanes, now)
		}
	}()
	for i := 0; i < 100; i++ {
		if h := p.CachedLockHosts(profiles, p.now)[1]; h.Fresh && h.Waiting != 1 {
			t.Errorf("torn snapshot: %+v", h)
		}
	}
	wg.Wait()
	if h := p.CachedLockHosts(profiles, p.now)[1]; !h.Fresh || h.Waiting != 1 {
		t.Fatal(h)
	}
}

func TestLockHostClockAfterRefresh(t *testing.T) {
	p, f := fixture(t)
	f.attempts = []wslock.Attempt{{ID: "job", Phase: "waiting"}}
	now := time.Unix(1000, 0)
	p.now = func() time.Time { return now }
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	// A reader arriving before this scan finishes must see the new clock
	// alongside the new counts. No other goroutine owns the fixture mutex.
	now = now.Add(20 * time.Second)
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time {
		if p.mu.TryLock() {
			p.mu.Unlock()
			t.Fatal("read sampled time outside the snapshot lock")
		}
		return now
	}
	if got := p.CachedLockHosts([]string{"builder"}, clock)[0]; !got.Fresh || got.Waiting != 1 {
		t.Fatalf("fresh queue after refresh: %+v", got)
	}
}
