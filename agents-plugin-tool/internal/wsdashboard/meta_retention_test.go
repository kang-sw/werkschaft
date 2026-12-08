package wsdashboard

import (
	"context"
	"github.com/kang-sw/devenv/internal/wslive"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestInsightsSessionAndReportPrivacyHeldMeta(t *testing.T) {
	store, _ := openTestMetaStore(t, t.TempDir())
	raw := []byte(`{"backend":"codex","root":"/private/project","backend_session_id":"secret-native-id","parent":{"reply_id":"parent-id"}}`)
	if err := store.PutRecord(context.Background(), "coldid", "", raw); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{meta: store, insightsReports: &insightsReportsHost{}}
	h := &insightsHost{resolveWorkspace: func(s string) string { return s }}
	before := wsstate.FileIOCounters()
	info := d.insightsSession(h, "coldid")
	if info.Harness != "codex" || !info.IsChild || info.Role != "worker" {
		t.Fatalf("session = %+v", info)
	}
	privacy := d.reportPrivacy(InsightsOverview{})
	if strings.Contains(privacy.mask("coldid secret-native-id"), "secret-native-id") {
		t.Fatal("historical ID leaked")
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(after, before) {
		t.Fatalf("extra wrapper file operations: %v -> %v", before, after)
	}
	if d.metaSnap != nil {
		t.Fatal("snapshot retained")
	}
	d.meta = nil
	_ = d.insightsSession(h, "missing")
	_ = d.reportPrivacy(InsightsOverview{})
}

func TestSnapshotCacheEvictionDoesNotReloadRail(t *testing.T) {
	cache := &SnapshotCache{}
	snap := &wslive.Snapshot{UpdatedAt: time.Now().UnixMilli()}
	if railSnapshotChanged(snap, pageReader{snapshots: cache, dir: t.TempDir()}, "closedid", time.Now()) {
		t.Fatal("eviction alone invalidated rail input")
	}
}

func TestSnapshotCacheDaemonViewedProtection(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	setupSnapshotFixture(t, dir, "viewed", now.Add(-time.Hour))
	cache := &SnapshotCache{closedIdleTTL: time.Minute}
	cache.files.now = func() time.Time { return now }
	d := &Daemon{dir: dir, snapshots: cache, broker: newBroker(nil)}
	cache.viewedPaths = d.viewedSnapshotPaths
	sub, cancel := d.broker.subscribe()
	defer cancel()
	d.broker.follow(sub, []string{liveDep("viewed")}, 0)
	if cache.Snapshot(dir, "viewed") == nil {
		t.Fatal("fixture missing")
	}
	now = now.Add(2 * time.Minute)
	d.sweepSnapshotCache(now)
	if cache.lastKnown(dir, "viewed") == nil {
		t.Fatal("viewed snapshot evicted")
	}
	cancel()
	d.sweepSnapshotCache(now)
	if cache.lastKnown(dir, "viewed") != nil {
		t.Fatal("idle snapshot retained after viewer disconnect")
	}
}

func TestMetaSnapshotHeldStoreWithoutRetention(t *testing.T) {
	store, startup := openTestMetaStore(t, t.TempDir())
	d := &Daemon{meta: store, metaSnap: startup}
	if d.MetaSnapshot() != startup {
		t.Fatal("startup snapshot was not reused")
	}
	d.metaSnap = nil
	ctx := context.Background()
	if err := store.PutRecord(ctx, "external", "", []byte(`{"label":"first"}`)); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	first := d.MetaSnapshot()
	if first == nil || string(first.Records["external"].JSON) != `{"label":"first"}` {
		t.Fatalf("external snapshot = %+v", first)
	}
	if d.metaSnap != nil {
		t.Fatal("external load retained on daemon")
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
		t.Fatalf("extra wrapper file operations: %v -> %v", before, after)
	}
	if err := store.PutRecord(ctx, "external", "", []byte(`{"label":"second"}`)); err != nil {
		t.Fatal(err)
	}
	second := d.MetaSnapshot()
	if second == nil || string(second.Records["external"].JSON) != `{"label":"second"}` {
		t.Fatalf("fresh external snapshot = %+v", second)
	}
	if first == second || d.metaSnap != nil {
		t.Fatal("caller-owned snapshots were retained or reused")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if d.MetaSnapshot() != nil {
		t.Fatal("unavailable store returned a snapshot")
	}
	d.meta = nil
	if d.MetaSnapshot() != nil {
		t.Fatal("legacy fallback returned a snapshot")
	}
}
