package wsagent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
)

// slowAuditWindow answers a full-window read like a read that takes slowRead:
// a context whose deadline would expire first gets DeadlineExceeded, without
// waiting in real time. A cancelled context fails the read.
type slowAuditWindow struct {
	window   wsauditstore.CompactionWindow
	slowRead time.Duration
	limits   []wsauditstore.WindowReadLimits
}

func (w *slowAuditWindow) CurrentWindow(ctx context.Context, _ string, lim wsauditstore.WindowReadLimits) (wsauditstore.CompactionWindow, error) {
	w.limits = append(w.limits, lim)
	if err := ctx.Err(); err != nil {
		return wsauditstore.CompactionWindow{}, err
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < w.slowRead {
		return wsauditstore.CompactionWindow{}, context.DeadlineExceeded
	}
	return w.window, nil
}

func (*slowAuditWindow) LatestCompaction(context.Context, string) (wsaudit.Envelope, bool, error) {
	return wsaudit.Envelope{}, false, nil
}

// Werk's span capture keeps compactionCaptureDrainBudget for the audit-tap
// drain only: a full-window read that outlasts the drain budget still yields
// the whole, non-partial span, bounded by the read's own byte ceiling, and a
// cancelled compaction stops the read (unavailable evidence, no hang).
func TestWerkSummarySpanReadOutlastsDrainBudget(t *testing.T) {
	t.Parallel()
	at := time.Now()
	prior := wsaudit.Envelope{ID: "cut-prev", Seq: 1, Kind: wsaudit.KindCompaction, At: at, Out: "prior cut output"}
	big := strings.Repeat("w", 64<<10) + "WERK-WINDOW-END"
	fixture := &slowAuditWindow{
		slowRead: 3 * compactionCaptureDrainBudget,
		window: wsauditstore.CompactionWindow{Available: true, Compaction: &prior, Events: []wsaudit.Envelope{
			{ID: "e2", Seq: 2, Kind: wsaudit.KindAssistantText, At: at.Add(time.Second), Out: "werk assistant body"},
			{ID: "e3", Seq: 3, Kind: wsaudit.KindToolResult, At: at.Add(2 * time.Second), Out: big},
			{ID: "e4", Seq: 4, Kind: wsaudit.KindHook, At: at.Add(3 * time.Second), Out: "hidden hook"},
		}},
	}
	r := NewRunner(Options{AuditWindow: fixture})
	var flushBudget time.Duration
	flush := func(ctx context.Context) error {
		dl, ok := ctx.Deadline()
		if !ok {
			t.Error("the audit-tap drain has no deadline")
		}
		flushBudget = time.Until(dl)
		return nil
	}
	span := r.werkSummarySpan(context.Background(), Record{ReplyID: "werk", WSKey: "secret"}, "", flush)
	if flushBudget <= 0 || flushBudget > compactionCaptureDrainBudget {
		t.Fatalf("drain deadline %v is not bounded by the %v drain budget", flushBudget, compactionCaptureDrainBudget)
	}
	if len(fixture.limits) != 1 {
		t.Fatalf("full-window read limits = %+v", fixture.limits)
	}
	assertRotationAuditLimits(t, fixture.limits[0])
	stream, omitted := span.Render(1)
	if omitted != nil || span.PriorCutID() != "cut-prev" || len(span.Events()) != 2 ||
		!strings.Contains(stream, big) || strings.Contains(stream, "hidden hook") || strings.Contains(stream, `"type":"evidence"`) {
		t.Fatalf("slow read did not yield the whole available span: cut=%q events=%d omitted=%v head=%.200q",
			span.PriorCutID(), len(span.Events()), omitted, stream)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	span = r.werkSummarySpan(ctx, Record{ReplyID: "werk", WSKey: "secret"}, "", nil)
	if stream, _ := span.Render(1); span.HasDelta() || !strings.Contains(stream, `"status":"unavailable"`) {
		t.Fatalf("cancelled compaction still read the window: delta=%v stream=%q", span.HasDelta(), stream)
	}
}
