package wsdashboard

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
)

func auditViewDaemon(evs ...wsaudit.Envelope) *Daemon {
	fx := &fixtureAudit{}
	fx.set("sess", wsauditstore.View{Events: evs})
	return auditDaemon(fx)
}

// auditRequestEv is a Codex-shaped event: a tool call when call is set, else a
// usage or system event. ctx 0 leaves meta.request without ctx.
func auditRequestEv(seq int, call, id, prev string, ctx int) wsaudit.Envelope {
	kind := wsaudit.KindSystem
	if call != "" {
		kind = wsaudit.KindToolCall
	}
	ev := auditEv(seq, kind, auditBase)
	ev.Harness, ev.CallID = "codex", call
	if id != "" {
		m := map[string]any{"id": id}
		if prev != "" {
			m["prev_id"] = prev
		}
		if ctx != 0 {
			m["ctx"] = ctx
		}
		ev.Meta = map[string]any{wsaudit.MetaRequest: m}
	}
	return ev
}

func checkAuditFields(t *testing.T, got map[string]any, want map[string]any) {
	t.Helper()
	for k, w := range want {
		v, ok := got[k]
		if !ok || fmt.Sprint(v) != fmt.Sprint(w) {
			t.Errorf("%v %s = %v (present %v), want %v", got["id"], k, v, ok, w)
		}
	}
}

func TestAuditBytesArePreTruncationAndRangesStored(t *testing.T) {
	body := strings.Repeat("x", auditBodyMax+10)
	// Only an unmapped kind carries a raw body.
	ev := auditEv(1, wsaudit.KindOther, auditBase)
	ev.In, ev.Out, ev.Raw = "in", body, "raw"
	ev.StoredTrunc = &wsaudit.StoredTrunc{
		In:  &wsaudit.BodyTrunc{OriginalBytes: 500},
		Out: &wsaudit.BodyTrunc{OriginalBytes: len(body) + 1000},
		Raw: &wsaudit.BodyTrunc{OriginalBytes: 700},
	}
	d := auditViewDaemon(ev)
	p := auditJSON[pageOut](t, d, "/s/sess/audit/events", 200)
	checkAuditFields(t, p.Events[0], map[string]any{"in_bytes": 500, "out_bytes": float64(len(body) + 1000)})
	env := auditJSON[auditEnvelopeExtra](t, d, "/s/sess/audit/event/e1", 200)
	if env.InBytes != 500 || env.OutBytes != len(body)+1000 || env.RawBytes != 700 || !env.Truncated || env.Range["out"].Total != len(body) {
		t.Fatalf("envelope extra = %+v", env)
	}
	r := auditJSON[rangeOut](t, d, fmt.Sprintf("/s/sess/audit/event/e1?part=out&offset=%d", auditBodyMax), 200)
	if r.Total != len(body) || !r.End {
		t.Fatalf("range total = %d end = %v", r.Total, r.End)
	}
}

func TestAuditSummaryCaptureCounts(t *testing.T) {
	with := func(seq int, meta map[string]any) wsaudit.Envelope {
		ev := auditEv(seq, wsaudit.KindToolResult, auditBase)
		ev.Meta = meta
		return ev
	}
	d := auditViewDaemon(
		with(1, map[string]any{wsaudit.MetaOrigInBytes: int64(0), wsaudit.MetaOrigOutBytes: float64(900), wsaudit.MetaImageCount: 2, wsaudit.MetaImageBytes: int64(64)}),
		with(2, map[string]any{wsaudit.MetaImageCount: int64(1)}),
		with(3, nil),
		with(4, map[string]any{wsaudit.MetaOrigInBytes: -1, wsaudit.MetaImageCount: 0, wsaudit.MetaImageBytes: "9"}),
	)
	p := auditJSON[pageOut](t, d, "/s/sess/audit/events", 200)
	checkAuditFields(t, p.Events[0], map[string]any{"orig_in_bytes": 0, "orig_out_bytes": 900, "image_count": 2, "image_bytes": 64})
	checkAuditFields(t, p.Events[1], map[string]any{"image_count": 1})
	for i, absent := range [][]string{
		1: {"orig_in_bytes", "orig_out_bytes", "image_bytes"},
		2: {"orig_in_bytes", "orig_out_bytes", "image_count", "image_bytes"},
		3: {"orig_in_bytes", "orig_out_bytes", "image_count", "image_bytes"},
	} {
		for _, k := range absent {
			if v, ok := p.Events[i][k]; ok {
				t.Errorf("event %d carries %s = %v", i+1, k, v)
			}
		}
	}
}

func TestAuditCodexProvisionalRequestCtx(t *testing.T) {
	d := auditViewDaemon(
		// r1: two parallel calls, then its usage.
		auditRequestEv(1, "a", "r1", "", 0),
		auditRequestEv(2, "b", "r1", "", 0),
		auditRequestEv(3, "", "r1", "", 100),
		// r2: its provisional call precedes the usage that is r1's ctx_after.
		auditRequestEv(4, "c", "r2", "r1", 0),
		auditRequestEv(5, "", "r2", "r1", 200),
		// r3 never reports usage.
		auditRequestEv(6, "d", "r3", "r2", 0),
		// A call captured before meta.request existed.
		auditRequestEv(7, "e", "", "", 0),
		// The successor's usage need not repeat prev_id.
		auditRequestEv(8, "f", "r5", "", 300),
		auditRequestEv(9, "g", "r6", "r5", 0),
		auditRequestEv(10, "", "r6", "", 400),
	)
	p := auditJSON[pageOut](t, d, "/s/sess/audit/events", 200)
	for i, want := range map[int][2]any{
		0: {100, 200}, 1: {100, 200}, 3: {200, "<nil>"}, 5: {"<nil>", "<nil>"},
		6: {"<nil>", "<nil>"}, 7: {300, 400}, 8: {400, "<nil>"},
	} {
		checkAuditFields(t, p.Events[i], map[string]any{"ctx_before": want[0], "ctx_after": want[1]})
	}
}

// Each event is its own archive, so the pages' usage events come from context
// lookups: a cold scan first, then past the call index or cached metadata.
func TestAuditCodexRequestCtxAcrossArchivedSegments(t *testing.T) {
	archives := [][]wsaudit.Envelope{
		{auditRequestEv(1, "a", "r1", "r0", 0)},
		{auditRequestEv(2, "", "r1", "r0", 100)},
		{auditRequestEv(3, "b", "r2", "r1", 0)},
		{auditRequestEv(4, "", "r2", "r1", 200)},
	}
	d := auditDaemon(auditSegmentStore(t, archives))
	for range 2 {
		p := auditJSON[pageOut](t, d, "/s/sess/audit/events?include_archived=1&n=1&before=e2", 200)
		sameIDs(t, "page", p.ids(), []string{"e1"})
		checkAuditFields(t, p.Events[0], map[string]any{"ctx_before": 100, "ctx_after": 200})
	}
}
