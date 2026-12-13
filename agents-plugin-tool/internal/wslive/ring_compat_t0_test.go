package wslive

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// These are the persisted JSON field sets at 4728c4e33c (ring.go,
// toolsummary.go, snapshot.go). CopyRingUnion decodes and re-encodes fixed
// structs, so per-call entries must not introduce fields older writers lose.
func TestRingPerCallT0FieldSet(t *testing.T) {
	for _, tc := range []struct {
		value  any
		fields string
	}{
		{RingEntry{}, "permission_denial kind origin cause source caption wakeTurn text truncated done failed durationMs added_tokens reason summaryHistory tools direction peer title historyKey bodyBytes trigger compactFailed compaction_bytes card ui notice command"},
		{ToolSummary{}, "calls failed durationMs tools otherCalls batches batchesOmitted usage inBytes outBytes"},
		{ToolBatch{}, "names tools calls failed durationMs usage inBytes outBytes callArgs"},
		{ToolCallArgs{}, "parentId name argsPreview id failed inBytes outBytes"},
		{TokenUsage{}, "input output cacheRead cacheWrite"},
	} {
		typ := reflect.TypeOf(tc.value)
		t.Run(typ.Name(), func(t *testing.T) {
			var got []string
			for i := 0; i < typ.NumField(); i++ {
				f := typ.Field(i)
				if f.PkgPath != "" {
					continue
				}
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if name == "-" {
					continue
				}
				if name == "" {
					name = f.Name
				}
				got = append(got, name)
			}
			want := strings.Fields(tc.fields)
			sort.Strings(got)
			sort.Strings(want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("persisted JSON field set changed: got=%v want base=%v", got, want)
			}
		})
	}
}

func TestRingPerCallT0CopyDivergentUnion(t *testing.T) {
	usage := &TokenUsage{Input: 123, Output: 456, CacheRead: 789, CacheWrite: 12}
	single := func(id string) RingEntry {
		return RingEntry{Kind: RingTools, Tools: &ToolSummary{
			Calls: 1, Failed: 1, DurationMs: 234, Tools: []ToolTally{{Name: "ws/fs.read", Calls: 1}}, Usage: usage, InBytes: 45, OutBytes: 67,
			Batches: []ToolBatch{{Names: []string{"ws/fs.read"}, Tools: []ToolTally{{Name: "ws/fs.read", Calls: 1}}, Calls: 1, Failed: 1, DurationMs: 234, Usage: usage, InBytes: 45, OutBytes: 67,
				CallArgs: []ToolCallArgs{{Name: "ws/fs.read", ID: id, ParentID: "outer-call", ArgsPreview: "path <test> & source", Failed: true, InBytes: 45, OutBytes: 67}},
			}},
		}}
	}
	entries := []RingEntry{
		{Kind: RingUser, Text: "shared prefix"},
		single("do-9-1"),
		{Kind: RingTools, Tools: &ToolSummary{Usage: usage, Batches: []ToolBatch{{Names: []string{"Read"}, Usage: usage}}}},
		single("harness-call"),
		{Kind: RingTools, Tools: &ToolSummary{Calls: 9, Failed: 2, DurationMs: 3456, OtherCalls: 1, BatchesOmitted: 2, Usage: usage, InBytes: 700, OutBytes: 900, Tools: []ToolTally{{Name: "Read", Calls: 8}}, Batches: []ToolBatch{
			{Names: []string{"Read", "Bash"}, Tools: []ToolTally{{Name: "Read", Calls: 2}, {Name: "Bash", Calls: 1}}, Calls: 3, Failed: 1, DurationMs: 1200, Usage: usage, InBytes: 300, OutBytes: 400, CallArgs: []ToolCallArgs{{Name: "Read", ID: "old-read", ArgsPreview: "old.go", InBytes: 100, OutBytes: 200}, {Name: "Bash", Failed: true, ArgsPreview: "go test"}}},
			{Names: []string{"Read"}, Calls: 4, Failed: 1, DurationMs: 2200},
		}}},
	}
	archive, live, dest := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "union")
	expected := make(map[string]RingEntry)
	originalJSON := make(map[string][]byte)
	write := func(dir string, indices []int) {
		t.Helper()
		for _, i := range indices {
			name := fmt.Sprintf("20261213T0000%02d.123456789Z-ab.json", i)
			raw, err := json.Marshal(entries[i])
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
				t.Fatal(err)
			}
			expected[name] = entries[i]
			originalJSON[name] = raw
		}
	}
	// Neither directory is a superset: this must exercise the decoding/encoding
	// union path, not either os.CopyFS fast path.
	write(archive, []int{0, 1, 2})
	write(live, []int{0, 3, 4})
	if err := CopyRingUnion(dest, archive, live); err != nil {
		t.Fatal(err)
	}
	records, err := ReadRing(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != len(expected) {
		t.Fatalf("union records=%d want=%d", len(records), len(expected))
	}
	for _, rec := range records {
		want, ok := expected[rec.Name]
		if !ok {
			t.Fatalf("unexpected record %s", rec.Name)
		}
		if !reflect.DeepEqual(rec.RingEntry, want) {
			t.Errorf("record %s dropped fields:\n got=%#v\nwant=%#v", rec.Name, rec.RingEntry, want)
		}
		marshaled, err := json.Marshal(rec.RingEntry)
		if err != nil {
			t.Fatal(err)
		}
		var before, after any
		if err := json.Unmarshal(originalJSON[rec.Name], &before); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(marshaled, &after); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, after) {
			t.Errorf("record %s JSON changed:\n got=%s\nwant=%s", rec.Name, marshaled, originalJSON[rec.Name])
		}
		delete(expected, rec.Name)
	}
	if len(expected) != 0 {
		t.Fatalf("lost union records: %v", expected)
	}
}
