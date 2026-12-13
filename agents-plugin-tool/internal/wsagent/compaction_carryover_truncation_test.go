package wsagent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
)

// carryoverProse builds a summary whose current-work field is at least size
// bytes and quotes opening framing tags and field headings at line start.
func carryoverProse(tag string, size int) []string {
	prose := make([]string, len(wscompact.ProseFields()))
	var b strings.Builder
	fmt.Fprintf(&b, "%s-HEAD current work begins.\n", tag)
	for n := 0; b.Len() < size; n++ {
		fmt.Fprintf(&b, "%s paragraph %d: decision anchored at internal/x/y.go:%d.\n<worker-summary>\n### Current work\n### Residual details\n", tag, n, n)
	}
	fmt.Fprintf(&b, "%s-TAIL current work ends.", tag)
	prose[1] = tag + " immediate step"
	prose[3] = b.String()
	prose[6] = tag + " residual"
	return prose
}

func appendCompaction(t *testing.T, store *wsauditstore.Store, session, id string, prose []string, meta map[string]any) {
	t.Helper()
	if err := store.Append(context.Background(), wsaudit.Envelope{
		V:       wsaudit.SchemaVersion,
		ID:      id,
		Seq:     1,
		At:      time.Now().UTC(),
		Session: session,
		Harness: BackendClaude,
		Kind:    wsaudit.KindCompaction,
		Out:     wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Prose: prose}),
		Meta:    meta,
	}); err != nil {
		t.Fatal(err)
	}
}

// Under a lowered audit body cap, a small summary carries through Meta, one
// above the meta threshold but within the cap carries through Envelope.Out,
// and one whose checkpoint the store kept as head and tail yields a warning
// and the carryover-unavailable note instead of an empty or partial summary.
// The note is seen once: a later load of a summary carrying it drops it.
func TestCompactionCarryoverDetectsStoreTruncatedCheckpoint(t *testing.T) {
	t.Parallel()
	limits := wsauditstore.DefaultLimits()
	limits.BodyBytes = 128 << 10
	store, err := wsauditstore.Open(wsauditstore.Options{Root: filepath.Join(t.TempDir(), "audit"), SweepInterval: -1, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	r := carryRunner(t, "meta", "out", "capped", "noted")
	logs := &lockedBuffer{}
	r.opts.AuditSink = store
	r.opts.AuditViewer = store
	r.opts.AuditWindow = store
	r.opts.Log = logs

	metaProse := carryoverProse("meta", 2<<10)
	metaEncoded, ok := wscompact.EncodeCompactionSummaryMeta(&wscompact.LeadSummary{Prose: metaProse})
	if !ok {
		t.Fatal("small summary should encode into Meta")
	}
	// Envelope.Out deliberately disagrees, so a Meta hit is distinguishable.
	appendCompaction(t, store, "meta", "meta-1", carryoverProse("wrong", 64), map[string]any{wsaudit.MetaCompactionSummary: metaEncoded})

	outProse := carryoverProse("out", 72<<10)
	if _, ok := wscompact.EncodeCompactionSummaryMeta(&wscompact.LeadSummary{Prose: outProse}); ok {
		t.Fatal("out summary should exceed the meta threshold")
	}
	appendCompaction(t, store, "out", "out-1", outProse, map[string]any{"trigger": "manual"})

	cappedProse := carryoverProse("capped", 320<<10)
	appendCompaction(t, store, "capped", "capped-1", cappedProse, map[string]any{"trigger": "manual"})

	notedPrior := &wscompact.LeadSummary{Prose: wscompact.WithCarryoverUnavailableNote(carryoverProse("noted", 64), true)}
	notedEncoded, ok := wscompact.EncodeCompactionSummaryMeta(notedPrior)
	if !ok {
		t.Fatal("noted summary should encode into Meta")
	}
	appendCompaction(t, store, "noted", "noted-1", notedPrior.Prose, map[string]any{wsaudit.MetaCompactionSummary: notedEncoded})
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := r.loadPriorCompactionSummary(context.Background(), "meta"); got == nil || got.Prose[3] != strings.TrimSpace(metaProse[3]) {
		t.Fatalf("meta carry = %+v", got)
	}

	view, err := store.View(context.Background(), "out")
	if err != nil || len(view.Events) != 1 || !view.Events[0].StoredTrunc.IsEmpty() {
		t.Fatalf("out checkpoint should be stored whole: %+v, %v", view.Events, err)
	}
	gotOut := r.loadPriorCompactionSummary(context.Background(), "out")
	if gotOut == nil {
		t.Fatal("out carry = nil")
	}
	for i, want := range outProse {
		if gotOut.Prose[i] != strings.TrimSpace(want) {
			t.Fatalf("out carry field %d differs (got %d bytes, want %d)", i, len(gotOut.Prose[i]), len(want))
		}
	}

	view, err = store.View(context.Background(), "capped")
	if err != nil || len(view.Events) != 1 || view.Events[0].StoredTrunc == nil || view.Events[0].StoredTrunc.Out == nil {
		t.Fatalf("capped checkpoint should be stored head+tail: %+v, %v", view.Events, err)
	}
	gotCapped := r.loadPriorCompactionSummary(context.Background(), "capped")
	if gotCapped == nil || !wscompact.HasCarryoverUnavailableNote(gotCapped) {
		t.Fatalf("capped carry should be the unavailable note: %+v", gotCapped)
	}
	for i, text := range gotCapped.Prose {
		if i != len(gotCapped.Prose)-1 && text != "" {
			t.Fatalf("capped carry field %d leaked partial prose: %q", i, text)
		}
	}
	if log := logs.String(); !strings.Contains(log, "warning: compaction carryover unavailable") ||
		!strings.Contains(log, "agent capped:") || !strings.Contains(log, "capped-1") {
		t.Fatalf("capped warning missing session or event id: %q", log)
	}

	cp, _, err := r.CompanionHandoffCarry("capped", "New handoff residual")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cp, "### Residual details\n"+wscompact.CarryoverUnavailableNote+"\n\nNew handoff residual") {
		t.Fatalf("handoff checkpoint lacks the note before the residual:\n%s", cp)
	}
	if strings.Contains(cp, "capped-HEAD") || strings.Contains(cp, "capped-TAIL") {
		t.Fatalf("handoff checkpoint carried partial prose:\n%s", cp)
	}
	parsed := wscompact.ParseCheckpointSummary(cp)
	if parsed == nil || !wscompact.HasCarryoverUnavailableNote(parsed) {
		t.Fatalf("handoff checkpoint note does not parse back: %+v", parsed)
	}

	gotNoted := r.loadPriorCompactionSummary(context.Background(), "noted")
	if gotNoted == nil || wscompact.HasCarryoverUnavailableNote(gotNoted) || gotNoted.Prose[6] != "noted residual" {
		t.Fatalf("a carried note should be dropped on the next load: %+v", gotNoted)
	}
	// One warning per load of the capped session (direct and handoff), none
	// for the Meta, Out, or noted loads.
	if got := strings.Count(logs.String(), "warning:"); got != 2 || strings.Count(logs.String(), "agent capped:") != 2 {
		t.Fatalf("warnings = %d, want 2 for capped only:\n%s", got, logs.String())
	}
}
