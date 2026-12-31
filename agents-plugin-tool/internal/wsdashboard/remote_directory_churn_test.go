package wsdashboard

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type remoteChurnDirectory struct {
	inner   remoteSessionDirectory
	builds  atomic.Int64
	peeks   atomic.Int64
	demands atomic.Int64
}

func (p *remoteChurnDirectory) ListSessions() []wsremote.SessionDirectoryEntry {
	p.builds.Add(1)
	return p.inner.ListSessions()
}

func (p *remoteChurnDirectory) PeekSession(id string) (wsremote.SessionDirectoryEntry, bool) {
	p.peeks.Add(1)
	return p.inner.PeekSession(id)
}

func (p *remoteChurnDirectory) GetSession(id string) (wsremote.SessionDirectoryEntry, bool) {
	p.demands.Add(1)
	return p.inner.GetSession(id)
}

func remoteChurnRunner(d *Daemon) {
	// Directory notifications still run through the normal runner write hook.
	// Keep its unrelated authoritative reread lane closed for this RAM fixture.
	d.index.lanesMu.Lock()
	d.index.closed = true
	d.index.lanesMu.Unlock()
	if d.stats == nil {
		d.stats = &streamStats{}
	}
	d.broker = newBroker(d.stats)
	d.broker.after = func(time.Duration, func()) {}
}

func TestRemoteDirectoryRunnerChurnBuilds(t *testing.T) {
	var provider *remoteChurnDirectory
	armed := make(chan struct{}, 32)
	f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) {
		d := o.Directory.(remoteSessionDirectory).d
		d.rail = newRailLister(nil, nil, nil)
		d.snapshots = &SnapshotCache{load: func(string) (parsedSnapshot, error) { panic("directory hydrated a snapshot") }}
		provider = &remoteChurnDirectory{inner: remoteSessionDirectory{d: d, classify: func(string) wsremote.SessionClass { return wsremote.ManualPoll }}}
		o.Directory = provider
		// Timers cannot fire before Close's explicit flush. Registration proves
		// the actor has reached deferred work, without a quiescence timeout.
		o.AfterFunc = func(time.Duration, func()) func() {
			armed <- struct{}{}
			return func() {}
		}
	})
	remoteChurnRunner(f.d)
	// The explicit snapshot shares the same cache as Start's publication.
	_ = f.bridge.ListSessions()
	before, peeks := provider.builds.Load(), provider.peeks.Load()
	for i := 0; i < 32; i++ {
		f.d.index.SetSnapshotUpdatedAt("session", time.Unix(100+int64(i), 0), time.Time{})
		f.d.agentChanged("session", "")
		// A same-value actor command yields a scheduling boundary without
		// invalidating or demanding a directory.
		if _, err := f.bridge.UpdatePWAOrigin(context.Background(), ""); err != nil {
			t.Fatal(err)
		}
	}
	wstestutil.WaitSignal(t, "runner churn reached deferred directory work", armed)
	if provider.peeks.Load()-peeks != 32 || provider.demands.Load() != 0 {
		t.Fatalf("runner notification peeks=%d demands=%d", provider.peeks.Load()-peeks, provider.demands.Load())
	}
	if err := f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	// Close joins the actor and flushes the newest revision, so this is a
	// causal final count even when notifications shared a physical wake.
	builds := provider.builds.Load() - before
	if builds < 1 || builds > 2 {
		t.Fatalf("32 UpdatedAt runner notifications + shutdown built %d directories, want 1..2", builds)
	}
	t.Logf("32 actual agentChanged calls: %d provider builds through shutdown, 32 RAM peeks, 0 demand reads", builds)
}

func TestRemoteDirectoryRunnerClassifierAndVisibility(t *testing.T) {
	d := authFixture(t)
	observations := 0
	d.index = NewIndex(IndexOptions{Dir: d.dir, Now: func() time.Time {
		observations++
		return time.Now()
	}})
	ownerSnapshots := 0
	d.hostedExecJobs = func() map[string]int {
		ownerSnapshots++
		return map[string]int{"session": 7}
	}
	d.rail = newRailLister(nil, nil, nil)
	d.snapshots = &SnapshotCache{load: func(string) (parsedSnapshot, error) { panic("notification read disk") }}
	remoteChurnRunner(d)
	class := wsremote.ManualPoll
	provider := &remoteChurnDirectory{inner: remoteSessionDirectory{d: d, classify: func(string) wsremote.SessionClass { return class }}}
	mail, err := wsremote.Open(d.dir, wsremote.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mail.Close() })
	store, err := openFixtureBridgeStore(t, filepath.Join(d.dir, "directory-test.db"), wsremote.BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bridge, err := wsremote.NewBridge(wsremote.BridgeOptions{Store: store, Mailbox: mail, Directory: provider})
	if err != nil {
		t.Fatal(err)
	}
	d.SetRemoteBridge(bridge)
	t.Cleanup(func() { d.SetRemoteBridge(nil); _ = bridge.Close() })
	// No Start: demand reads make notification invalidation observable without
	// introducing a background directory actor into classification assertions.
	row := remoteTestSession("session", d.dir)
	row.Hosted = true
	d.index.mu.Lock()
	d.index.sessions[row.ReplyID] = &indexEntry{session: row}
	d.index.publishRowsForTest()
	d.index.mu.Unlock()
	if err := mail.SetBinding("session", wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	find := func() (wsremote.SessionDirectoryEntry, bool) {
		for _, e := range bridge.ListSessions() {
			if e.SessionReplyID == "session" {
				return e, true
			}
		}
		return wsremote.SessionDirectoryEntry{}, false
	}
	if e, ok := find(); !ok || e.DeliveryMode != wsremote.ManualPoll {
		t.Fatalf("configured baseline=%+v present=%v", e, ok)
	}
	cases := []struct {
		name    string
		edit    func()
		present bool
		mode    wsremote.SessionClass
	}{
		{"routine configured manual differs from hosted fallback", func() {}, true, wsremote.ManualPoll},
		{"hidden routine", func() { row.Hidden = true }, false, ""},
		{"visible again", func() { row.Hidden = false }, true, wsremote.ManualPoll},
		{"child routine", func() { row.ParentReplyID = "parent" }, false, ""},
		{"top level again", func() { row.ParentReplyID = "" }, true, wsremote.ManualPoll},
		{"classifier admission", func() { class = wsremote.AutoWake }, true, wsremote.AutoWake},
		{"display", func() { row.Label = "changed display" }, true, wsremote.AutoWake},
		{"bound stopped", func() { class = wsremote.Stopped }, true, wsremote.Stopped},
		{"stopped unbound", func() {
			if err := mail.SetBinding("session", wsremote.Unbound); err != nil {
				t.Fatal(err)
			}
		}, false, ""},
	}
	for _, tc := range cases {
		tc.edit()
		d.index.mu.Lock()
		d.index.sessions[row.ReplyID] = &indexEntry{session: row}
		d.index.publishRowsForTest()
		d.index.mu.Unlock()
		before := provider.builds.Load()
		peekBefore := provider.peeks.Load()
		observedBefore, ownersBefore := observations, ownerSnapshots
		d.agentChanged("session", "")
		if observations != observedBefore+1 || ownerSnapshots != ownersBefore {
			t.Fatalf("%s: notification observations=%d owner snapshots=%d, want 1/0", tc.name, observations-observedBefore, ownerSnapshots-ownersBefore)
		}
		e, present := find()
		if ownerSnapshots != ownersBefore+1 {
			t.Fatalf("%s: fresh full directory owner snapshots=%d, want 1", tc.name, ownerSnapshots-ownersBefore)
		}
		if provider.peeks.Load() != peekBefore+1 || provider.demands.Load() != 0 || provider.builds.Load() != before+1 {
			t.Fatalf("%s: notification did not use one RAM peek plus one fresh-demand build", tc.name)
		}
		if present != tc.present || present && e.DeliveryMode != tc.mode {
			t.Fatalf("%s: entry=%+v present=%v want=%v/%s", tc.name, e, present, tc.present, tc.mode)
		}
		if present && e.BackgroundTaskCount != 7 {
			t.Fatalf("%s: full directory background count=%d, want 7", tc.name, e.BackgroundTaskCount)
		}
		if tc.name == "display" && e.SessionLabel != "changed display" {
			t.Fatal("display change was stale")
		}
	}
	// Direct demand retains task counts even though notifications omit them.
	class = wsremote.ManualPoll
	ownersBefore := ownerSnapshots
	entry, ok := provider.GetSession("session")
	if !ok || entry.BackgroundTaskCount != 7 || ownerSnapshots != ownersBefore+1 || provider.demands.Load() != 1 {
		t.Fatalf("demand entry=%+v present=%v owner snapshots=%d demands=%d", entry, ok, ownerSnapshots-ownersBefore, provider.demands.Load())
	}
	t.Logf("%d runner transitions: one provider build per explicit fresh demand; notifications use no demand GetSession or hydration", len(cases))
}
