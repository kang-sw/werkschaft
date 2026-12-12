package wslockview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

func hudChangesDomains(t *testing.T, p *Projector, after uint64, want ...string) uint64 {
	t.Helper()
	revision, domains, overflow, _ := p.HUDLockChanges(after)
	slices.Sort(want)
	if overflow || !slices.Equal(domains, want) {
		t.Fatalf("after=%d revision=%d domains=%v want=%v overflow=%v", after, revision, domains, want, overflow)
	}
	return revision
}
func hudChangesClosed(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	default:
		t.Fatal("subscription not signaled at completed mutation")
	}
}
func hudChangesOpen(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
		t.Fatal("no-op signaled subscription")
	default:
	}
}

func TestHUDChangesQueuePeersDisappearanceAndReaders(t *testing.T) {
	p, f := fixture(t)
	f.attempts = []wslock.Attempt{{ID: "first", Phase: "waiting", Position: 1}, {ID: "second", Phase: "waiting", Position: 2}}
	_, _, _, a := p.HUDLockChanges(0)
	_, _, _, b := p.HUDLockChanges(0)
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	hudChangesClosed(t, a)
	hudChangesClosed(t, b)
	rev := hudChangesDomains(t, p, 0, "first", "second")
	// A read cannot drain another independent reader.
	hudChangesDomains(t, p, 0, "first", "second")
	_, _, _, ch := p.HUDLockChanges(rev)
	f.attempts = []wslock.Attempt{{ID: "second", Phase: "waiting", Position: 1}}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	hudChangesClosed(t, ch)
	next := hudChangesDomains(t, p, rev, "first", "second")
	if state, pos := p.CachedStatus("build", "second"); state != "queued" || pos != 1 {
		t.Fatal(state, pos)
	}
	if state, _ := p.CachedStatus("build", "first"); state != "" {
		t.Fatal(state)
	}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	hudChangesDomains(t, p, next)
	_, _, _, ch = p.HUDLockChanges(next)
	// Changed is the wider dashboard invalidation, not a HUD-visible row change.
	p.Changed()
	hudChangesOpen(t, ch)
	hudChangesDomains(t, p, next)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	hudChangesClosed(t, ch)
	_, _, _, closed := p.HUDLockChanges(next)
	if closed != nil {
		t.Fatal("closed projector retained subscription")
	}
	if p.BeginFence("second") {
		t.Fatal("closed projector accepted fence")
	}
}

type hudChangesFailObserver struct {
	fakeObserver
	err error
}

func (f *hudChangesFailObserver) Snapshot(ctx context.Context) (wslock.Snapshot, error) {
	if f.err != nil {
		return wslock.Snapshot{}, f.err
	}
	return f.fakeObserver.Snapshot(ctx)
}

func TestHUDChangesFailedSnapshotMetadataAndWakePruning(t *testing.T) {
	p, f := fixture(t)
	bad := &hudChangesFailObserver{err: errors.New("snapshot refused")}
	p.lanes["build"] = bad
	p.Track("remote", execjob.LockMeta{Lane: "build", Profile: "ssh"})
	rev := p.HUDLockRevision()
	for _, wake := range []WakeMeta{
		{Domain: "remote", Lane: "build", Profile: "ssh", Event: "queued", Details: Details{EnqueuedAt: 10}},
		{Domain: "remote", Lane: "build", Profile: "ssh", Event: "queued", Notice: "worker warning", Details: Details{EnqueuedAt: 10}},
		{Domain: "remote", Lane: "build", Profile: "ssh", Event: "released", Notice: "worker warning", Details: Details{EnqueuedAt: 10}},
	} {
		_, _, _, ch := p.HUDLockChanges(rev)
		if err := p.Wake(wake); err == nil {
			t.Fatal("wanted snapshot error")
		}
		hudChangesClosed(t, ch)
		rev = hudChangesDomains(t, p, rev, "remote")
		if p.CachedEnqueuedAt("remote") != 10 {
			t.Fatal("failed snapshot lost enqueue clock")
		}
	}
	if state, _ := p.CachedStatus("build", "remote"); state != "done" {
		t.Fatal(state)
	}
	if p.Notice("remote") != "worker warning" {
		t.Fatal("failed snapshot lost notice")
	}
	// Repeated identical metadata does not journal even while snapshot fails.
	_, _, _, ch := p.HUDLockChanges(rev)
	wake := p.wakes["remote"]
	_ = p.Wake(wake)
	hudChangesOpen(t, ch)
	hudChangesDomains(t, p, rev)
	p.lanes["build"] = f
	p.Untrack("remote")
	rev = hudChangesDomains(t, p, rev, "remote")
	// A failed local snapshot retains wake metadata; later successful absence prunes it.
	p.lanes["build"] = bad
	if err := p.Wake(WakeMeta{Domain: "local", Lane: "build", Event: "queued", Details: Details{EnqueuedAt: 99}}); err == nil {
		t.Fatal("wanted snapshot error")
	}
	rev = hudChangesDomains(t, p, rev, "local")
	p.lanes["build"] = f
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	hudChangesDomains(t, p, rev, "local")
	if p.CachedEnqueuedAt("local") != 0 {
		t.Fatal("absent wake not pruned")
	}
}

func TestHUDChangesRemoteLatestSnapshotDisplacesPeers(t *testing.T) {
	p, _ := fixture(t)
	own := "00000000-0000-0000-0000-000000000001"
	peer := "00000000-0000-0000-0000-000000000002"
	external := "00000000-0000-0000-0000-000000000003"
	p.Track(own, execjob.LockMeta{Lane: "build", Profile: "ssh"})
	p.Track(peer, execjob.LockMeta{Lane: "build", Profile: "ssh"})
	snapshot := func(domain string, pos int, peers ...wslock.Attempt) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"state": "queued", "position": pos, "lanes": map[string]wslock.Snapshot{"build": {Attempts: peers}}})
		if err := p.Wake(WakeMeta{Domain: domain, Lane: "build", Profile: "ssh", Event: "queued", Remote: raw}); err != nil {
			t.Fatal(err)
		}
	}
	snapshot(own, 1, wslock.Attempt{ID: own, Phase: "waiting", Position: 1}, wslock.Attempt{ID: peer, Phase: "waiting", Position: 2}, wslock.Attempt{ID: external, Phase: "waiting", Position: 3})
	rev := p.HUDLockRevision()
	// The second controller's latest lane snapshot moves a peer and removes
	// an external attempt, without either domain receiving its own wake.
	snapshot(peer, 1, wslock.Attempt{ID: peer, Phase: "waiting", Position: 1}, wslock.Attempt{ID: own, Phase: "waiting", Position: 2})
	hudChangesDomains(t, p, rev, own, peer, external)
	if state, pos := p.CachedStatus("build", own); state != "queued" || pos != 2 {
		t.Fatal(state, pos)
	}
	if state, _ := p.CachedStatus("build", external); state != "" {
		t.Fatal("external disappeared only in wake cache", state)
	}
	rev = p.HUDLockRevision()
	raw := p.wakes[peer].Remote
	if err := p.Wake(WakeMeta{Domain: peer, Lane: "build", Profile: "ssh", Event: "queued", Remote: raw, Notice: "new remote notice", Details: Details{EnqueuedAt: 123}}); err != nil {
		t.Fatal(err)
	}
	hudChangesDomains(t, p, rev, peer)
}

func TestHUDChangesFenceAttributionAndProofNoops(t *testing.T) {
	p, f := fixture(t)
	f.attempts = []wslock.Attempt{{ID: "domain", Phase: "held"}}
	p.Track("domain", execjob.LockMeta{Lane: "build"})
	rev := p.HUDLockRevision()
	if !p.BeginFence("domain") {
		t.Fatal("fence not admitted")
	}
	rev = hudChangesDomains(t, p, rev, "domain")
	if !p.Fencing("domain") || p.LockOutcome("domain") != "" {
		t.Fatal("inflight attributed")
	}
	if p.BeginFence("domain") {
		t.Fatal("duplicate inflight")
	}
	hudChangesDomains(t, p, rev)
	p.EndFence("domain", true)
	rev = hudChangesDomains(t, p, rev, "domain")
	if p.LockOutcome("domain") != wslock.OutcomeFenced {
		t.Fatal("successful fence not attributed")
	}
	// Restarting an attributed fence masks attribution until the new action ends.
	if !p.BeginFence("domain") {
		t.Fatal("second fence not admitted")
	}
	rev = hudChangesDomains(t, p, rev, "domain")
	if p.LockOutcome("domain") != "" || !p.Fencing("domain") {
		t.Fatal("second inflight retained attribution")
	}
	p.EndFence("domain", false)
	rev = hudChangesDomains(t, p, rev, "domain")
	p.EndFence("missing", true)
	hudChangesDomains(t, p, rev)
	p.SetRemoteCleanupProofs([]execjob.HostedJobRow{{LockProfile: "ssh", LockDomain: "proof", LockLane: "build", State: execjob.HostedRunning}})
	p.UpdateRemoteCleanupProofs([]execjob.HostedJobRow{{LockProfile: "ssh", LockDomain: "proof", LockLane: "build", State: execjob.HostedExited, RemoteCleanupState: execjob.RemoteCleanupAcked}}, nil)
	p.UpdateRemoteCleanupProofs(nil, []string{"proof"})
	hudChangesDomains(t, p, rev)
	if !p.BeginFence("domain") {
		t.Fatal("third fence not admitted")
	}
	p.EndFence("domain", true)
	rev = p.HUDLockRevision()
	p.Untrack("domain") // Still projected, so attribution remains.
	hudChangesDomains(t, p, rev)
	f.attempts = nil
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	hudChangesDomains(t, p, rev, "domain")
	if p.Fencing("domain") || p.LockOutcome("domain") != "" {
		t.Fatal("forgotten domain retained attribution")
	}
}

func TestHUDChangesJournalCapsAndFuture(t *testing.T) {
	for _, width := range []int{1, 36, 256, hudLockMaxBytes} {
		t.Run(fmt.Sprintf("width=%d", width), func(t *testing.T) {
			p, _ := fixture(t)
			domain := strings.Repeat("x", width)
			if width == 36 {
				domain = "00000000-0000-0000-0000-000000000001"
			}
			capacity := min(hudLockMaxChanges, hudLockMaxBytes/(hudLockEntryBytes+width))
			p.mu.Lock()
			for i := 0; i < capacity; i++ {
				p.appendHUDChange(domain)
			}
			p.mu.Unlock()
			if capacity > 0 {
				_, _, overflow, _ := p.HUDLockChanges(0)
				if overflow {
					t.Fatal("premature overflow")
				}
			}
			p.mu.Lock()
			p.appendHUDChange(domain)
			n, b, floor := p.hud.count, p.hud.bytes, p.hud.floor
			p.mu.Unlock()
			if n != capacity || b != capacity*(hudLockEntryBytes+width) || floor == 0 {
				t.Fatalf("count=%d want=%d bytes=%d floor=%d", n, capacity, b, floor)
			}
			if width == 1 && n != hudLockMaxChanges {
				t.Fatal("entry cap not independently exercised")
			}
			if width == 36 && n != 7710 {
				t.Fatal("UUID byte capacity changed", n)
			}
			if width == 256 && n >= hudLockMaxChanges {
				t.Fatal("entry cap masked byte cap")
			}
			revision, _, overflow, _ := p.HUDLockChanges(0)
			if !overflow {
				t.Fatal("stale cursor not reset")
			}
			_, _, overflow, _ = p.HUDLockChanges(revision + 1)
			if !overflow {
				t.Fatal("future cursor not reset")
			}
			_, domains, overflow, _ := p.HUDLockChanges(revision)
			if overflow || len(domains) != 0 {
				t.Fatal("current cursor not settled")
			}
			backing := uintptr(cap(p.hud.entries)) * unsafe.Sizeof(hudLockChange{})
			t.Logf("domain width=%d capacity=%d accounted=%d caps=%d/%d backing array=%d owned string payload=%d (accounting and fixed array are not measured allocator residency)", width, n, b, hudLockMaxChanges, hudLockMaxBytes, backing, n*width)
		})
	}
}

func TestHUDChangesProductionDomainScaleAndMemoryOnlyReads(t *testing.T) {
	p, f := fixture(t)
	f.attempts = make([]wslock.Attempt, 8)
	// Terminal-attributed retained domains use no active protocol records.
	for i := 0; i < 4096; i++ {
		p.Track(fmt.Sprintf("%08x-0000-0000-0000-000000000000", i), execjob.LockMeta{Lane: "build", StartedAt: 1})
	}
	for i := range f.attempts {
		f.attempts[i] = wslock.Attempt{ID: fmt.Sprintf("%08x-0000-0000-0000-000000000000", 4096+i), Phase: "waiting", Position: i + 1}
	}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	rev := p.HUDLockRevision()
	beforeListings, beforeIO := p.CountFileIO()
	for i := 0; i < 128; i++ {
		domain := f.attempts[i%8].ID
		if !p.BeginFence(domain) {
			t.Fatal("begin")
		}
		delta := hudChangesDomains(t, p, rev, domain)
		// Independent reader gets the same identity.
		hudChangesDomains(t, p, rev, domain)
		p.EndFence(domain, false)
		rev = hudChangesDomains(t, p, delta, domain)
	}
	listings, io := p.CountFileIO()
	if listings != beforeListings || !reflect.DeepEqual(io, beforeIO) {
		t.Fatalf("cached churn touched files: listings %d->%d IO %+v->%+v", beforeListings, listings, beforeIO, io)
	}
	p.mu.Lock()
	count, bytes := p.hud.count, p.hud.bytes
	p.mu.Unlock()
	t.Logf("4096 retained domains + 8 active: 128 fence begin/end churn, 1 domain/read, 2 independent readers; journal entries=%d accounted=%d bytes caps=%d/%d backing=%d; added file operations=0", count, bytes, hudLockMaxChanges, hudLockMaxBytes, uintptr(hudLockMaxChanges)*unsafe.Sizeof(hudLockChange{}))
}
