package wslive

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"testing"
)

func retentionRecords(agent string, n int) []ObservedRecord {
	var records []ObservedRecord
	for i := 1; i <= n; i++ {
		records = append(records, ObservedRecord{AgentID: agent, ModelObservation: ModelObservation{
			ID: fmt.Sprintf("y-%02d", i), Model: "Y", Source: "pi.assistant", At: int64(i * 1000),
		}})
	}
	return records
}

func assertRetentionMembers(t *testing.T, got, want []ObservedRecord) {
	t.Helper()
	keys := func(records []ObservedRecord) []string {
		out := make([]string, 0, len(records))
		for _, r := range records {
			out = append(out, observationKey(r))
		}
		sort.Strings(out)
		return out
	}
	if !reflect.DeepEqual(keys(got), keys(want)) {
		t.Fatalf("retained records: %v; want %v", keys(got), keys(want))
	}
}

func visibleModels(t *testing.T, dir string) (map[string]*ObservedModel, Snapshot) {
	t.Helper()
	records := readLog(t, dir)
	snap := Snapshot{Agents: []Agent{{ID: "child-a"}, {ID: "child-b"}}}
	OverlayObserved(&snap, records)
	return logModels(records), snap
}

// rotateLegacyFixture forces two rotations so neither segment can mask a
// mutation of a legacy file. All appended identities already have legacy winners.
func rotateLegacyFixture(t *testing.T, dir string, r ObservedRecord) {
	t.Helper()
	log := NewObservedLog(dir)
	log.maxBytes = 1
	defer log.Close()
	appendLog(t, log, r)
	appendLog(t, log, r)
	appendLog(t, log, r)
	if _, err := os.Stat(filepath.Join(dir, ObservedLogPreviousName)); err != nil {
		t.Fatal("fixture did not rotate", err)
	}
}

func writeFixture(t *testing.T, dir string, records []ObservedRecord) {
	t.Helper()
	for _, r := range records {
		writeLogLegacy(t, dir, r)
	}
}

func TestObservedRetentionRecentEightMembership(t *testing.T) {
	for n := 0; n <= 12; n++ {
		t.Run(fmt.Sprintf("size-%02d", n), func(t *testing.T) {
			records := retentionRecords("", n)
			want := records
			if n > 8 {
				want = append([]ObservedRecord{records[0]}, records[n-8:]...)
			}
			assertRetentionMembers(t, observedKeep(records), want)
		})
	}
	t.Run("ties-use-observation-key-not-file-or-input-order", func(t *testing.T) {
		records := retentionRecords("child-a", 12)
		for i := range records {
			records[i].At = 1000
			if i >= 6 {
				records[i].Source = "claude.assistant"
			}
		}
		// At ties sort claude before pi, then by ID within each source.
		ordered := append(append([]ObservedRecord(nil), records[6:]...), records[:6]...)
		for i, j := 0, len(records)-1; i < j; i, j = i+1, j-1 {
			records[i], records[j] = records[j], records[i]
		}
		want := append([]ObservedRecord{ordered[0]}, ordered[4:]...)
		assertRetentionMembers(t, observedKeep(records), want)
	})
	t.Run("changes-and-agent-independence", func(t *testing.T) {
		lead := retentionRecords("", 20)
		for i := 1; i < 6; i += 2 {
			lead[i].Model = "X"
		}
		child := retentionRecords("child-a", 12)
		short := retentionRecords("child-b", 3)
		// Give the other agents much later clocks; their recent window must
		// not evict any of the lead's records or a short child's records.
		for i := range child {
			child[i].At += 1000000
		}
		all := append(append(append([]ObservedRecord(nil), lead...), child...), short...)
		wantModels := logModels(all)
		want := append(append([]ObservedRecord(nil), lead[:7]...), lead[12:]...)
		want = append(want, child[0])
		want = append(want, child[4:]...)
		want = append(want, short...)
		assertRetentionMembers(t, observedKeep(all), want)
		gotModels := logModels(observedKeep(all))
		if !reflect.DeepEqual(gotModels, wantModels) {
			t.Fatal("retaining early alternating changes changed the fold")
		}
	})
}

func TestObservedRetentionInOrderAppendOracle(t *testing.T) {
	all := append(retentionRecords("", 12), retentionRecords("child-a", 12)...)
	kept := observedKeep(all)
	for i, model := range []string{"Y", "X", "X", "Y"} {
		var next []ObservedRecord
		for _, agent := range []string{"", "child-a"} {
			rate := float64(20 + i)
			next = append(next, ObservedRecord{AgentID: agent, ModelObservation: ModelObservation{
				ID: fmt.Sprintf("next-%d", i), Model: model, Source: "pi.assistant", At: int64((13 + i) * 1000),
				Effort: "high", EffortSource: "message", OutputTps: &rate,
			}})
		}
		all = append(all, next...)
		kept = observedKeep(append(kept, next...))
		models := logModels(kept)
		if !reflect.DeepEqual(models, logModels(all)) {
			t.Fatal("compacted fold differs from the full in-order oracle")
		}
		for _, r := range next {
			if !reflect.DeepEqual(models[r.AgentID].Current, r.ModelObservation) {
				t.Fatalf("Current lost appended metadata for %q", r.AgentID)
			}
		}
	}
}

func TestObservedRotationPreservesLegacyFiles(t *testing.T) {
	dir := t.TempDir()
	records := retentionRecords("", 12)
	writeFixture(t, dir, records)
	evidenceDir := filepath.Join(dir, ObservedDirName)
	protected := map[string][]byte{}
	put := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		protected[path] = data
	}
	marshal := func(r ObservedRecord) []byte {
		t.Helper()
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	put(filepath.Join(evidenceDir, "invalid.json"), []byte("{not-json"))
	for name, mutate := range map[string]func(*ObservedRecord){
		"invalid-agent":      func(r *ObservedRecord) { r.AgentID = "bad/agent" },
		"invalid-time":       func(r *ObservedRecord) { r.At = 0 },
		"invalid-model":      func(r *ObservedRecord) { r.Model = "" },
		"invalid-id":         func(r *ObservedRecord) { r.ID = "" },
		"unsupported-source": func(r *ObservedRecord) { r.Source = "future.assistant" },
		"unsupported-alias":  func(r *ObservedRecord) { r.Source, r.Model = "claude.assistant", "opus" },
	} {
		r := records[2]
		mutate(&r)
		put(filepath.Join(evidenceDir, name+".json"), marshal(r))
	}
	put(filepath.Join(evidenceDir, "keep.txt"), marshal(records[2]))
	nested := filepath.Join(evidenceDir, "nested.json")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	put(filepath.Join(nested, "record.json"), marshal(records[2]))
	// The lexical winner must survive rotation unchanged,
	// otherwise the different-content loser would become visible as X.
	winner := filepath.Join(evidenceDir, "000-winner.json")
	if err := os.Rename(evidencePath(dir, records[1]), winner); err != nil {
		t.Fatal(err)
	}
	protected[winner] = marshal(records[1])
	loser := records[1]
	loser.Model, loser.At = "X", 1500
	put(filepath.Join(evidenceDir, "zzz-loser.json"), marshal(loser))
	target := filepath.Join(dir, "symlink-target.json")
	put(target, marshal(records[2]))
	link := filepath.Join(evidenceDir, "symlink.json")
	linked := false
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		t.Logf("symlinks unavailable on this Windows fixture: %v", err)
	} else {
		linked = true
	}
	wantModels, wantSnap := visibleModels(t, dir)
	var cache ObservedCache
	cache.Load(dir)
	rotateLegacyFixture(t, dir, records[0])
	for path, want := range protected {
		got, err := os.ReadFile(path)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("protected file changed: %s: %v", path, err)
		}
	}
	if info, err := os.Stat(nested); err != nil || !info.IsDir() {
		t.Fatalf("nested directory changed: %v", err)
	}
	if linked {
		if got, err := os.Readlink(link); err != nil || got != target {
			t.Fatalf("symlink changed: %q %v", got, err)
		}
	}
	for i, r := range records {
		if i == 1 { // The duplicate winner was renamed and checked above.
			continue
		}
		raw, err := os.ReadFile(evidencePath(dir, r))
		if err != nil || !reflect.DeepEqual(raw, marshal(r)) {
			t.Fatalf("legacy record changed: %s: %v", r.ID, err)
		}
	}
	gotModels, gotSnap := visibleModels(t, dir)
	if !reflect.DeepEqual(gotModels, wantModels) || !reflect.DeepEqual(gotSnap, wantSnap) || !reflect.DeepEqual(cache.Load(dir).models, wantModels) {
		t.Fatal("protected duplicate loser became visible or legacy rotation changed fold")
	}
	if len(gotModels[""].History) != 1 || gotModels[""].History[0].Model != "Y" {
		t.Fatal("different-content loser was exposed")
	}
}

func TestObservedRotationPreservesUniqueLegacySymlink(t *testing.T) {
	dir := t.TempDir()
	records := retentionRecords("", 12)
	writeFixture(t, dir, records)
	// Even a repeat outside the keep-set stays in the legacy directory.
	link := evidencePath(dir, records[1])
	target := filepath.Join(dir, "outside-target.json")
	if err := os.Rename(link, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable on this Windows fixture: %v", err)
		}
		t.Fatal(err)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	wantModels, wantSnap := visibleModels(t, dir)
	var cache ObservedCache
	cache.Load(dir)
	rotateLegacyFixture(t, dir, records[0])
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Fatalf("unique same-model legacy symlink was removed or changed: %q: %v", got, err)
	}
	if got, err := os.ReadFile(target); err != nil || !reflect.DeepEqual(got, raw) {
		t.Fatalf("symlink target changed: %v", err)
	}
	for _, r := range records[2:4] {
		if _, err := os.Stat(evidencePath(dir, r)); err != nil {
			t.Fatalf("legacy repeat disappeared: %s: %v", r.ID, err)
		}
	}
	if files, err := filepath.Glob(filepath.Join(dir, ObservedDirName, "*.json")); err != nil || len(files) != len(records) {
		t.Fatalf("legacy membership changed: %d records, err=%v", len(files), err)
	}
	gotModels, gotSnap := visibleModels(t, dir)
	if !reflect.DeepEqual(gotModels, wantModels) || !reflect.DeepEqual(gotSnap, wantSnap) || !reflect.DeepEqual(cache.Load(dir).models, wantModels) {
		t.Fatal("legacy symlink rotation changed visible models")
	}
}

func TestObservedRotationPreservesLegacySymlinkChanges(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		t.Run(fmt.Sprintf("duplicate-winner-%t", duplicate), func(t *testing.T) {
			dir := t.TempDir()
			records := retentionRecords("", 20)
			writeFixture(t, dir, records)
			x := records[1]
			x.Model, x.At = "X", 2500
			if !duplicate {
				x.ID = "link-only-x"
			}
			raw, err := json.Marshal(x)
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(dir, "outside-target.json")
			if err := os.WriteFile(target, raw, 0600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, ObservedDirName, "000-link.json")
			if err := os.Symlink(target, link); err != nil {
				if runtime.GOOS != "windows" {
					t.Fatal(err)
				}
				t.Logf("symlinks unavailable on this Windows fixture: %v", err)
				return
			}
			wantModels, wantSnap := visibleModels(t, dir)
			var cache ObservedCache
			cache.Load(dir)
			rotateLegacyFixture(t, dir, records[0])
			gotModels, gotSnap := visibleModels(t, dir)
			if !reflect.DeepEqual(gotModels, wantModels) || !reflect.DeepEqual(gotSnap, wantSnap) || !reflect.DeepEqual(cache.Load(dir).models, wantModels) {
				t.Fatal("protected symlink transition lost its regular return point")
			}
			if len(gotModels[""].History) != 3 || gotModels[""].History[2].At != 3000 {
				t.Fatalf("static Y/X/Y return re-dated: %+v", gotModels[""].History)
			}
			if got, err := os.ReadFile(target); err != nil || !reflect.DeepEqual(got, raw) {
				t.Fatal("symlink target changed", err)
			}
			if got, err := os.Readlink(link); err != nil || got != target {
				t.Fatal("symlink changed", err)
			}
			if _, err := os.Stat(evidencePath(dir, records[2])); err != nil {
				t.Fatal("regular return transition deleted", err)
			}
		})
	}
}
