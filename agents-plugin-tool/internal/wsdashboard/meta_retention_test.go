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
