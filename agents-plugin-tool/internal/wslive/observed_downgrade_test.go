package wslive

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Replica of 9dcfe90b3 observed.go:396-424. In particular, this reader lists
// only model-evidence/ and never discovers or opens either JSONL segment.
func readObservedOldLayout(dir string) (records []ObservedRecord, complete bool, err error) {
	entries, err := wsstate.ReadDir(filepath.Join(dir, ObservedDirName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	st := NewState("")
	complete = true
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		r, valid, err := readObservedRecord(filepath.Join(dir, ObservedDirName, entry.Name()), wsstate.Open)
		if err == nil && valid {
			records = append(records, r)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			complete = false
		}
	}
	st.SeedObserved(records)
	out := make([]ObservedRecord, 0, len(st.observations))
	for _, r := range st.observations {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return observationKey(out[i]) < observationKey(out[j]) })
	return out, complete, nil
}

func TestObservedT1DowngradeAndReopen(t *testing.T) {
	dir := t.TempDir()
	newRecords := []ObservedRecord{
		logRecord("", 1, "new-first"),
		logRecord("", 2, "new-second"),
		logRecord("child", 3, "new-child"),
	}
	log := NewObservedLog(dir)
	log.maxBytes = 1
	appendLog(t, log, newRecords[0])
	appendLog(t, log, newRecords[1:]...)
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	before := evidenceBytes(t, dir)
	for name, raw := range before {
		if len(raw) == 0 {
			t.Fatalf("empty segment %s", name)
		}
	}
	if got, complete, err := readObservedOldLayout(dir); err != nil || !complete || len(got) != 0 {
		t.Fatalf("old reader saw new-only evidence: %+v complete=%t err=%v", got, complete, err)
	}

	// An old binary adds its own evidence, including an identity that conflicts
	// with a segment. Legacy-first precedence wins after the new binary reopens.
	collision := newRecords[1]
	collision.Model, collision.At = "old-winner", 100
	legacy := []ObservedRecord{collision, logRecord("", 4, "old-latest"), logRecord("old-child", 5, "old-child")}
	for _, r := range legacy {
		writeLogLegacy(t, dir, r)
	}
	if got := evidenceBytes(t, dir); !reflect.DeepEqual(got, before) {
		t.Fatal("downgraded writes changed JSONL bytes")
	}
	old, complete, err := readObservedOldLayout(dir)
	if err != nil || !complete || len(old) != len(legacy) || !reflect.DeepEqual(logModels(old), logModels(legacy)) {
		t.Fatalf("old reader=%+v complete=%t err=%v", old, complete, err)
	}
	if got := evidenceBytes(t, dir); !reflect.DeepEqual(got, before) {
		t.Fatal("old reader changed JSONL bytes")
	}

	wantState := NewState("")
	wantState.SeedObserved(legacy)
	wantState.SeedObserved(newRecords)
	want := make([]ObservedRecord, 0, len(wantState.observations))
	for _, r := range wantState.observations {
		want = append(want, r)
	}
	sort.Slice(want, func(i, j int) bool { return observationKey(want[i]) < observationKey(want[j]) })
	if got := readLog(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("reopen did not restore the legacy-first union: got=%+v want=%+v", got, want)
	}
	var cache ObservedCache
	if got := cache.Load(dir); got == nil || !reflect.DeepEqual(got.models, wantState.observed) {
		t.Fatalf("cold cache did not restore the union: %+v", got)
	}
	if got := evidenceBytes(t, dir); !reflect.DeepEqual(got, before) {
		t.Fatal("new reopen changed retained JSONL bytes")
	}
}
