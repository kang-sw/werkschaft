package wsdashboard

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func observedClockRead(cache *SnapshotCache, dir, id string, now time.Time) LiveStoreFingerprint {
	// Other stores are already known so operation counts cover only evidence.
	print, _, _ := cache.ReadLiveStoresClock(io.Discard, dir, id, now, LiveStoreFingerprint{known: AllLiveStores}, LiveObserved)
	return print
}

func observedClockCache(dir, id string) *SnapshotCache {
	cache := &SnapshotCache{now: func() time.Time { return testNow }}
	cache.SetLive(dir, id, wslive.Snapshot{SchemaVersion: 1, UpdatedAt: testNow.UnixMilli()})
	return cache
}

func TestObservedFingerprintWarmTTLAndRoutineInvalidation(t *testing.T) {
	for _, present := range []bool{false, true} {
		t.Run(fmt.Sprintf("present=%t", present), func(t *testing.T) {
			dir, id := t.TempDir(), "observedttl"
			sd := SessionDir(dir, id)
			if err := os.MkdirAll(sd, 0700); err != nil {
				t.Fatal(err)
			}
			if present {
				if err := os.WriteFile(wslive.ObservedLogPath(sd), []byte("first"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cache := observedClockCache(dir, id)
			before := wsstate.FileIOCounters()
			first := observedClockRead(cache, dir, id, testNow)
			if delta := wsstate.FileIOCounters()["file_io_stat"] - before["file_io_stat"]; delta != 3 {
				t.Fatalf("cold evidence stats=%d, want 3", delta)
			}
			if strings.Contains(first.parts[0], wslive.ObservedLogName+" absent") == present {
				t.Fatalf("presence print=%q", first.parts[0])
			}
			entry := cache.observedPrint.entries[sd]
			// This foreign write has no local generation signal.
			if err := os.WriteFile(wslive.ObservedLogPath(sd), []byte("foreign growth"), 0600); err != nil {
				t.Fatal(err)
			}
			before = wsstate.FileIOCounters()
			for _, offset := range []time.Duration{0, time.Second, 4 * time.Second, fileCacheValidationInterval - time.Nanosecond} {
				cache.Invalidate(dir, id)
				cache.Sweep()
				got := observedClockRead(cache, dir, id, testNow.Add(offset))
				if got.parts[0] != first.parts[0] || cache.observedPrint.entries[sd] != entry || entry.checkedAt != testNow {
					t.Fatal("warm read rebuilt or extended the evidence print")
				}
			}
			after := wsstate.FileIOCounters()
			for _, op := range []string{"stat", "read_file", "read_dir"} {
				if delta := after["file_io_"+op] - before["file_io_"+op]; delta != 0 {
					t.Fatalf("warm evidence %s=%d, want 0", op, delta)
				}
			}
			// Cache hits just before the boundary cannot extend its original TTL.
			expired := observedClockRead(cache, dir, id, testNow.Add(fileCacheValidationInterval))
			if expired.parts[0] == first.parts[0] {
				t.Fatal("TTL expiry missed foreign write")
			}
			if delta := wsstate.FileIOCounters()["file_io_stat"] - after["file_io_stat"]; delta != 3 {
				t.Fatalf("expired evidence stats=%d, want 3", delta)
			}
			// A backwards supplied clock also forces validation.
			before = wsstate.FileIOCounters()
			observedClockRead(cache, dir, id, testNow)
			if delta := wsstate.FileIOCounters()["file_io_stat"] - before["file_io_stat"]; delta != 3 {
				t.Fatalf("backwards-clock stats=%d, want 3", delta)
			}
		})
	}
}

func TestObservedFingerprintExplicitResetAndForget(t *testing.T) {
	for _, reset := range []string{"target", "all", "forget"} {
		t.Run(reset, func(t *testing.T) {
			dir, id := t.TempDir(), "observedreset"
			sd := SessionDir(dir, id)
			if err := os.MkdirAll(sd, 0700); err != nil {
				t.Fatal(err)
			}
			cache := observedClockCache(dir, id)
			first := observedClockRead(cache, dir, id, testNow)
			if err := os.WriteFile(wslive.ObservedLogPath(sd), []byte("foreign"), 0600); err != nil {
				t.Fatal(err)
			}
			switch reset {
			case "target":
				cache.invalidateObserved(sd)
			case "all":
				cache.invalidateObserved()
			case "forget":
				cache.Forget(dir, id)
			}
			before := wsstate.FileIOCounters()
			next := observedClockRead(cache, dir, id, testNow)
			if next.parts[0] == first.parts[0] {
				t.Fatal("reset did not refresh evidence")
			}
			if delta := wsstate.FileIOCounters()["file_io_stat"] - before["file_io_stat"]; delta != 3 {
				t.Fatalf("reset stats=%d, want 3", delta)
			}
		})
	}
}

func TestObservedFingerprintLocalGenerationAndPreStatSample(t *testing.T) {
	dir, id := t.TempDir(), "observedgeneration"
	sd := SessionDir(dir, id)
	cache := observedClockCache(dir, id)
	first := observedClockRead(cache, dir, id, testNow)
	log := wslive.NewObservedLog(sd)
	defer log.Close()
	appendRecord := func(i int) {
		t.Helper()
		if err := log.Append([]wslive.ObservedRecord{{ModelObservation: wslive.ModelObservation{
			ID: fmt.Sprint(i), Model: "model", Source: "pi.assistant", At: int64(i + 1),
		}}}); err != nil {
			t.Fatal(err)
		}
	}
	appendRecord(0)
	next := observedClockRead(cache, dir, id, testNow)
	if next.parts[0] == first.parts[0] {
		t.Fatal("local append did not expire absent print")
	}
	cache.invalidateObserved(sd)
	// Append after the three stats but before publication: the completed print
	// must carry the generation sampled before those stats, not the newer one.
	list := func(tag string, names func() ([]string, error)) ([]string, error) {
		got, err := names()
		if tag == "model-evidence" {
			appendRecord(1)
		}
		return got, err
	}
	raced, _, _ := cache.readLiveStoresClock(io.Discard, dir, id, testNow, next, LiveObserved, list)
	if raced.parts[0] != next.parts[0] {
		t.Fatal("fixture did not capture the pre-append stat result")
	}
	if got := observedClockRead(cache, dir, id, testNow); got.parts[0] == raced.parts[0] {
		t.Fatal("concurrent append was hidden by a post-stat generation sample")
	}
}

func TestObservedFingerprintImmutablePrintAndErrors(t *testing.T) {
	cache := &SnapshotCache{}
	dir := t.TempDir()
	calls := 0
	names := []string{"active absent", "previous absent", "legacy absent"}
	load := func() ([]string, error) { calls++; return names, nil }
	first := cache.observedFingerprint(dir, testNow, load)
	names[0] = "caller mutated names"
	allocs := testing.AllocsPerRun(100, func() {
		if got := cache.observedFingerprint(dir, testNow, load); got != first {
			t.Fatal("cached print retained mutable names")
		}
	})
	if calls != 1 || allocs != 0 {
		t.Fatalf("warm completed print: loads=%d allocations=%g, want 1 and 0", calls, allocs)
	}
	cache.invalidateObserved(dir)
	failure := errors.New("injected stat failure")
	if got := cache.observedFingerprint(dir, testNow, func() ([]string, error) { return nil, failure }); got != "" {
		t.Fatalf("error print=%q, want empty", got)
	}
	if got := cache.observedFingerprint(dir, testNow, load); got == "" || calls != 2 {
		t.Fatal("transient error cached instead of retried")
	}
}

func TestObservedFingerprintBoundedAndInstanceLocal(t *testing.T) {
	dir := t.TempDir()
	cache, other := &SnapshotCache{}, &SnapshotCache{}
	calls := 0
	load := func() ([]string, error) { calls++; return []string{"absent"}, nil }
	for i := 0; i < observedFingerprintLimit+2; i++ {
		cache.observedFingerprint(filepath.Join(dir, fmt.Sprint(i)), testNow, load)
		if len(cache.observedPrint.entries) > observedFingerprintLimit || cache.observedPrint.order.Len() > observedFingerprintLimit {
			t.Fatal("evidence cache exceeded bound")
		}
	}
	recent := filepath.Join(dir, fmt.Sprint(observedFingerprintLimit+1))
	before := calls
	cache.observedFingerprint(recent, testNow, load)
	cache.invalidateObserved(filepath.Join(dir, "unknown"))
	cache.observedFingerprint(recent, testNow, load)
	if calls != before {
		t.Fatal("ordinary read or unrelated reset flushed retained evidence")
	}
	cache.observedFingerprint(filepath.Join(dir, "0"), testNow, load)
	other.observedFingerprint(recent, testNow, load)
	if calls != before+2 {
		t.Fatal("eviction or independent cache reused another entry")
	}
}

func TestObservedFingerprintNilReceiverReadsFresh(t *testing.T) {
	dir, id := t.TempDir(), "observednil"
	sd := SessionDir(dir, id)
	if err := os.MkdirAll(sd, 0700); err != nil {
		t.Fatal(err)
	}
	var cache *SnapshotCache
	first := observedClockRead(cache, dir, id, testNow)
	if err := os.WriteFile(wslive.ObservedLogPath(sd), []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if next := observedClockRead(cache, dir, id, testNow); next.parts[0] == first.parts[0] {
		t.Fatal("nil receiver cached a foreign writer")
	}
	cache.invalidateObserved()
}

func TestObservedFingerprintResetFencesInflightFill(t *testing.T) {
	for _, reset := range []string{"target", "all", "forget", "evict", "http", "notify"} {
		t.Run(reset, func(t *testing.T) {
			dir, id := t.TempDir(), "observedfence"
			sd := SessionDir(dir, id)
			cache := &SnapshotCache{}
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "fill joined", done) })
			go func() {
				defer close(done)
				cache.observedFingerprint(sd, testNow, func() ([]string, error) {
					close(entered)
					<-release
					return []string{"stale"}, nil
				})
			}()
			wstestutil.WaitSignal(t, "fill outside cache lock", entered)
			resetDone := make(chan struct{})
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "reset joined", resetDone) })
			go func() {
				defer close(resetDone)
				switch reset {
				case "target":
					cache.invalidateObserved(sd)
				case "all":
					cache.invalidateObserved()
				case "forget":
					cache.Forget(dir, id)
				case "evict":
					for i := 0; i < observedFingerprintLimit; i++ {
						cache.observedFingerprint(filepath.Join(dir, fmt.Sprint(i)), testNow, func() ([]string, error) { return nil, nil })
					}
				case "http", "notify":
					d := &Daemon{dir: dir, snapshots: cache, stop: make(chan struct{}), stats: &streamStats{}}
					if reset == "http" {
						r := httptest.NewRequest(http.MethodPost, "/nudge", strings.NewReader(fmt.Sprintf(`{"reply_id":%q,"project":"/project"}`, id)))
						w := httptest.NewRecorder()
						d.handleNudge(w, r)
						if w.Code != http.StatusNotFound {
							t.Errorf("unknown-session nudge=%d, want 404", w.Code)
						}
					} else if _, handled := d.NotifySessionChange(dir, NudgeBody{ReplyID: id, Project: "/project"}); !handled {
						t.Error("notify refused state directory")
					}
				}
			}()
			wstestutil.WaitSignal(t, "reset while fill is blocked", resetDone)
			fresh := cache.observedFingerprint(sd, testNow, func() ([]string, error) { return []string{"fresh"}, nil })
			unblock()
			wstestutil.WaitSignal(t, "old fill complete", done)
			got := cache.observedFingerprint(sd, testNow, func() ([]string, error) { t.Error("fresh print discarded"); return nil, nil })
			if got != fresh {
				t.Fatalf("stale fill replaced reset: %q", got)
			}
		})
	}
}

func TestObservedFingerprintUnknownNudgesDoNotFlushOtherSessions(t *testing.T) {
	dir := t.TempDir()
	cache := &SnapshotCache{}
	known := SessionDir(dir, "knownsession")
	cache.observedFingerprint(known, testNow, func() ([]string, error) { return []string{"held"}, nil })
	d := &Daemon{dir: dir, snapshots: cache, stop: make(chan struct{}), stats: &streamStats{}}
	for _, id := range []string{"", "../invalid", "unknownsession"} {
		r := httptest.NewRequest(http.MethodPost, "/nudge", strings.NewReader(fmt.Sprintf(`{"reply_id":%q}`, id)))
		d.handleNudge(httptest.NewRecorder(), r)
		d.NotifySessionChange(dir, NudgeBody{ReplyID: id})
	}
	if got := cache.observedFingerprint(known, testNow, func() ([]string, error) { t.Error("unrelated print flushed"); return nil, nil }); !strings.Contains(got, "held") {
		t.Fatal("unrelated fingerprint changed")
	}
}

type observedFingerprintSource func(Registration) (SessionData, bool, error)

func (read observedFingerprintSource) ReadSession(reg Registration) (SessionData, bool, error) {
	return read(reg)
}

func TestObservedFingerprintNudgePathsInvalidateBeforeIndex(t *testing.T) {
	for _, path := range []string{"http", "notify"} {
		t.Run(path, func(t *testing.T) {
			dir, project, id := t.TempDir(), t.TempDir(), "observednudge"
			reg := register(t, dir, id, project, testNow)
			cache := observedClockCache(dir, id)
			var mu sync.Mutex
			var last string
			src := observedFingerprintSource(func(Registration) (SessionData, bool, error) {
				cache.Invalidate(dir, id) // ordinary source reads preserve the print
				print := observedClockRead(cache, dir, id, testNow)
				mu.Lock()
				last = print.parts[0]
				mu.Unlock()
				return SessionData{Fingerprint: print.parts[0], LiveStores: print}, true, nil
			})
			idx := NewIndex(IndexOptions{Dir: dir, Source: src, Now: func() time.Time { return testNow }})
			t.Cleanup(idx.Close)
			idx.Refresh()
			idx.Settle()
			first := observedClockRead(cache, dir, id, testNow).parts[0]
			// Raw file write models a foreign writer: no ObservedGeneration bump.
			if err := os.WriteFile(wslive.ObservedLogPath(SessionDir(dir, id)), []byte("foreign"), 0600); err != nil {
				t.Fatal(err)
			}
			if got := observedClockRead(cache, dir, id, testNow).parts[0]; got != first {
				t.Fatal("foreign write was not held inside fixed-clock TTL")
			}
			// An unrelated cached session must survive every nudge path.
			other := SessionDir(dir, "unrelated")
			otherPrint := cache.observedFingerprint(other, testNow, func() ([]string, error) { return nil, nil })
			d := &Daemon{dir: dir, snapshots: cache, index: idx, stop: make(chan struct{}), stats: &streamStats{}}
			body := NudgeBody{ReplyID: id, Project: reg.Project}
			if path == "http" {
				r := httptest.NewRequest(http.MethodPost, "/nudge", strings.NewReader(fmt.Sprintf(`{"reply_id":%q,"project":%q}`, id, project)))
				w := httptest.NewRecorder()
				d.handleNudge(w, r)
				if w.Code != http.StatusNoContent {
					t.Fatalf("nudge=%d %s", w.Code, w.Body.String())
				}
			} else if _, handled := d.NotifySessionChange(dir, body); !handled {
				t.Fatal("in-process nudge refused")
			}
			idx.Settle()
			mu.Lock()
			indexed := last
			mu.Unlock()
			if indexed == first || !strings.Contains(indexed, "size=7") {
				t.Fatalf("index read stale evidence after %s nudge: %q", path, indexed)
			}
			if got := cache.observedFingerprint(other, testNow, func() ([]string, error) { t.Error("unrelated cache reset"); return nil, nil }); got != otherPrint {
				t.Fatal("unrelated print changed")
			}
		})
	}
}
