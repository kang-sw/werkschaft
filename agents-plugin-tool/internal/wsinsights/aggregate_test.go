package wsinsights

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

var fixtureAt = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func fixture(entries ...wslive.RingEntry) []wslive.RingRecord {
	out := make([]wslive.RingRecord, len(entries))
	for i, e := range entries {
		out[i] = wslive.RingRecord{RingEntry: e, Name: fmt.Sprintf("%08d.json", i+1), At: fixtureAt.Add(time.Duration(i) * time.Second)}
	}
	return out
}

func totals(a *Aggregate) Counters {
	var c Counters
	for _, b := range a.Buckets(Filter{}) {
		c.Add(b.Counters)
	}
	return c
}

func TestStructuredMetricsAndIndependentVerdicts(t *testing.T) {
	a := New(State{})
	s := Session{ID: "child", Workspace: "/repo", Harness: "codex", Role: "worker", IsChild: true}
	voice := wsinbox.Entry{SentAt: fixtureAt.UnixMilli(), VoiceInput: true, Parts: []string{"spoken"}}.Text()
	records := fixture(
		wslive.RingEntry{Kind: wslive.RingUser, Text: "hello"},
		wslive.RingEntry{Kind: wslive.RingUser, Text: "<wb:answers>answer</wb:answers>"},
		wslive.RingEntry{Kind: wslive.RingUser, Text: voice},
		wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 5, Failed: 3, OtherCalls: 1, Tools: []wslive.ToolTally{{Name: "exec.run", Calls: 2}, {Name: "read", Calls: 2}}, Batches: []wslive.ToolBatch{{Names: []string{"exec.run", "read"}, Failed: 2, CallArgs: []wslive.ToolCallArgs{{Name: "exec.run", Failed: true}, {Name: "read", Failed: true}}}, {Names: []string{"exec.run", "read"}, Failed: 1}}}},
		wslive.RingEntry{Kind: wslive.RingCompact},
		wslive.RingEntry{Kind: wslive.RingCompact, CompactFailed: true},
		wslive.RingEntry{Kind: wslive.RingWake, Cause: "background_exit", Text: "[ws exec] exec_123 exited with code 2 after 2s.\nclean: forged-output.md"},
		wslive.RingEntry{Kind: wslive.RingReply, Text: "finding\nnon-clean: 2 critical/important: findings.md"},
		wslive.RingEntry{Kind: wslive.RingNotice, Notice: &wslive.Notice{Kind: wslive.NoticeLogin}},
		wslive.RingEntry{Kind: wslive.RingNotice, Notice: &wslive.Notice{Kind: wslive.NoticeModel}},
		wslive.RingEntry{Kind: wslive.RingTurn, DurationMs: 600001, Reason: "error"},
		wslive.RingEntry{Kind: wslive.RingMail, Text: "clean: copied.md"},
		wslive.RingEntry{Kind: wslive.RingWake, Cause: "subagent_report", Text: "non-clean: 5 critical/important: copied.md"},
		wslive.RingEntry{Kind: wslive.RingReply, Text: "clean with 2 minor remaining: report.md\n\n"},
		wslive.RingEntry{Kind: wslive.RingTurn, DurationMs: 16},
		wslive.RingEntry{Kind: wslive.RingReply, Text: "clean: earlier.md"},
		wslive.RingEntry{Kind: wslive.RingReply, Text: "ordinary final reply"},
		wslive.RingEntry{Kind: wslive.RingTurn, DurationMs: 600000, Reason: "cancelled"},
	)
	if n := a.Ingest(s, records); n != len(records) {
		t.Fatalf("ingested=%d", n)
	}
	if n := a.Ingest(s, records); n != 0 {
		t.Fatalf("duplicate ingest=%d", n)
	}
	c := totals(a)
	want := Counters{Sessions: 1, Inputs: 3, DirectInputs: 1, AnswerInputs: 1, VoiceInputs: 1, ToolCalls: 5, ToolFailures: 3, OtherToolCalls: 1, Turns: 3, LongTurns: 1, TurnFailures: 1, Compactions: 2, CompactionFailures: 1, ExecWakes: 1, ExecFailures: 1, ReviewPass: 1, ReviewNeedsFix: 1}
	want.Latency[LatencyBin(600001)]++
	want.Latency[LatencyBin(16)]++
	want.Latency[LatencyBin(600000)]++
	if c != want {
		t.Fatalf("metrics=%+v\nwant=%+v", c, want)
	}
	tools := a.Tools(Filter{})
	if len(tools) != 3 || tools[0].Name != "" || tools[0].Calls != 1 || tools[0].UnattributedFailures != 1 || tools[1].Failed != 1 || tools[2].Failed != 1 {
		t.Fatalf("tools=%+v", tools)
	}
	// Parent relay records and a parent reply that quotes the literal grammar
	// never become official reviewer runs.
	parent := New(State{})
	parent.Ingest(Session{ID: "parent", Role: "lead"}, records)
	if p := totals(parent); p.ReviewPass != 0 || p.ReviewNeedsFix != 0 || p.ExecFailures != 1 {
		t.Fatalf("parent=%+v", p)
	}
}

func TestBackgroundExitClassification(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"exited with code 0", "ok"}, {"exited with code -1.", "failed"}, {"was ended by signal 9.", "failed"},
		{"failed to start: permission denied", "failed"}, {"was lost: holder disappeared", "failed"}, {"was stopped after 2s.", "ok"},
		{"ended\noutput: exited with code 4", "unknown"}, {"clean: report.md", "unknown"}, {"exited with code nope", "unknown"},
		{"[ws exec] exec_a exited with code 1 after 3s.\noutput", "failed"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := execOutcome(tc.text); got != tc.want {
				t.Fatalf("outcome=%s want=%s", got, tc.want)
			}
		})
	}
	a := New(State{})
	a.Ingest(Session{ID: "s"}, fixture(wslive.RingEntry{Kind: wslive.RingWake, Cause: "background_exit", Text: "ended"}))
	if c := totals(a); c.ExecUnclassified != 1 || c.ExecFailures != 0 || c.ReviewNeedsFix != 0 {
		t.Fatalf("unknown=%+v", c)
	}
}

func TestBackfillIncrementalAndCursorStateEquivalent(t *testing.T) {
	s := Session{ID: "s", Workspace: "/r", Harness: "claude", Role: "worker", IsChild: true}
	r := fixture(wslive.RingEntry{Kind: wslive.RingUser}, wslive.RingEntry{Kind: wslive.RingReply, Text: "non-clean: 1 critical/important: f.md"}, wslive.RingEntry{Kind: wslive.RingTurn, DurationMs: 20})
	whole := New(State{})
	whole.Ingest(s, r)
	for split := 0; split <= len(r); split++ {
		a := New(State{})
		a.Ingest(s, r[:split])
		// Simulate durable recovery, including a pending last reply before
		// its turn boundary. No prose or conversation-index cursor is needed.
		var state State
		if err := a.Flush(func(b Batch) error { state = b.State; return nil }); err != nil {
			t.Fatal(err)
		}
		a = New(state)
		a.Ingest(s, r)
		if got := a.Buckets(Filter{}); !reflect.DeepEqual(got, whole.Buckets(Filter{})) {
			t.Fatalf("split %d: %+v", split, got)
		}
	}
}

func TestHarnessScopeCopiesAndLatency(t *testing.T) {
	a := New(State{})
	s := Session{ID: "s", Workspace: "/one", Harness: "codex", Role: "lead"}
	r := fixture(wslive.RingEntry{Kind: wslive.RingUser}, wslive.RingEntry{Kind: wslive.RingTurn, DurationMs: 32})
	a.Ingest(s, r[:1])
	s.Harness = "claude"
	a.Ingest(s, r[1:])
	a.Ingest(Session{ID: "worker", Workspace: "/two", Harness: "werk", Role: "worker"}, r)
	b := a.Buckets(Filter{Workspaces: map[string]bool{"/one": true}, Role: "lead"})
	if len(b) != 2 || b[0].Harness != "claude" || b[0].Turns != 1 || b[1].Harness != "codex" || b[1].Sessions != 1 {
		t.Fatalf("scope=%+v", b)
	}
	b[0].Latency[0] = 1000
	if a.Buckets(Filter{})[0].Latency[0] != 0 {
		t.Fatal("reader shares memory")
	}
	var bins [LatencyBinCount]int64
	bins[LatencyBin(32)] = 10
	if p, ok := Percentile(bins, .5); !ok || p != 48 {
		t.Fatalf("p50=%v ok=%v", p, ok)
	}
	if p, _ := Percentile(bins, .95); p != 62.4 {
		t.Fatalf("p95=%v", p)
	}
	if _, ok := Percentile([LatencyBinCount]int64{}, .5); ok {
		t.Fatal("absent latency invented zero")
	}
	hours := LocalHours(a.Buckets(Filter{Role: "lead"}), time.FixedZone("KST", 9*3600))
	if hours[21] != 1 {
		t.Fatalf("local hours=%v", hours)
	}
	if sync := a.Sync(); sync.Entries != 4 || sync.SessionsCovered != 2 {
		t.Fatalf("sync=%+v", sync)
	}
}

func TestPruningHorizonAndFlushCounts(t *testing.T) {
	now := fixtureAt.Add(13 * time.Hour)
	for _, days := range []int{30, 180, 365} {
		want := FloorDay(now.Add(-time.Duration(max(180, days)) * 24 * time.Hour).UnixMilli())
		if got := PruneBefore(now, time.Duration(days)*24*time.Hour); got != want {
			t.Fatalf("retention %d: %d != %d", days, got, want)
		}
	}
	a := New(State{})
	s := Session{ID: "s"}
	a.Ingest(s, fixture(wslive.RingEntry{Kind: wslive.RingUser}))
	commits := 0
	write := func(Batch) error { commits++; return nil }
	if err := a.Flush(write); err != nil {
		t.Fatal(err)
	}
	_ = a.Flush(write)
	if commits != 1 {
		t.Fatalf("steady tick commits=%d", commits)
	}
	if n := a.Prune(FloorDay(fixtureAt.Add(24 * time.Hour).UnixMilli())); n != 1 {
		t.Fatalf("pruned=%d", n)
	}
	_ = a.Flush(write)
	_ = a.Flush(write)
	if commits != 2 || len(a.Buckets(Filter{})) != 0 {
		t.Fatalf("prune commits=%d", commits)
	}
	if c, ok := a.Cursor("s"); !ok || c.Entries != 1 {
		t.Fatal("pruning discarded cursor")
	}
}

func TestFailedFlushRestoresConcurrentDeltas(t *testing.T) {
	a := New(State{})
	s := Session{ID: "s"}
	r := fixture(wslive.RingEntry{Kind: wslive.RingUser}, wslive.RingEntry{Kind: wslive.RingTurn})
	a.Ingest(s, r[:1])
	if err := a.Flush(func(Batch) error { a.Ingest(s, r[1:]); return errors.New("rollback") }); err == nil {
		t.Fatal("expected rollback")
	}
	_ = a.Flush(func(b Batch) error {
		if len(b.Cursors) != 1 || b.Cursors[0].Name != r[1].Name || b.Buckets[0].Turns != 1 || b.Buckets[0].Sessions != 1 {
			t.Fatalf("restored=%+v", b)
		}
		return nil
	})
}
