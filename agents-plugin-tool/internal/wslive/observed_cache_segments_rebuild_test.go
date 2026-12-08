package wslive

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestObservedCacheSegmentPrecedenceAndLateTail(t *testing.T) {
	dir := t.TempDir()
	log := NewObservedLog(dir)
	defer log.Close()
	previous := logRecord("", 1, "previous")
	appendLog(t, log, previous)
	log.maxBytes = 1
	active := logRecord("", 5, "active")
	appendLog(t, log, active)
	log.maxBytes = observedLogSegmentBytes
	cache, clock := segmentCache(t)
	cacheParity(t, cache, dir)
	// Duplicate previous lines take precedence over an existing active winner.
	duplicate := active
	duplicate.Model = "previous-winner"
	raw, err := frameObserved([]ObservedRecord{duplicate, logRecord("", 3, "late")})
	if err != nil {
		t.Fatal(err)
	}
	f, err := wsstate.OpenAppendShared(filepath.Join(dir, observedLogPreviousName), 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(observedValidationInterval)
	got := cacheParity(t, cache, dir)
	if got.models[""].Current.Model != "previous-winner" || len(got.models[""].History) != 3 {
		t.Fatal("previous duplicate or late record did not rebuild the fold")
	}
	winner := cache.sessions[dir].read.winners[observationKey(active)]
	if winner.source != 1 {
		t.Fatal("previous tail did not replace later source winner")
	}
	// A later duplicate is a loser and retains the same projection.
	appendLog(t, log, active)
	*clock = clock.Add(observedValidationInterval)
	if cacheParity(t, cache, dir) != got {
		t.Fatal("later duplicate rebuilt projection")
	}
	// A new legacy file wins even when it sorts after all earlier legacy files.
	legacy := active
	legacy.Model = "legacy-winner"
	writeLogLegacy(t, dir, legacy)
	cache.Invalidate(dir)
	got = cacheParity(t, cache, dir)
	if got.models[""].Current.Model != "legacy-winner" ||
		cache.sessions[dir].read.winners[observationKey(active)].source != 0 {
		t.Fatal("legacy did not win against previous and active")
	}
}

func TestObservedCachePreviousChangesRebuildBoth(t *testing.T) {
	for _, action := range []string{"appear", "replace", "shrink", "vanish", "active-replace", "active-shrink", "active-vanish"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			r := logRecord("", 1, "model")
			if err := WriteObserved(dir, []ObservedRecord{r}); err != nil {
				t.Fatal(err)
			}
			previous := filepath.Join(dir, observedLogPreviousName)
			writePrevious := func(records []ObservedRecord) {
				t.Helper()
				staging := t.TempDir()
				if err := WriteObserved(staging, records); err != nil {
					t.Fatal(err)
				}
				if err := wsstate.ReplaceFileOnce(ObservedLogPath(staging), previous); err != nil {
					t.Fatal(err)
				}
			}
			if action != "appear" {
				writePrevious([]ObservedRecord{r, logRecord("child", 2, "child")})
			}
			cache, clock := segmentCache(t)
			cacheParity(t, cache, dir)
			before := cache.sessions[dir].read.segments
			switch action {
			case "appear", "replace":
				writePrevious([]ObservedRecord{r})
			case "shrink":
				if err := os.Truncate(previous, 0); err != nil {
					t.Fatal(err)
				}
			case "vanish":
				if err := os.Remove(previous); err != nil {
					t.Fatal(err)
				}
			case "active-replace":
				staging := t.TempDir()
				if err := WriteObserved(staging, []ObservedRecord{logRecord("", 3, "replacement")}); err != nil {
					t.Fatal(err)
				}
				if err := wsstate.ReplaceFileOnce(ObservedLogPath(staging), ObservedLogPath(dir)); err != nil {
					t.Fatal(err)
				}
			case "active-shrink":
				if err := os.Truncate(ObservedLogPath(dir), 0); err != nil {
					t.Fatal(err)
				}
			case "active-vanish":
				if err := os.Remove(ObservedLogPath(dir)); err != nil {
					t.Fatal(err)
				}
			}
			opens := cache.Opens()
			*clock = clock.Add(observedValidationInterval)
			cacheParity(t, cache, dir)
			wantOpens := int64(2)
			if action == "vanish" || action == "active-vanish" {
				wantOpens = 1
			}
			if cache.Opens()-opens != wantOpens {
				t.Fatalf("rebuild opens=%d want=%d", cache.Opens()-opens, wantOpens)
			}
			after := cache.sessions[dir].read.segments
			if action == "replace" && before[0].stamp.ID == after[0].stamp.ID {
				t.Fatal("fixture did not replace previous identity")
			}
			if action == "shrink" && after[0].offset != 0 {
				t.Fatal("shrunken previous retained its old offset")
			}
		})
	}
}

func TestObservedCacheSegmentErrorsRetainAndRetry(t *testing.T) {
	for _, operation := range []string{"stat", "open", "read"} {
		t.Run(operation, func(t *testing.T) {
			dir := t.TempDir()
			if err := WriteObserved(dir, []ObservedRecord{logRecord("", 1, "first")}); err != nil {
				t.Fatal(err)
			}
			cache, clock := segmentCache(t)
			fail := false
			cache.statPath = func(path string) (wsstate.FileStamp, error) {
				if fail && operation == "stat" && filepath.Base(path) == ObservedLogName {
					return wsstate.FileStamp{}, os.ErrPermission
				}
				return wsstate.StatPath(path)
			}
			cache.segmentOpen = func(path string) (*os.File, error) {
				if fail && operation == "open" {
					return nil, os.ErrPermission
				}
				return wsstate.OpenReadShared(path)
			}
			cache.segmentRead = func(r io.Reader) ([]byte, error) {
				if fail && operation == "read" {
					return nil, io.ErrUnexpectedEOF
				}
				return io.ReadAll(r)
			}
			first := cache.Load(dir)
			before := cache.sessions[dir].read.segments[1]
			if err := WriteObserved(dir, []ObservedRecord{logRecord("", 2, "second")}); err != nil {
				t.Fatal(err)
			}
			fail = true
			*clock = clock.Add(observedValidationInterval)
			if cache.Load(dir) != first || !reflect.DeepEqual(before, cache.sessions[dir].read.segments[1]) || cache.sessions[dir].read.checked {
				t.Fatal("failed segment validation changed published evidence or offset")
			}
			fail = false
			cacheParity(t, cache, dir) // unvalidated failure retries without clock movement
		})
	}
}

func TestObservedCacheTailHandleMismatchRebuilds(t *testing.T) {
	dir := t.TempDir()
	if err := WriteObserved(dir, []ObservedRecord{logRecord("", 1, "first")}); err != nil {
		t.Fatal(err)
	}
	cache, clock := segmentCache(t)
	moved := false
	cache.segmentOpen = func(path string) (*os.File, error) {
		if moved {
			moved = false
			staging := t.TempDir()
			if err := WriteObserved(staging, []ObservedRecord{logRecord("", 3, "replacement")}); err != nil {
				return nil, err
			}
			if err := wsstate.ReplaceFileOnce(ObservedLogPath(staging), path); err != nil {
				return nil, err
			}
		}
		return wsstate.OpenReadShared(path)
	}
	cacheParity(t, cache, dir)
	if err := WriteObserved(dir, []ObservedRecord{logRecord("", 2, "tail")}); err != nil {
		t.Fatal(err)
	}
	moved = true
	opens := cache.Opens()
	*clock = clock.Add(observedValidationInterval)
	got := cacheParity(t, cache, dir)
	if cache.Opens()-opens != 2 || got.models[""].Current.Model != "replacement" {
		t.Fatal("tail identity mismatch did not reread active from zero")
	}
}

func TestObservedCacheLegacyListingFailureKeepsSegments(t *testing.T) {
	dir := t.TempDir()
	if err := WriteObserved(dir, []ObservedRecord{logRecord("", 1, "segment")}); err != nil {
		t.Fatal(err)
	}
	writeLogLegacy(t, dir, logRecord("child", 1, "legacy"))
	cache, clock := segmentCache(t)
	fail := false
	cache.readDir = func(path string) ([]os.DirEntry, error) {
		if fail {
			return nil, os.ErrPermission
		}
		return wsstate.ReadDir(path)
	}
	first := cacheParity(t, cache, dir)
	fail = true
	*clock = clock.Add(observedResweep)
	if cache.Load(dir) != first || cache.sessions[dir].read.dirInfo != nil {
		t.Fatal("failed listing wiped segment or legacy evidence")
	}
	if err := WriteObserved(dir, []ObservedRecord{logRecord("", 2, "tail")}); err != nil {
		t.Fatal(err)
	}
	got := cache.Load(dir)
	if got.models[""].Current.Model != "tail" || got.models["child"].Current.Model != "legacy" {
		t.Fatal("failed legacy listing prevented segment tail publication")
	}
	fail = false
	cacheParity(t, cache, dir)
}

func TestObservedCacheAbsentLegacyInvalidateDuringLoad(t *testing.T) {
	dir := t.TempDir()
	if err := WriteObserved(dir, []ObservedRecord{logRecord("", 1, "segment")}); err != nil {
		t.Fatal(err)
	}
	cache, clock := segmentCache(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	block := false
	cache.statPath = func(path string) (wsstate.FileStamp, error) {
		if block && filepath.Base(path) == ObservedLogName {
			close(entered)
			<-release
		}
		return wsstate.StatPath(path)
	}
	cache.Load(dir) // remembers absent legacy
	*clock = clock.Add(observedValidationInterval)
	block = true
	done := make(chan struct{})
	go func() { cache.Load(dir); close(done) }()
	wstestutil.WaitSignal(t, "segment validation entered", entered)
	writeLogLegacy(t, dir, logRecord("child", 2, "legacy"))
	cache.Invalidate(dir)
	unblock.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "invalidated validation published", done)
	block = false
	got := cacheParity(t, cache, dir)
	if got.models["child"] == nil {
		t.Fatal("in-flight load erased absent-directory invalidation")
	}
	// Also exercise a stat failure as distinct from absence.
	cache.statPath = func(string) (wsstate.FileStamp, error) { return wsstate.FileStamp{}, errors.New("probe failed") }
	cache.Invalidate(dir)
	if cache.Load(dir) != got {
		t.Fatal("probe error erased evidence after invalidation")
	}
}
