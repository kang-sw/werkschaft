package werk

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// A Werk lead whose hosted prior was store-truncated (PriorSummary returns the
// carryover-unavailable summary) leads the summarizer's new residual details
// with the note; the next compaction, whose prior is Werk's own checkpoint,
// drops it instead of carrying or duplicating it.
func TestWerkCompactionCarryoverUnavailableNote(t *testing.T) {
	ctx := context.Background()
	dir, root := t.TempDir(), t.TempDir()
	var cp Line
	var priors []*wscompact.LeadSummary
	a, err := New(Config{
		Dir: dir, Root: root, Cwd: root, Session: NewSessionID(), Lead: true, Model: "fixture",
		Authority: AuthorityReadOnly, Endpoint: &scripted{},
		Emit: func(line Line) {
			if line.T == LineCheckpoint {
				cp = line
			}
		},
		PriorSummary: func(context.Context) *wscompact.LeadSummary {
			return wscompact.CarryoverUnavailableSummary()
		},
		SummarizeCompaction: func(_ context.Context, req CompactionSummaryRequest) (CompactionSummaryResult, error) {
			priors = append(priors, req.PriorSummary)
			prose := make([]string, len(wscompact.ProseFields()))
			prose[3] = fmt.Sprintf("work %d", len(priors))
			prose[6] = fmt.Sprintf("residual %d", len(priors))
			return CompactionSummaryResult{Prose: prose}, nil
		},
	})
	must(t, err)
	t.Cleanup(func() { _ = a.Close() })

	residual := func(label string) string {
		t.Helper()
		parsed := wscompact.ParseCheckpointSummary(cp.Text)
		if parsed == nil || len(parsed.Prose) != len(wscompact.ProseFields()) {
			t.Fatalf("%s: checkpoint does not parse:\n%s", label, cp.Text)
		}
		return parsed.Prose[len(parsed.Prose)-1]
	}

	a.append(userItem("turn one"))
	a.append(json.RawMessage(msgItem("reply one")))
	must(t, a.compact(ctx))
	if len(priors) != 1 {
		t.Fatalf("summarizer calls = %d, want 1", len(priors))
	}
	if got, want := residual("truncated prior"), wscompact.CarryoverUnavailableNote+"\n\nresidual 1"; got != want {
		t.Fatalf("residual details = %q, want %q\n%s", got, want, cp.Text)
	}
	if n := strings.Count(cp.Text, wscompact.CarryoverUnavailableNote); n != 1 {
		t.Fatalf("note appears %d times:\n%s", n, cp.Text)
	}
	if cp.CompactionSummary == nil || !strings.HasPrefix(cp.CompactionSummary.ResidualDetails, wscompact.CarryoverUnavailableNote) {
		t.Fatalf("structured summary lacks the leading note: %+v", cp.CompactionSummary)
	}

	a.append(userItem("turn two"))
	must(t, a.compact(ctx))
	if len(priors) != 2 {
		t.Fatalf("summarizer calls = %d, want 2", len(priors))
	}
	if wscompact.HasCarryoverUnavailableNote(priors[1]) {
		t.Fatalf("second summarizer prior still carries the note: %+v", priors[1])
	}
	if got := residual("whole prior"); got != "residual 2" {
		t.Fatalf("residual details = %q, want %q\n%s", got, "residual 2", cp.Text)
	}
	if strings.Contains(cp.Text, wscompact.CarryoverUnavailableNote) {
		t.Fatalf("note persisted into the next checkpoint:\n%s", cp.Text)
	}
}
