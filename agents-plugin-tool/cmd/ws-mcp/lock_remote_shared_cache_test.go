package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// All roots are native fixture directories under the canonical test TMPDIR.
func sharedCacheEnroll(t *testing.T, o remotePruneOptions, name string) string {
	t.Helper()
	root := filepath.Join(o.Root, name)
	lease, err := acquireRemoteSharedCache(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, root, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Release(); err != nil {
		t.Fatal(err)
	}
	return root
}

func sharedCacheData(t *testing.T, o remotePruneOptions, root, name string, n int, age time.Duration) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, n), 0600); err != nil {
		t.Fatal(err)
	}
	at := o.Now().Add(-age)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	return p
}

func sharedCacheTrimLease(t *testing.T, o remotePruneOptions, root string) *remoteSharedCacheLease {
	t.Helper()
	lease, err := acquireRemoteSharedCacheTrim(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lease.Release(); err != nil {
			t.Error(err)
		}
	})
	return lease
}

func sharedCacheBusy(t *testing.T, o remotePruneOptions, root string) {
	t.Helper()
	lease, err := acquireRemoteSharedCacheTrim(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, root)
	if lease != nil {
		_ = lease.Release()
		t.Fatal("exclusive trim acquired while reader lives")
	}
	if !errors.Is(err, errRemoteSharedCacheBusy) {
		t.Fatalf("want busy, got %v", err)
	}
}

func TestSharedCacheEnrollment(t *testing.T) {
	for _, kind := range []string{"absent", "empty", "nonempty", "opt_in"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			root := filepath.Join(o.Root, "cache")
			if kind != "absent" {
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "nonempty" || kind == "opt_in" {
				sharedCacheData(t, o, root, "keep", 7, time.Hour)
			}
			if kind == "opt_in" {
				controllerPut(t, filepath.Join(root, remoteSharedCacheMarker), remoteSharedCacheMarkerText)
			}
			s := wslockremote.Control{RemoteRoot: o.Root, DiskGuard: &wslockremote.DiskGuard{SharedCacheBudgets: []wslockremote.SharedCacheBudget{{Path: root, MaxBytes: 1}}}}
			var notices []string
			set, err := acquireRemoteSharedCaches(s, o.LockRoot, true, func(text string) { notices = append(notices, text) })
			if err != nil {
				t.Fatal(err)
			}
			defer set.Release()
			if kind == "nonempty" {
				if len(set.leases) != 0 || len(notices) != 1 || !strings.Contains(notices[0], remoteSharedCacheMarker) || !strings.Contains(notices[0], "nonempty") {
					t.Fatalf("leases=%d notices=%v", len(set.leases), notices)
				}
				pruneExists(t, filepath.Join(root, "keep"), true)
				pruneExists(t, filepath.Join(root, remoteSharedCacheMarker), false)
				return
			}
			if len(set.leases) != 1 || len(notices) != 0 {
				t.Fatalf("leases=%d notices=%v", len(set.leases), notices)
			}
			raw, err := os.ReadFile(filepath.Join(root, remoteSharedCacheMarker))
			if err != nil || string(raw) != remoteSharedCacheMarkerText {
				t.Fatalf("marker=%q err=%v", raw, err)
			}
			if err := set.Recheck(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSharedCacheMarkerEligibilityAndNonEviction(t *testing.T) {
	for _, text := range []string{"", "native-inherited-leases-only", "ws-managed-cache-v1", "forged", remoteSharedCacheMarkerText} {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			o := pruneFixture(t)
			root := filepath.Join(o.Root, "cache")
			controllerPut(t, filepath.Join(root, remoteSharedCacheMarker), text)
			data := sharedCacheData(t, o, root, "old", 8, 200*time.Hour)
			o.Accounting = &remotePruneAccounting{}
			o.SharedCacheBudgets = []wslockremote.SharedCacheBudget{{Path: root, MaxBytes: 1}}
			err := remotePruneSharedCaches(o)
			valid := text == remoteSharedCacheMarkerText
			if (err == nil) != valid {
				t.Fatalf("eligibility=%v valid=%v", err, valid)
			}
			pruneExists(t, data, !valid)
			got, readErr := os.ReadFile(filepath.Join(root, remoteSharedCacheMarker))
			if readErr != nil || string(got) != text {
				t.Fatalf("marker evicted/changed: %q %v", got, readErr)
			}
			want := int64(0)
			if valid {
				want = 8
			}
			if o.Accounting.ReclaimedBytes != want {
				t.Fatalf("reclaimed=%d want=%d", o.Accounting.ReclaimedBytes, want)
			}
		})
	}
}

func TestSharedCacheDeclaredRootsOnly(t *testing.T) {
	o := pruneFixture(t)
	declared := sharedCacheEnroll(t, o, "declared")
	decoy := sharedCacheEnroll(t, o, "decoy")
	// Hold the decoy exclusively: ambient discovery would refuse this admission.
	exclusive := sharedCacheTrimLease(t, o, decoy)
	_ = exclusive
	for _, key := range []string{"PATH", "GOCACHE", "GOMODCACHE", "CARGO_HOME", "CARGO_TARGET_DIR", "NPM_CONFIG_CACHE", remotePayloadSharedCachesEnv} {
		t.Setenv(key, decoy)
	}
	for _, configuration := range []string{"omitted", "empty", "declared"} {
		s := wslockremote.Control{RemoteRoot: o.Root, Env: map[string]string{"PATH": decoy, "GOCACHE": decoy}, RemoteLinks: map[string]string{"tree/cache": decoy}}
		want := 0
		if configuration == "empty" {
			s.DiskGuard = &wslockremote.DiskGuard{}
		}
		if configuration == "declared" {
			s.DiskGuard = &wslockremote.DiskGuard{SharedCacheBudgets: []wslockremote.SharedCacheBudget{{Path: declared, MaxBytes: 1}}}
			want = 1
		}
		set, err := acquireRemoteSharedCaches(s, o.LockRoot, true, func(text string) { t.Error(text) })
		if err != nil {
			t.Fatal(err)
		}
		if len(set.leases) != want {
			t.Fatalf("configuration=%s leased=%d want=%d", configuration, len(set.leases), want)
		}
		for _, lease := range set.leases {
			if lease.root != declared {
				t.Fatalf("discovered ambient root %s", lease.root)
			}
		}
		if err := set.Release(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSharedCacheLeasesConsumersAndPayload(t *testing.T) {
	o := pruneFixture(t)
	root := sharedCacheEnroll(t, o, "cache")
	s := wslockremote.Control{RemoteRoot: o.Root, DiskGuard: &wslockremote.DiskGuard{SharedCacheBudgets: []wslockremote.SharedCacheBudget{{Path: root, MaxBytes: 1}}}}
	readers := make([]*remoteSharedCacheSet, 0, 3)
	t.Cleanup(func() {
		for _, r := range readers {
			_ = r.Release()
		}
	})
	for i := 0; i < 2; i++ {
		r, err := acquireRemoteSharedCaches(s, o.LockRoot, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		readers = append(readers, r)
	}
	raw, err := readers[0].PayloadEnv(o.Root, o.LockRoot)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := remoteSharedCachePayloadLeases(raw)
	if err != nil {
		t.Fatal(err)
	}
	readers = append(readers, payload)
	if len(payload.leases) != 1 || payload.leases[0].root != root {
		t.Fatalf("payload=%+v", payload)
	}
	old := o.Now().Add(-10000 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, remoteSharedCacheMarker), old, old); err != nil {
		t.Fatal(err)
	}
	for _, reader := range readers {
		sharedCacheBusy(t, o, root)
		if err := reader.Release(); err != nil {
			t.Fatal(err)
		}
	}
	exclusive := sharedCacheTrimLease(t, o, root)
	if err := exclusive.Recheck(); err != nil {
		t.Fatal(err)
	}
	reader, err := acquireRemoteSharedCaches(s, o.LockRoot, false, nil)
	if reader != nil {
		_ = reader.Release()
		t.Fatal("reader admitted during exclusive trim")
	}
	if !errors.Is(err, errRemoteSharedCacheBusy) {
		t.Fatal(err)
	}
}

func TestSharedCacheRootCount(t *testing.T) {
	for _, count := range []int{64, 65} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			o := pruneFixture(t)
			s := wslockremote.Control{RemoteRoot: o.Root, DiskGuard: &wslockremote.DiskGuard{}}
			for i := 0; i < count; i++ {
				s.DiskGuard.SharedCacheBudgets = append(s.DiskGuard.SharedCacheBudgets, wslockremote.SharedCacheBudget{Path: filepath.Join(o.Root, fmt.Sprintf("cache-%02d", i)), MaxBytes: 1})
			}
			o.SharedCacheBudgets = s.DiskGuard.SharedCacheBudgets
			set, err := acquireRemoteSharedCaches(s, o.LockRoot, true, nil)
			if count == 65 {
				if err == nil {
					set.Release()
					t.Fatal("65 roots accepted")
				}
				if !strings.Contains(err.Error(), "64") {
					t.Fatal(err)
				}
				pruneExists(t, s.DiskGuard.SharedCacheBudgets[0].Path, false)
				wire, _ := json.Marshal(remoteSharedCachePayload{RemoteRoot: o.Root, LockRoot: o.LockRoot, Roots: make([]string, 65)})
				if _, err := remoteSharedCachePayloadLeases(string(wire)); err == nil {
					t.Fatal("65 payload roots accepted")
				}
				if err := remotePruneSharedCaches(o); err == nil || !strings.Contains(err.Error(), "64") {
					t.Fatalf("65 trim roots accepted or unidentified: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer set.Release()
			if len(set.leases) != 64 {
				t.Fatalf("leases=%d", len(set.leases))
			}
			wire, err := set.PayloadEnv(o.Root, o.LockRoot)
			if err != nil {
				t.Fatal(err)
			}
			payload, err := remoteSharedCachePayloadLeases(wire)
			if err != nil {
				t.Fatal(err)
			}
			defer payload.Release()
			if len(payload.leases) != 64 {
				t.Fatalf("payload leases=%d", len(payload.leases))
			}
			if err := payload.Release(); err != nil {
				t.Fatal(err)
			}
			if err := set.Release(); err != nil {
				t.Fatal(err)
			}
			if err := remotePruneSharedCaches(o); err != nil {
				t.Fatalf("64 trim roots rejected: %v", err)
			}
		})
	}
}

func TestSharedCacheRemovalAuthorization(t *testing.T) {
	o := pruneFixture(t)
	root := sharedCacheEnroll(t, o, "cache")
	data := sharedCacheData(t, o, root, "data", 4, time.Hour)
	_, id, err := remotePruneLstatIdentity(data)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := acquireRemoteSharedCache(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, root, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.CheckRemoval(data, id); err == nil {
		t.Fatal("shared lease authorized deletion")
	}
	if err := reader.Release(); err != nil {
		t.Fatal(err)
	}
	lease := sharedCacheTrimLease(t, o, root)
	if err := lease.CheckRemoval(data, id); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{root, filepath.Join(root, remoteSharedCacheMarker), filepath.Dir(root), root + string(filepath.Separator) + "." + string(filepath.Separator) + "data"} {
		if err := lease.CheckRemoval(p, id); err == nil {
			t.Fatalf("unsafe removal authorized: %s", p)
		}
	}
	for _, name := range []string{".ws-control", ".ws", ".werkschaft", "ws@user", "LOCK", "locks", "lockfile", "cache.lock", "cache.lck"} {
		p := sharedCacheData(t, o, root, name, 1, time.Hour)
		_, want, err := remotePruneLstatIdentity(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := lease.CheckRemoval(p, want); err == nil {
			t.Fatalf("protected removal authorized: %s", p)
		}
	}
	dir := filepath.Join(root, "directory")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	_, dirID, err := remotePruneLstatIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.CheckRemoval(dir, dirID); err == nil {
		t.Fatal("recursive directory removal authorized")
	}
	nested := sharedCacheData(t, o, root, "nested/data", 2, time.Hour)
	_, nestedID, err := remotePruneLstatIdentity(nested)
	if err != nil {
		t.Fatal(err)
	}
	controllerPut(t, filepath.Join(root, "nested", remoteSharedCacheMarker), remoteSharedCacheMarkerText)
	if err := lease.CheckRemoval(nested, nestedID); err == nil {
		t.Fatal("removal crossed a nested managed-cache boundary")
	}
	// Keep the original inode alive to prevent accidental inode-number reuse.
	if err := os.Rename(data, data+".saved"); err != nil {
		t.Fatal(err)
	}
	sharedCacheData(t, o, root, "data", 4, time.Hour)
	if err := lease.CheckRemoval(data, id); err == nil {
		t.Fatal("replacement candidate authorized")
	}
}

func TestSharedCachePruneBudgetAndUnconfirmedRemoval(t *testing.T) {
	for _, kind := range []string{"success", "under_budget", "failed", "unconfirmed"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			root := sharedCacheEnroll(t, o, "cache")
			older := sharedCacheData(t, o, root, "nested/old", 8, 2*time.Hour)
			newer := sharedCacheData(t, o, root, "new", 4, time.Hour)
			o.Accounting = &remotePruneAccounting{}
			capBytes := int64(4)
			if kind == "under_budget" {
				capBytes = 12
			}
			o.SharedCacheBudgets = []wslockremote.SharedCacheBudget{{Path: root, MaxBytes: capBytes}}
			removes := 0
			o.RemoveFile = func(p string) error {
				removes++
				if p != older {
					t.Fatalf("eviction order=%s want=%s", p, older)
				}
				if kind == "failed" {
					return os.ErrPermission
				}
				if kind == "unconfirmed" {
					return nil
				}
				return os.Remove(p)
			}
			err := remotePruneSharedCaches(o)
			wantErr := kind == "failed" || kind == "unconfirmed"
			if (err != nil) != wantErr {
				t.Fatalf("trim=%v want error=%v", err, wantErr)
			}
			if kind == "unconfirmed" && !strings.Contains(err.Error(), "unconfirmed") {
				t.Fatal(err)
			}
			want := int64(0)
			if kind == "success" {
				want = 8
			}
			if o.Accounting.ReclaimedBytes != want {
				t.Fatalf("reclaimed=%d want=%d", o.Accounting.ReclaimedBytes, want)
			}
			if kind == "under_budget" && removes != 0 {
				t.Fatalf("under-budget removes=%d", removes)
			}
			pruneExists(t, older, kind != "success")
			pruneExists(t, newer, true)
			pruneExists(t, filepath.Join(root, remoteSharedCacheMarker), true)
		})
	}
}

func TestSharedCacheUnsafeRootIsolation(t *testing.T) {
	for _, kind := range []string{"unmanaged", "absent", "zero_cap", "negative_cap", "overlap", "protected", "nested_marker", "busy", "symlink", "hardlink_marker"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			bad := filepath.Join(o.Root, "bad")
			if kind != "absent" {
				bad = sharedCacheEnroll(t, o, "bad")
			}
			var victim string
			if kind != "absent" {
				victim = sharedCacheData(t, o, bad, "keep", 8, 200*time.Hour)
			}
			budgets := []wslockremote.SharedCacheBudget{{Path: bad, MaxBytes: 1}}
			switch kind {
			case "unmanaged":
				if err := os.Remove(filepath.Join(bad, remoteSharedCacheMarker)); err != nil {
					t.Fatal(err)
				}
			case "zero_cap":
				budgets[0].MaxBytes = 0
			case "negative_cap":
				budgets[0].MaxBytes = -1
			case "overlap":
				budgets = append(budgets, wslockremote.SharedCacheBudget{Path: filepath.Join(bad, "nested"), MaxBytes: 1})
			case "protected":
				sharedCacheData(t, o, bad, "locks/state", 1, time.Hour)
			case "nested_marker":
				controllerPut(t, filepath.Join(bad, "nested", remoteSharedCacheMarker), remoteSharedCacheMarkerText)
			case "busy":
				reader, err := acquireRemoteSharedCache(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, bad, false, false)
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Release()
			case "symlink":
				outside := sharedCacheData(t, o, o.Root, "outside", 9, time.Hour)
				mustSymlink(t, outside, filepath.Join(bad, "link"))
			case "hardlink_marker":
				if err := os.Link(filepath.Join(bad, remoteSharedCacheMarker), filepath.Join(o.Root, "marker-alias")); err != nil {
					t.Fatal(err)
				}
			}
			good := sharedCacheEnroll(t, o, "good")
			removed := sharedCacheData(t, o, good, "old", 7, time.Hour)
			o.Accounting = &remotePruneAccounting{}
			o.SharedCacheBudgets = append(budgets, wslockremote.SharedCacheBudget{Path: good, MaxBytes: 1})
			err := remotePruneSharedCaches(o)
			if err == nil {
				t.Fatal("unsafe cache not diagnosed")
			}
			if !strings.Contains(err.Error(), strconv.Quote(bad)) {
				t.Fatalf("missing root diagnostic: %v", err)
			}
			if victim != "" {
				pruneExists(t, victim, true)
			}
			pruneExists(t, removed, false)
			if o.Accounting.ReclaimedBytes != 7 {
				t.Fatalf("reclaimed=%d", o.Accounting.ReclaimedBytes)
			}
		})
	}
}

func TestSharedCacheScanBounds(t *testing.T) {
	o := pruneFixture(t)
	root := sharedCacheEnroll(t, o, "cache")
	data := sharedCacheData(t, o, root, "keep", 8, time.Hour)
	lease := sharedCacheTrimLease(t, o, root)
	d := &remoteSharedCacheScanDir{remoteSharedCacheIdentity{root, lease.ancestry[0].id}, nil}
	for _, kind := range []string{"entries", "depth"} {
		scan := remoteSharedCacheScan{}
		depth := 0
		if kind == "entries" {
			scan.entries = remoteSharedCacheScanEntries
		} else {
			depth = remoteSharedCacheMaxDepth
		}
		if err := scan.walk(d, depth); err == nil || !strings.Contains(err.Error(), map[string]string{"entries": "entry limit", "depth": "depth limit"}[kind]) {
			t.Fatalf("%s: %v", kind, err)
		}
		pruneExists(t, data, true)
	}
}

func TestSharedCachePartialSweepNoticeAndIndependentPasses(t *testing.T) {
	o := pruneFixture(t)
	failed := sharedCacheEnroll(t, o, "failed")
	failedData := sharedCacheData(t, o, failed, "old", 11, time.Hour)
	safe := sharedCacheEnroll(t, o, "safe")
	safeData := sharedCacheData(t, o, safe, "old", 7, time.Hour)
	busy := sharedCacheEnroll(t, o, "busy")
	busyData := sharedCacheData(t, o, busy, "keep", 5, 10000*time.Hour)
	reader, err := acquireRemoteSharedCache(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, busy, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Release()
	o.SharedCacheBudgets = []wslockremote.SharedCacheBudget{{Path: busy, MaxBytes: 1}, {Path: failed, MaxBytes: 1}, {Path: safe, MaxBytes: 1}}
	o.TTLHours = 168
	workspace := pruneDir(t, o, "Projects/p/old__lane", 200*time.Hour, 13)
	live := pruneDir(t, o, "Projects/p/live__lane", 200*time.Hour, 17)
	o.Snapshot = func() (map[string]bool, error) { return map[string]bool{"p/live__lane": true}, nil }
	o.GocacheMaxBytes, o.GocacheProtectHours = 1, 1
	goData := goCacheFile(t, o, "00/old", 200*time.Hour, 19)
	o.Accounting = &remotePruneAccounting{}
	o.RemoveFile = func(p string) error {
		if p == failedData {
			return fmt.Errorf("fixture failure: %s", strings.Repeat("x", 10000))
		}
		return os.Remove(p)
	}
	if err := remotePrune(o); err == nil {
		t.Fatal("partial sweep not diagnosed")
	}
	pruneExists(t, failedData, true)
	pruneExists(t, safeData, false)
	pruneExists(t, busyData, true)
	pruneExists(t, workspace, false)
	pruneExists(t, live, true)
	pruneExists(t, goData, false)
	if o.Accounting.ReclaimedBytes != 39 {
		t.Fatalf("reclaimed=%d want=39", o.Accounting.ReclaimedBytes)
	}
	notice, err := remoteReadPruneNotice(o.Root)
	if err != nil || notice.ReclaimedBytes != 39 || notice.Failure == "" {
		t.Fatalf("notice=%+v err=%v", notice, err)
	}
	if !strings.Contains(notice.Failure, strconv.Quote(busy)) || !strings.Contains(notice.Failure, "busy") {
		t.Fatalf("busy reader missing from partial-sweep notice: %+v", notice)
	}
	stat, err := os.Stat(filepath.Join(o.Root, ".ws-prune-notice"))
	if err != nil {
		t.Fatal(err)
	}
	if stat.Size() > 8000 {
		t.Fatalf("unbounded notice=%d", stat.Size())
	}
	if text := remotePriorPruneNotice(o.Root); !strings.Contains(text, "39") {
		t.Fatalf("missing reclaimed bytes: %s", text)
	}
}
