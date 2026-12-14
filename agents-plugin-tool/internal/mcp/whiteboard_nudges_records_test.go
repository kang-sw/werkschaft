package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func sharedNudgeFixture(t *testing.T) (*WhiteboardNudges, *sessionRecordCache, nudgeTarget, string, *time.Time) {
	t.Helper()
	n, target, path := nudgeCacheFixture(t)
	t.Cleanup(n.Close)
	now := time.Now()
	caches := NewSessionRecordCaches()
	caches.now = func() time.Time { return now }
	n.ShareSessionRecords(caches)
	return n, caches.cache(n.dirs()), target, path, &now
}

func TestWhiteboardNudgeSharedPokesAndRecoveryUseRAM(t *testing.T) {
	n, c, target, _, now := sharedNudgeFixture(t)
	targets := []nudgeTarget{target}
	for i := range 12 {
		next := nudgeTarget{fmt.Sprintf("shared-nudge-%02d", i), target.root}
		nudgeWriteJSON(t, n.dirs().partPath(next.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: next.root})
		targets = append(targets, next)
	}
	for _, target := range targets {
		ageNudgeKeyDir(t, n, target.key)
		recordCacheRead(t, c, n.dirs().partPath(target.key, partKey))
	}
	poke := func() {
		t.Helper()
		before := wsstate.FileIOCounters()
		for _, target := range targets {
			if !n.discoverTarget(target) {
				t.Fatalf("warm poke rejected %v", target)
			}
		}
		if got := recordIODelta(before, ""); got != 0 {
			t.Fatalf("pokes over %d cached keys: all-site I/O=%d", len(targets), got)
		}
	}
	poke()
	if got := n.discover(); len(got) != len(targets) {
		t.Fatalf("cold recovery found %d targets", len(got))
	}
	*now = now.Add(c.ttl + time.Second)
	before := wsstate.FileIOCounters()
	if got := n.discover(); len(got) != len(targets) {
		t.Fatalf("warm recovery found %d targets", len(got))
	}
	if total, dirs := recordIODelta(before, ""), recordIODelta(before, "read_dir"); total != 2 || dirs != 2 {
		t.Fatalf("unchanged split recovery: all-site I/O=%d listings=%d, want 2 and 2", total, dirs)
	}
	poke()
	// Pokes retain the discovery stamp, including its full-validation bound.
	if len(n.identities) != len(targets) {
		t.Fatalf("pokes discarded %d discovery stamps", len(targets)-len(n.identities))
	}
	*now = now.Add(c.ttl + time.Second)
	before = wsstate.FileIOCounters()
	n.discover()
	if got := recordIODelta(before, ""); got != 2 {
		t.Fatalf("recovery after pokes: all-site I/O=%d, want two listings", got)
	}
	poke()
}

func TestWhiteboardNudgeSharedStableStatRenews(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint("legacy=", legacy), func(t *testing.T) {
			n, c, target, path, now := sharedNudgeFixture(t)
			if legacy {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				path = n.dirs().legacyPath(target.key)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				old := time.Now().Add(-time.Hour)
				if err := os.Chtimes(path, old, old); err != nil {
					t.Fatal(err)
				}
			}
			n.discover()
			// Force the same-metadata gate instead of the split-directory gate.
			prior := n.identities[target.key]
			prior.dirInfo = nil
			n.identities[target.key] = prior
			*now = now.Add(c.ttl + time.Second)
			before := wsstate.FileIOCounters()
			n.discover()
			if got := recordIODelta(before, "read_file"); got != 0 {
				t.Fatalf("stable verification reread %d files", got)
			}
			before = wsstate.FileIOCounters()
			if !n.discoverTarget(target) || recordIODelta(before, "") != 0 {
				t.Fatal("stable verification failed to renew shared resolution")
			}
		})
	}
}

func TestWhiteboardNudgeSharedDiscoveryInstallOrdering(t *testing.T) {
	for _, action := range []string{"install", "write-through", "forget"} {
		t.Run(action, func(t *testing.T) {
			n, c, target, path, _ := sharedNudgeFixture(t)
			newer, err := json.Marshal(sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root, Note: "newer"})
			if err != nil {
				t.Fatal(err)
			}
			n.read = func(p string, newValue func() any) ([]byte, any, error) {
				data, v, err := readRecordFile(p, newValue)
				if err == nil {
					switch action {
					case "write-through":
						c.put(p, newer)
					case "forget":
						c.forgetKey(target.key)
					}
				}
				return data, v, err
			}
			n.discover()
			c.mu.Lock()
			entry := c.entries[path]
			c.mu.Unlock()
			if action == "forget" {
				if entry != nil {
					t.Fatal("discovery resurrected a forgotten entry")
				}
				return
			}
			if entry == nil || entry.missing {
				t.Fatalf("missing cache entry: %+v", entry)
			}
			expected := newer
			if action == "install" {
				expected, err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(entry.data, expected) {
				t.Fatalf("cached bytes=%q want=%q", entry.data, expected)
			}
			reads := 0
			c.readFile = func(p string) ([]byte, error) { reads++; return wsstate.ReadFile(p) }
			before := wsstate.FileIOCounters()
			got := recordCacheRead(t, c, path)
			if reads != 0 {
				t.Fatalf("read-through calls=%d; sites before=%v after=%v", reads, before, wsstate.FileIOCounters())
			}

			if action == "install" && got.Scope != string(roleLead) || action == "write-through" && got.Note != "newer" {
				t.Fatalf("discovery overwrote newer evidence: %+v", got)
			}
		})
	}
}

func TestWhiteboardNudgeSharedNegativePokeRechecksOnce(t *testing.T) {
	for _, created := range []bool{true, false} {
		t.Run(fmt.Sprint("created=", created), func(t *testing.T) {
			n, c, target, path, _ := sharedNudgeFixture(t)
			n.discover()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			c.forgetKey(target.key)
			if _, _, err := loadRecordWith(n.dirs(), target.key, partKey, nil, c.read); err != errSessionNotFound {
				t.Fatalf("prime negative: %v", err)
			}
			if created {
				// External creation after both cached negatives, without advancing TTL.
				nudgeWriteJSON(t, path, sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
			}
			before := wsstate.FileIOCounters()
			if got := n.discoverTarget(target); got != created {
				t.Fatalf("poke=%v, want %v", got, created)
			}
			// Production missing loads cost one stat each; a created split key adds
			// its read and post-stat after the pre-stat.
			wantIO := int64(2)
			if created {
				wantIO = 3
			}
			wantReads := int64(0)
			if created {
				wantReads = 1
			}
			if recordIODelta(before, "") != wantIO || recordIODelta(before, "read_file") != wantReads {
				t.Fatalf("negative recheck: all-site I/O=%d read_file=%d, want %d and %d", recordIODelta(before, ""), recordIODelta(before, "read_file"), wantIO, wantReads)
			}
			if _, known := n.known[target.key]; known != created {
				t.Fatalf("known after recheck=%v, want %v", known, created)
			}
			if !created {
				if _, retained := n.identities[target.key]; retained {
					t.Fatal("true deletion retained identity stamp")
				}
				if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("deleted key resurrected: %v", err)
				}
			}
		})
	}
}

func TestWhiteboardNudgeSharedExpiredDeletionAndUnreadable(t *testing.T) {
	t.Parallel()

	for _, failure := range []string{"deleted", "transient", "malformed"} {
		t.Run(failure, func(t *testing.T) {
			n, c, target, path, now := sharedNudgeFixture(t)
			n.discover()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			*now = now.Add(c.ttl)
			reads := 0
			c.readFile = func(p string) ([]byte, error) {
				reads++
				switch failure {
				case "transient":
					return nil, fs.ErrPermission
				case "malformed":
					return []byte("{"), nil
				default:
					return wsstate.ReadFile(p)
				}
			}
			if n.discoverTarget(target) {
				t.Fatal("failed identity scheduled")
			}
			want := 1
			if failure == "deleted" {
				want = 4 // initial split/legacy miss, then exactly one split/legacy recheck
			}
			if reads != want || len(n.known) != 0 || len(n.identities) != 0 {
				t.Fatalf("reads=%d known=%v stamps=%v", reads, n.known, n.identities)
			}
		})
	}
}

func TestWhiteboardNudgeSharedDeliveryInitialCachedFinalFresh(t *testing.T) {
	f := newNudgeFixture(t)
	caches := NewSessionRecordCaches()
	caches.now = func() time.Time { return nudgeNow }
	f.n.ShareSessionRecords(caches)
	c := caches.cache(f.n.dirs())
	path := f.n.dirs().partPath(f.target.key, partKey)
	recordCacheRead(t, c, path)
	if _, err := wsdashboard.ReadRegistration(f.n.dir, f.row.ReplyID); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	gate := f.n.deliveryGate(f.target)
	if got := recordIODelta(before, ""); got != 0 {
		t.Fatalf("warm initial gate: all-site I/O=%d, want zero", got)
	}
	if !gate() {
		t.Fatal("fresh unchanged identity rejected")
	}
	f.record.HarnessSession = "external-replacement"
	nudgeWriteJSON(t, path, f.record)
	before = wsstate.FileIOCounters()
	if gate() {
		t.Fatal("cached initial identity hid external harness replacement")
	}
	if got := recordIODelta(before, "read_file"); got != 1 {
		t.Fatalf("final identity read %d files, want one fresh key read", got)
	}
	if recordCacheRead(t, c, path).HarnessSession == f.record.HarnessSession {
		t.Fatal("fixture did not retain the old cached identity")
	}
}

func TestWhiteboardNudgeSharedDiscoveryReplacementQuietAndPrecedence(t *testing.T) {
	t.Parallel()

	n, c, target, path, _ := sharedNudgeFixture(t)
	ageNudgeKeyDir(t, n, target.key)
	n.discover()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	replaced := append([]byte(nil), raw...)
	for i := range replaced {
		if i+6 <= len(replaced) && string(replaced[i:i+6]) == "\"lead\"" {
			copy(replaced[i:i+6], "\"xxxx\"")
			break
		}
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, replaced, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if got := n.discover(); len(got) != 0 || recordCacheRead(t, c, path).Scope != "xxxx" {
		t.Fatal("same-size same-mtime replacement retained cached lead")
	}
	nudgeWriteJSON(t, path, sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	// Future metadata deterministically remains outside the quiet period.
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}}) || len(n.identities) != 0 {
		t.Fatalf("quiet period changed: found=%v stamps=%v", got, n.identities)
	}
	nudgeWriteJSON(t, n.dirs().legacyPath(target.key), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	nudgeWriteJSON(t, path, sessionKeyRecord{SchemaVersion: 999, Scope: string(roleLead), Root: target.root})
	if got := n.discover(); len(got) != 0 || n.discoverTarget(target) {
		t.Fatal("unsupported split fell back to legacy or retained cached lead")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	c.forgetKey(target.key)
	if !n.discoverTarget(target) {
		t.Fatal("missing split did not resolve valid legacy record")
	}
}
