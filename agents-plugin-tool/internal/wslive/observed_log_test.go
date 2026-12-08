package wslive

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func logRecord(agent string, n int, model string) ObservedRecord {
	return ObservedRecord{AgentID: agent, ModelObservation: ModelObservation{
		ID: fmt.Sprintf("%s-%03d", agent, n), Model: model, Source: "claude.assistant", At: int64(n + 1),
	}}
}

func appendLog(t *testing.T, l *ObservedLog, records ...ObservedRecord) {
	t.Helper()
	if err := l.Append(records); err != nil {
		t.Fatal(err)
	}
}

func readLog(t *testing.T, dir string) []ObservedRecord {
	t.Helper()
	records, complete, err := ReadObservedFold(dir)
	if err != nil || !complete {
		t.Fatalf("fold complete=%t err=%v", complete, err)
	}
	return records
}

func logModels(records []ObservedRecord) map[string]*ObservedModel {
	st := NewState("")
	st.SeedObserved(records)
	return st.observed
}

// Legacy fixtures represent a downgraded binary; production never writes this layout.
func writeLogLegacy(t *testing.T, dir string, r ObservedRecord) {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(observationKey(r)))
	path := filepath.Join(dir, ObservedDirName, hex.EncodeToString(sum[:])+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func logSiteCount(file, op string) int64 {
	var n int64
	for site, count := range wsstate.FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:wslive/"+file+":") && strings.HasSuffix(site, ":"+op) {
			n += count
		}
	}
	return n
}

func TestObservedLogRoundTripAndFraming(t *testing.T) {
	dir := t.TempDir()
	records := []ObservedRecord{logRecord("", 1, "model-a"), logRecord("", 2, "model-b"), logRecord("child", 3, "model-c")}
	records = append(records, records[0])
	invalid := logRecord("bad id", 4, "bad")
	records = append(records, invalid)
	before := wsstate.FileIOCounters()["file_io_total"]
	l := NewObservedLog(dir)
	if got := wsstate.FileIOCounters()["file_io_total"]; got != before {
		t.Fatalf("constructor I/O=%d", got-before)
	}
	if err := (*ObservedLog)(nil).Append(records); err != nil {
		t.Fatal(err)
	}
	if err := (*ObservedLog)(nil).Close(); err != nil {
		t.Fatal(err)
	}
	appendLog(t, l)
	if _, err := os.Stat(ObservedLogPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("empty append created file: %v", err)
	}
	writes := logSiteCount("observed_log.go", "write")
	appendLog(t, l, records...)
	if got := logSiteCount("observed_log.go", "write") - writes; got != 1 {
		t.Fatalf("writes=%d", got)
	}
	raw, err := os.ReadFile(ObservedLogPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	want, err := frameObserved(records)
	if err != nil || !bytes.Equal(raw, want) {
		t.Fatalf("framing=%q err=%v", raw, err)
	}
	if got := bytes.Count(raw, []byte{'\n'}); got != 2*len(records) {
		t.Fatalf("newlines=%d", got)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	got := readLog(t, dir)
	st := NewState("")
	st.SeedObserved(records)
	expected := make([]ObservedRecord, 0, len(st.observations))
	for _, r := range st.observations {
		expected = append(expected, r)
	}
	if !reflect.DeepEqual(logModels(got), st.observed) || len(got) != len(expected) {
		t.Fatalf("round trip=%+v want=%+v", got, expected)
	}
	// A cut through the final record leaves every earlier line readable.
	cut := len(raw) - len(raw)/len(records)/2
	parsed := parseObservedLines(raw[:cut])
	if len(parsed) != len(records)-1 {
		t.Fatalf("torn batch recovered %d records", len(parsed))
	}
}

func TestObservedLogTornAndOversizedLines(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, observedLogPreviousName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	good := logRecord("", 1, "good")
	line, _ := frameObserved([]ObservedRecord{good})
	raw := append([]byte("garbage\n"+strings.Repeat("x", observedLineCap+1)+"\n"), line...)
	raw = append(raw, []byte("\n{\"id\":\"cut")...)
	if err := os.WriteFile(ObservedLogPath(dir), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if got := readLog(t, dir); len(got) != 1 || got[0] != good {
		t.Fatalf("torn read=%+v", got)
	}
	l := NewObservedLog(dir)
	defer l.Close()
	next := logRecord("", 2, "next")
	appendLog(t, l, next)
	huge := logRecord("", 3, strings.Repeat("z", observedLineCap))
	writes := logSiteCount("observed_log.go", "write")
	appendLog(t, l, huge)
	if d := logSiteCount("observed_log.go", "write") - writes; d != 0 {
		t.Fatalf("oversized-only writes=%d", d)
	}
	last := logRecord("", 4, "last")
	appendLog(t, l, huge, last)
	got := readLog(t, dir)
	if len(got) != 3 {
		t.Fatalf("recovery=%+v", got)
	}
	if !reflect.DeepEqual(logModels(got), logModels([]ObservedRecord{good, next, last})) {
		t.Fatal("new append not isolated from torn tail")
	}
}

func TestObservedLogMergedSourcePrecedence(t *testing.T) {
	dir := t.TempDir()
	a, b, c := logRecord("child", 1, "legacy"), logRecord("child", 2, "previous"), logRecord("child", 3, "active")
	writeLogLegacy(t, dir, a)
	loseA := a
	loseA.Model = "losing-previous"
	raw, _ := frameObserved([]ObservedRecord{loseA, b})
	if err := os.WriteFile(filepath.Join(dir, observedLogPreviousName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	loseB := b
	loseB.Model = "losing-active"
	if err := WriteObserved(dir, []ObservedRecord{loseA, loseB, c}); err != nil {
		t.Fatal(err)
	}
	got := readLog(t, dir)
	if !reflect.DeepEqual(got, []ObservedRecord{a, b, c}) {
		t.Fatalf("precedence=%+v", got)
	}
	// Corrupt legacy and segment sources yield partial display evidence, nil error.
	if err := os.RemoveAll(filepath.Join(dir, ObservedDirName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ObservedDirName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	got, complete, err := ReadObservedFold(dir)
	if complete || err != nil || len(got) != 3 {
		t.Fatalf("listing failure: records=%+v complete=%t err=%v", got, complete, err)
	}
	if err := os.Remove(filepath.Join(dir, observedLogPreviousName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, observedLogPreviousName), 0700); err != nil {
		t.Fatal(err)
	}
	got, complete, err = ReadObservedFold(dir)
	if complete || err != nil || len(got) != 3 {
		t.Fatalf("segment failure: records=%+v complete=%t err=%v", got, complete, err)
	}
}

func TestObservedLogCompactionAndLateSuccessor(t *testing.T) {
	dir := t.TempDir()
	var records []ObservedRecord
	for _, agent := range []string{"", "child"} {
		for i := 0; i < 30; i++ {
			model := "model-a"
			if i >= 3 && i < 6 {
				model = "model-b"
			}
			records = append(records, logRecord(agent, i*2, model))
		}
	}
	legacy := logRecord("legacy", 0, "legacy-model")
	writeLogLegacy(t, dir, legacy)
	l := NewObservedLog(dir)
	defer l.Close()
	l.maxBytes = 1 << 20
	appendLog(t, l, records...)
	// Insert different-model evidence between recent repeats. addObserved must
	// persist its successor so compaction preserves the return transition.
	st := NewState("")
	st.SeedObserved(records)
	late := logRecord("", 51, "late-model")
	_, persist := st.addObserved(late)
	if len(persist) != 2 {
		t.Fatalf("late persist=%+v", persist)
	}
	appendLog(t, l, persist...)
	before := readLog(t, dir)
	l.maxBytes = 400
	next := logRecord("child", 61, "model-c")
	appendLog(t, l, next)
	want := append(append([]ObservedRecord(nil), before...), next)
	got := readLog(t, dir)
	if !reflect.DeepEqual(logModels(got), logModels(want)) {
		t.Fatal("rotation changed Current/History")
	}
	raw, err := os.ReadFile(ObservedLogPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	active := parseObservedLines(raw)
	expected := observedKeep(before)
	var nonlegacy []ObservedRecord
	for _, r := range expected {
		if r.AgentID != "legacy" {
			nonlegacy = append(nonlegacy, r)
		}
	}
	nonlegacy = append(nonlegacy, next)
	if !reflect.DeepEqual(active, nonlegacy) {
		t.Fatalf("snapshot=%+v want=%+v", active, nonlegacy)
	}
	if len(raw) <= int(l.maxBytes) {
		t.Fatal("fixture needs snapshot larger than limit")
	}
	if l.bytes >= l.maxBytes {
		t.Fatalf("snapshot counted: bytes=%d", l.bytes)
	}
	rotations := 0
	l.replace = func(src, dst string) error { rotations++; return wsstate.ReplaceFileOnce(src, dst) }
	appendLog(t, l, logRecord("child", 62, "model-c"))
	if rotations != 0 {
		t.Fatalf("snapshot retriggered rotation=%d", rotations)
	}
	// Repeat the rotation: the prior full segment is discarded whole, leaving
	// the compacted active fold and legacy records sufficient for recovery.
	l.maxBytes = 1
	appendLog(t, l, logRecord("child", 63, "model-c"))
	if rotations != 1 {
		t.Fatalf("rotations=%d", rotations)
	}
}

func TestObservedLogIdentityAndBurstAccounting(t *testing.T) {
	dir := t.TempDir()
	clock := time.Unix(1000, 0)
	l := NewObservedLog(dir)
	defer l.Close()
	l.now = func() time.Time { return clock }
	l.maxBytes = 1 << 20
	ops := []string{"mkdir_all", "open_file", "stat", "write"}
	baseline := map[string]int64{}
	for _, op := range ops {
		baseline[op] = logSiteCount("observed_log.go", op)
	}
	appendLog(t, l, logRecord("", 0, "model"))
	for _, op := range ops {
		if d := logSiteCount("observed_log.go", op) - baseline[op]; d != 1 {
			t.Fatalf("first %s=%d", op, d)
		}
		baseline[op] = logSiteCount("observed_log.go", op)
	}
	for i := 1; i <= 100; i++ {
		appendLog(t, l, logRecord("", i, "model"))
	}
	for _, op := range ops {
		want := int64(0)
		if op == "write" {
			want = 100
		}
		if d := logSiteCount("observed_log.go", op) - baseline[op]; d != want {
			t.Fatalf("warm %s=%d want=%d", op, d, want)
		}
	}
	stat, open := logSiteCount("observed_log.go", "stat"), logSiteCount("observed_log.go", "open")
	clock = clock.Add(observedLogStaleCheck)
	appendLog(t, l, logRecord("", 101, "model"))
	if d := logSiteCount("observed_log.go", "stat") - stat; d != 1 {
		t.Fatalf("due stats=%d", d)
	}
	if d := logSiteCount("observed_log.go", "open") - open; d != 0 {
		t.Fatalf("due opens=%d", d)
	}
	stat = logSiteCount("observed_log.go", "stat")
	clock = clock.Add(-time.Second)
	appendLog(t, l, logRecord("", 102, "model"))
	if d := logSiteCount("observed_log.go", "stat") - stat; d != 1 {
		t.Fatalf("backward clock stats=%d", d)
	}
	reads, lists := logSiteCount("observed_sources.go", "read_file"), logSiteCount("observed_sources.go", "read_dir")
	got := readLog(t, dir)
	if len(got) != 103 {
		t.Fatalf("records=%d", len(got))
	}
	if d := logSiteCount("observed_sources.go", "read_file") - reads; d != 2 {
		t.Fatalf("segment reads=%d", d)
	}
	if d := logSiteCount("observed_sources.go", "read_dir") - lists; d != 0 {
		t.Fatalf("jsonl-only listings=%d", d)
	}
	t.Log("100 warm appends: 100 write; 0 mkdir_all, open_file, stat; cold fold: 2 read_file, 0 read_dir")
}

// writeLegacyRecords is only for tests of legacy directory reads and metadata.
func writeLegacyRecords(t *testing.T, dir string, records []ObservedRecord) error {
	t.Helper()
	for _, r := range records {
		writeLogLegacy(t, dir, r)
	}
	return nil
}

func evidencePath(dir string, r ObservedRecord) string {
	sum := sha256.Sum256([]byte(observationKey(r)))
	return filepath.Join(dir, ObservedDirName, hex.EncodeToString(sum[:])+".json")
}
