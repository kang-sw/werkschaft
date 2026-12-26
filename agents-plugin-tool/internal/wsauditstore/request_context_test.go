package wsauditstore

import (
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// withRequest stamps meta.request; ctx 0 leaves it out, as on a Codex tool
// call, whose ctx arrives on the request's later usage event.
func withRequest(seg int, id, call, request, prev string, ctx int) scanEvent {
	kind := wsaudit.KindSystem
	if call != "" {
		kind = wsaudit.KindToolCall
	}
	return scanEvent{seg: seg, id: id, kind: kind, edit: func(e *wsaudit.Envelope) {
		m := map[string]any{"id": request, "prev_id": prev}
		if ctx != 0 {
			m["ctx"] = ctx
		}
		e.CallID, e.Meta = call, map[string]any{wsaudit.MetaRequest: m}
	}}
}

// The usage events of a selected call's own request and of the next one are in
// context although they live in other segments than the call: through a scan,
// through cached metadata, and past the call index, archived or in RAW.
func TestPageContextCollectsRequestUsageAcrossSegments(t *testing.T) {
	for _, layout := range []struct {
		name string
		segs [4]int // call, own usage, next call, next usage
	}{
		{"archived", [4]int{1, 2, 3, 4}},
		{"usage in RAW", [4]int{2, 3, 4, 5}},
	} {
		for _, mode := range []struct {
			name   string
			mutate func(*Options)
		}{{"cached metadata", nil}, {"call index", indexOnly}} {
			t.Run(layout.name+"/"+mode.name, func(t *testing.T) {
				s := scanStore(t, 4, mode.mutate,
					withRequest(layout.segs[0], "call", "deep", "r1", "r0", 0),
					withRequest(layout.segs[1], "usage1", "", "r1", "r0", 100),
					withRequest(layout.segs[2], "call2", "next", "r2", "r1", 0),
					withRequest(layout.segs[3], "usage2", "", "r2", "r1", 200))
				check := func(p EventPage) {
					t.Helper()
					if got := windowIDs(p.Events); !reflect.DeepEqual(got, []string{"call"}) {
						t.Fatalf("events=%v", got)
					}
					// Context is unordered; summaries sort it by Seq.
					got := windowIDs(p.Context)
					slices.Sort(got)
					if want := []string{"call", "call2", "usage1", "usage2"}; !reflect.DeepEqual(got, want) {
						t.Fatalf("context=%v want %v", got, want)
					}
				}
				// The miss reads, and so caches or indexes, every segment.
				readCounted(t, s, callMiss())
				dropPages(s)
				p, _ := readCounted(t, s, callQuery("deep"))
				check(p)
				// The same answer with cached metadata and as a cursor page.
				p, _ = readCounted(t, s, callQuery("deep"))
				check(p)
				q := EventReadQuery{IncludeArchived: true, WithContext: true, Before: "s" + string(rune('1'+layout.segs[0])) + "-0", MaxRecords: 1, Scan: ScanWholeHistory}
				p, _ = readCounted(t, s, q)
				check(p)
			})
		}
	}
}

// A segment holding only the selected call's own request ID is not ruled out.
func TestCallIndexHoldsRequestIDs(t *testing.T) {
	s := scanStore(t, 4, indexOnly,
		withRequest(1, "call", "deep", "r1", "", 0),
		withRequest(3, "usage", "", "r1", "", 100))
	readCounted(t, s, callMiss())
	dropPages(s)
	p, got := readCounted(t, s, callQuery("deep"))
	if want := []string{"call", "usage"}; !reflect.DeepEqual(windowIDs(p.Context), want) {
		t.Fatalf("context=%v want %v", windowIDs(p.Context), want)
	}
	if got.ArchivesOpened != 2 {
		t.Fatalf("stats=%+v", got)
	}
}
