package wsauditstore

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func callLookup(id string) EventReadQuery {
	return EventReadQuery{IncludeArchived: true, WithContext: true, CallID: id}
}

// recordSizes maps each stored event to the size the call limit counts.
func recordSizes(t *testing.T, s *Store) map[string]int64 {
	t.Helper()
	sizes := map[string]int64{}
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if err := s.inspectPageSegment(context.Background(), s.sessions["sess"], seg, func(m readMetadata, ref recordRef) (bool, error) {
			if m.T == lineEvent {
				sizes[ref.entry.ID] = int64(ref.entry.size)
			}
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	return sizes
}

func sizeOf(t *testing.T, sizes map[string]int64, ids ...string) int64 {
	t.Helper()
	var n int64
	for _, id := range ids {
		if sizes[id] == 0 {
			t.Fatalf("no record %q", id)
		}
		n += sizes[id]
	}
	return n
}

func TestCallSelectionLimitKeepsTheCall(t *testing.T) {
	for name, mutate := range map[string]func(*Options){
		"captured lines":   nil,
		"reopened":         func(o *Options) { o.lineCaptureBytes = 1 },
		"few lines":        func(o *Options) { o.lineCaptureBytes = 700 },
		"no metadata kept": indexOnly,
	} {
		t.Run(name, func(t *testing.T) {
			s := scanStore(t, 3, mutate, callEvent(1, "call", "deep"), resultEvent(1, "r1", "deep"),
				resultEvent(2, "r2", "deep"), resultEvent(3, "r3", "deep"), resultEvent(3, "r4", "deep"), resultEvent(4, "r5", "deep"))
			sizes := recordSizes(t, s)
			all := []string{"call", "r1", "r2", "r3", "r4", "r5"}
			whole, _ := readCounted(t, s, callLookup("deep"))
			if whole.Truncated || !reflect.DeepEqual(windowIDs(whole.Events), all) {
				t.Fatalf("whole page=%+v", whole)
			}
			for _, tc := range []struct {
				name  string
				limit int64
				ids   []string
			}{
				{"exactly at the limit", sizeOf(t, sizes, all...), all},
				{"one byte over", sizeOf(t, sizes, all...) - 1, []string{"call", "r2", "r3", "r4", "r5"}},
				{"cut in a newer archive", sizeOf(t, sizes, "call", "r4", "r5"), []string{"call", "r4", "r5"}},
				{"cut in RAW", sizeOf(t, sizes, "call", "r5") - 1, []string{"call"}},
				{"call larger than the limit", 1, []string{"call"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					s.opts.callSelectionBytes = tc.limit
					for _, reset := range []func(*Store){scanCold, dropPages} {
						reset(s)
						p, _ := readCounted(t, s, callLookup("deep"))
						cut := len(tc.ids) < len(all)
						if p.Truncated != cut || p.End == cut || p.Incomplete || p.Resume != "" || !reflect.DeepEqual(windowIDs(p.Events), tc.ids) {
							t.Fatalf("events=%v page=%+v", windowIDs(p.Events), p)
						}
						// The kept records are those of the uncut page, and the
						// context still knows every match.
						skipped := len(all) - len(tc.ids)
						for i := range p.Events {
							j := i
							if i > 0 {
								j += skipped
							}
							if !reflect.DeepEqual(p.Events[i], whole.Events[j]) || p.Origins[i] != whole.Origins[j] {
								t.Fatalf("event %d=%+v at %+v", i, p.Events[i], p.Origins[i])
							}
						}
						if !reflect.DeepEqual(p.Context, whole.Context) {
							t.Fatalf("context=%v want %v", windowIDs(p.Context), windowIDs(whole.Context))
						}
					}
				})
			}
		})
	}
}

// The call a lookup reports is the oldest call event of the newest segment that
// has one, so that is the one the limit must spare.
func TestCallSelectionLimitReusedID(t *testing.T) {
	same := []scanEvent{callEvent(2, "first", "deep"), resultEvent(2, "r1", "deep"), callEvent(2, "second", "deep"), resultEvent(2, "r2", "deep"), resultEvent(3, "r3", "deep")}
	for _, tc := range []struct {
		name   string
		events []scanEvent
		keep   []string // sets the limit
		ids    []string
	}{
		{"same segment", same, []string{"first", "r2", "r3"}, []string{"first", "r2", "r3"}},
		{"same segment, call only", same, []string{"first"}, []string{"first"}},
		{"older segment", append([]scanEvent{callEvent(1, "older", "deep")}, same...), []string{"first", "r3"}, []string{"first", "r3"}},
		{"older result in the call's segment", append([]scanEvent{resultEvent(2, "r0", "deep")}, same...), []string{"first", "r2", "r3"}, []string{"first", "r2", "r3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := scanStore(t, 2, nil, tc.events...)
			s.opts.callSelectionBytes = sizeOf(t, recordSizes(t, s), tc.keep...)
			scanCold(s)
			p, _ := readCounted(t, s, callLookup("deep"))
			if !p.Truncated || p.Incomplete || !reflect.DeepEqual(windowIDs(p.Events), tc.ids) {
				t.Fatalf("events=%v page=%+v", windowIDs(p.Events), p)
			}
		})
	}
}

// Small older matches would fit into the room that a dropped large one leaves.
func TestCallSelectionLimitLeavesNoHole(t *testing.T) {
	for name, seg := range map[string]int{"newer part archived": 3, "newer part in RAW": 4} {
		t.Run(name, func(t *testing.T) {
			big := resultEvent(seg, "big", "deep")
			big.edit = func(e *wsaudit.Envelope) { e.CallID, e.Out = "deep", strings.Repeat("x", 4096) }
			s := scanStore(t, 3, nil, resultEvent(1, "r0", "deep"), callEvent(1, "call", "deep"), callEvent(1, "again", "deep"), resultEvent(1, "r1", "deep"),
				resultEvent(2, "r2", "deep"), big, resultEvent(seg, "r3", "deep"))
			s.opts.callSelectionBytes = sizeOf(t, recordSizes(t, s), "r0", "call", "again", "r1", "r2", "r3")
			for _, reset := range []func(*Store){scanCold, dropPages} {
				reset(s)
				p, _ := readCounted(t, s, callLookup("deep"))
				if !p.Truncated || p.End || p.Incomplete || !reflect.DeepEqual(windowIDs(p.Events), []string{"call", "r3"}) {
					t.Fatalf("events=%v truncated=%t end=%t incomplete=%t", windowIDs(p.Events), p.Truncated, p.End, p.Incomplete)
				}
			}
		})
	}
}

func TestCallSelectionLimitRawOnly(t *testing.T) {
	s := scanStore(t, 1, nil, callEvent(1, "archived", "old"), callEvent(2, "call", "deep"),
		resultEvent(2, "r1", "deep"), resultEvent(2, "r2", "deep"), resultEvent(2, "o1", "old"), resultEvent(2, "o2", "old"))
	sizes := recordSizes(t, s)
	for _, unloaded := range []bool{false, true} {
		if unloaded {
			windowUnload(t, s)
		}
		for _, tc := range []struct {
			call  string
			limit int64
			ids   []string
		}{
			{"deep", sizeOf(t, sizes, "call", "r2"), []string{"call", "r2"}},
			{"deep", 1, []string{"call"}},
			// Without archives the call is unknown, and nothing is spared.
			{"old", sizeOf(t, sizes, "o2"), []string{"o2"}},
			{"old", 1, nil},
		} {
			scanCold(s)
			s.opts.callSelectionBytes = tc.limit
			q := callLookup(tc.call)
			q.IncludeArchived = false
			p, got := readCounted(t, s, q)
			if !p.Truncated || p.Incomplete || got.ArchivesOpened != 0 || fmt.Sprint(windowIDs(p.Events)) != fmt.Sprint(tc.ids) {
				t.Fatalf("unloaded=%t call=%s events=%v page=%+v", unloaded, tc.call, windowIDs(p.Events), p)
			}
		}
	}
}

// A full selection neither ends the scan nor lifts the scan budget, and the
// repeated lookup still arrives at the call.
func TestCallSelectionLimitUnderScanBudget(t *testing.T) {
	s := scanStore(t, 4, scanLimit(2), callEvent(1, "call", "deep"), resultEvent(4, "r1", "deep"), resultEvent(5, "r2", "deep"))
	s.opts.callSelectionBytes = 1
	scanCold(s)
	p, _ := readCounted(t, s, callLookup("deep"))
	if !p.Incomplete || !p.Truncated || p.End || p.Resume != "s3-0" || len(p.Events) != 0 {
		t.Fatalf("page=%+v", p)
	}
	for range 2 {
		p, _ = readCounted(t, s, callLookup("deep"))
		if p.Incomplete || !p.Truncated || !reflect.DeepEqual(windowIDs(p.Events), []string{"call"}) {
			t.Fatalf("page=%+v", p)
		}
	}
	// The cut depends on the query and the fence alone, so the page is cached.
	if again, got := readCounted(t, s, callLookup("deep")); got.Attempts != 0 || !reflect.DeepEqual(again, p) {
		t.Fatalf("page=%+v stats=%+v", again, got)
	}
}

func TestCallSelectionLimitAppliesToCallLookupsOnly(t *testing.T) {
	s := scanStore(t, 2, nil, callEvent(1, "call", "deep"), resultEvent(2, "r1", "deep"), resultEvent(3, "r2", "deep"))
	s.opts.callSelectionBytes = 1
	for name, q := range map[string]EventReadQuery{
		"whole history": callQuery("deep"),
		"max records":   {IncludeArchived: true, CallID: "deep", MaxRecords: 10},
		"max bytes":     {IncludeArchived: true, CallID: "deep", MaxBytes: 1 << 20},
		"kinds":         {IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindToolCall, wsaudit.KindToolResult}},
	} {
		if p, _ := readCounted(t, s, q); p.Truncated || !reflect.DeepEqual(windowIDs(p.Events), []string{"call", "r1", "r2"}) {
			t.Errorf("%s: page=%+v", name, p)
		}
	}
}

func TestCallSelectionAccounting(t *testing.T) {
	rd := &segmentReader{refs: 1}
	q := recordSelection{callID: "c", callBytes: 10}
	add := func(id string, kind wsaudit.Kind, line string) {
		q.add(recordRef{reader: rd, entry: eventIndex{ID: id, CallID: "c", Kind: kind, size: len(line)}})
		q.keepLine([]byte(line), 8)
	}
	check := func(step string, bytes, kept int64, ids ...string) {
		t.Helper()
		var got []string
		var size, held int64
		for _, r := range q.list() {
			got = append(got, r.entry.ID)
			size += int64(r.entry.size)
			held += int64(len(r.line))
		}
		if q.bytes != bytes || q.kept != kept || size != bytes || held != kept || rd.refs != 1+len(ids) || !reflect.DeepEqual(got, ids) {
			t.Fatalf("%s: ids=%v bytes=%d kept=%d readers=%d", step, got, q.bytes, q.kept, rd.refs)
		}
	}
	add("call", wsaudit.KindToolCall, "1234")
	add("r1", wsaudit.KindToolResult, "1234")
	check("below", 8, 8, "call", "r1")
	add("r2", wsaudit.KindToolResult, "1234")
	check("r1 goes with its line", 8, 8, "call", "r2")
	if !q.cut || q.truncated {
		t.Fatalf("cut=%t truncated=%t", q.cut, q.truncated)
	}
	add("r3", wsaudit.KindToolResult, "12345")
	check("the parked call gives up its line for room", 9, 5, "call", "r3")
	add("r4", wsaudit.KindToolResult, "1234567")
	check("a match that does not fit beside the call", 4, 0, "call")
	q.clear()
	if rd.refs != 1 || q.call != nil || q.bytes != 0 || q.kept != 0 {
		t.Fatalf("after clear: readers=%d selection=%+v", rd.refs, q)
	}
}
