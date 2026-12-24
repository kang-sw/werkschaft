package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

func assertRegistrationFills(t *testing.T, want int) {
	t.Helper()
	registrationCache.mu.Lock()
	n := len(registrationCache.fills)
	registrationCache.mu.Unlock()
	if n != want {
		t.Fatalf("in-flight registration paths=%d, want %d", n, want)
	}
}

// Begin and publish are split explicitly to make the invalidation ordering
// deterministic without a filesystem race or a production test hook.
func TestRegistrationFillUnrelatedForgetKeepsPublication(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing=%t", missing), func(t *testing.T) {
			dir := t.TempDir()
			row := Registration{ReplyID: "filling", Project: "/kept"}
			if err := WriteRegistration(dir, row); err != nil {
				t.Fatal(err)
			}
			path := RegistrationPath(dir, row.ReplyID)
			t.Cleanup(func() { forgetRegistration(path) })
			backdateRegistration(t, path, time.Unix(946684800, 0))
			entry := registrationCacheEntry{info: mustStat(t, path), reg: row, checkedAt: time.Now(), stable: true}
			_, _, fill := beginRegistrationRead(path, time.Now(), 0)
			defer finishRegistrationRead(path, fill)
			for i := range 32 {
				id := fmt.Sprintf("unrelated%d", i)
				if missing {
					if _, err := ReadRegistrationFresh(dir, id); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("missing row: %v", err)
					}
				} else {
					forgetRegistration(RegistrationPath(dir, id))
				}
				assertRegistrationFills(t, 1)
			}
			cacheRegistration(path, entry, fill)
			if got, stats, reads, err := readCounted(t, dir, row.ReplyID); err != nil || got.Project != row.Project || stats != 1 || reads != 0 {
				t.Fatalf("published row: %+v %v stats=%d reads=%d, want 1 stat, 0 reads", got, err, stats, reads)
			}
			// A rejected publication costs another read_file on the next
			// authoritative read. Same-key forget remains that control case.
			forgetRegistration(path)
			cacheRegistration(path, entry, fill)
			if _, stats, reads, err := readCounted(t, dir, row.ReplyID); err != nil || stats != 1 || reads != 1 {
				t.Fatalf("fenced row: %v stats=%d reads=%d, want 1 stat, 1 read", err, stats, reads)
			}
			assertRegistrationFills(t, 0)
			t.Log("next authoritative read_file: unrelated forget=0, same-key fenced fill=1")
		})
	}
	assertRegistrationFills(t, 0)
}

func TestRegistrationFillSameKeyForgetFencesStale(t *testing.T) {
	path := RegistrationPath(t.TempDir(), "fenced")
	t.Cleanup(func() { forgetRegistration(path) })
	_, _, first := beginRegistrationRead(path, time.Now(), 0)
	_, _, second := beginRegistrationRead(path, time.Now(), 0)
	if first != second || first.readers != 2 {
		t.Fatal("overlapping reads did not share a live per-key token")
	}
	assertRegistrationFills(t, 1)
	forgetRegistration(path)
	_, _, current := beginRegistrationRead(path, time.Now(), 0)
	if current == first {
		t.Fatal("same-key forget reused the stale token")
	}
	finishRegistrationRead(path, first)
	cacheRegistration(path, registrationCacheEntry{reg: Registration{Project: "current"}}, current)
	cacheRegistration(path, registrationCacheEntry{reg: Registration{Project: "stale"}}, second)
	finishRegistrationRead(path, second)
	registrationCache.mu.Lock()
	got := registrationCache.entries[path].reg.Project
	active := registrationCache.fills[path]
	registrationCache.mu.Unlock()
	if got != "current" || active != current {
		t.Fatalf("stale completion changed current generation: project=%q token=%p, want current/%p", got, active, current)
	}
	finishRegistrationRead(path, current)
	assertRegistrationFills(t, 0)
	// Even after all live tokens disappear, the old pointer cannot publish.
	cacheRegistration(path, registrationCacheEntry{reg: Registration{Project: "stale"}}, first)
	registrationCache.mu.Lock()
	got = registrationCache.entries[path].reg.Project
	registrationCache.mu.Unlock()
	if got != "current" {
		t.Fatalf("finished stale token published %q", got)
	}
}

func TestRegistrationFillSharedTokenLivesUntilLastRead(t *testing.T) {
	dir := t.TempDir()
	a, b := RegistrationPath(dir, "a"), RegistrationPath(dir, "b")
	_, _, first := beginRegistrationRead(a, time.Now(), 0)
	_, _, second := beginRegistrationRead(a, time.Now(), 0)
	_, _, other := beginRegistrationRead(b, time.Now(), 0)
	assertRegistrationFills(t, 2)
	finishRegistrationRead(a, first)
	assertRegistrationFills(t, 2)
	cacheRegistration(a, registrationCacheEntry{reg: Registration{Project: "last"}}, second)
	finishRegistrationRead(a, second)
	assertRegistrationFills(t, 1)
	finishRegistrationRead(b, other)
	assertRegistrationFills(t, 0)
	registrationCache.mu.Lock()
	got := registrationCache.entries[a].reg.Project
	registrationCache.mu.Unlock()
	forgetRegistration(a)
	if got != "last" {
		t.Fatalf("first completion invalidated remaining read: %q", got)
	}
}

func TestRegistrationFillLeaseHitSkipsTokenAndExpiryCleansUp(t *testing.T) {
	dir := t.TempDir()
	row := Registration{ReplyID: "leasefill", Project: "leased"}
	if err := WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	path := RegistrationPath(dir, row.ReplyID)
	t.Cleanup(func() { forgetRegistration(path) })
	backdateRegistration(t, path, time.Unix(946684800, 0))
	if _, err := ReadRegistration(dir, row.ReplyID); err != nil {
		t.Fatal(err)
	}
	assertRegistrationFills(t, 0)
	_, _, active := beginRegistrationRead(path, time.Now(), 0)
	stats, reads := registryIO("stat"), registryIO("read_file")
	for range 3 {
		if got, err := ReadRegistration(dir, row.ReplyID); err != nil || got.Project != row.Project {
			t.Fatalf("leased row: %+v %v", got, err)
		}
	}
	registrationCache.mu.Lock()
	readers := active.readers
	e := registrationCache.entries[path]
	e.checkedAt = time.Now().Add(-time.Hour)
	registrationCache.entries[path] = e
	registrationCache.mu.Unlock()
	if readers != 1 || registryIO("stat") != stats || registryIO("read_file") != reads {
		t.Fatal("leased hit touched a fill token or filesystem")
	}
	finishRegistrationRead(path, active)
	if got, err := ReadRegistration(dir, row.ReplyID); err != nil || got.Project != row.Project {
		t.Fatalf("expired row: %+v %v", got, err)
	}
	if s, r := registryIO("stat")-stats, registryIO("read_file")-reads; s != 1 || r != 0 {
		t.Fatalf("expired stable row stat=%d read=%d, want 1 stat, 0 reads", s, r)
	}
	assertRegistrationFills(t, 0)
}

func TestRegistrationFillErrorPathsLeaveNoTokens(t *testing.T) {
	for _, body := range []string{"missing", "directory", "{", `{}`, `{"reply_id":"other"}`} {
		t.Run(body, func(t *testing.T) {
			dir := t.TempDir()
			path := RegistrationPath(dir, "badfill")
			if err := os.MkdirAll(SessionDir(dir, "badfill"), 0o755); err != nil {
				t.Fatal(err)
			}
			switch body {
			case "missing":
			case "directory":
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for range 3 {
				if _, err := ReadRegistrationFresh(dir, "badfill"); err == nil {
					t.Fatal("unreadable/invalid registration succeeded")
				}
				assertRegistrationFills(t, 0)
			}
		})
	}
}
