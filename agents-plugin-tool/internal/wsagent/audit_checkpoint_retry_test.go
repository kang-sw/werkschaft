package wsagent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type checkpointAttempt struct {
	id          wsaudit.SourceID
	ev          wsaudit.Envelope
	deadline    time.Time
	hasDeadline bool
	remaining   time.Duration
}

type appendAttempt struct {
	ev          wsaudit.Envelope
	deadline    time.Time
	hasDeadline bool
	remaining   time.Duration
}

type scriptedCheckpointSink struct {
	mu              sync.Mutex
	checkpointErrs  []error
	checkpointCalls []checkpointAttempt
	appendCalls     []appendAttempt
}

func (s *scriptedCheckpointSink) Append(ctx context.Context, ev wsaudit.Envelope) error {
	deadline, hasDeadline := ctx.Deadline()
	var rem time.Duration
	if hasDeadline {
		rem = time.Until(deadline)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendCalls = append(s.appendCalls, appendAttempt{
		ev:          ev,
		deadline:    deadline,
		hasDeadline: hasDeadline,
		remaining:   rem,
	})
	return nil
}

func (s *scriptedCheckpointSink) AppendCheckpoint(ctx context.Context, id wsaudit.SourceID, ev wsaudit.Envelope) error {
	deadline, hasDeadline := ctx.Deadline()
	var rem time.Duration
	if hasDeadline {
		rem = time.Until(deadline)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := len(s.checkpointCalls)
	s.checkpointCalls = append(s.checkpointCalls, checkpointAttempt{
		id:          id,
		ev:          ev,
		deadline:    deadline,
		hasDeadline: hasDeadline,
		remaining:   rem,
	})
	if idx >= len(s.checkpointErrs) {
		return fmt.Errorf("unexpected extra checkpoint attempt %d", idx+1)
	}
	return s.checkpointErrs[idx]
}

func (s *scriptedCheckpointSink) checkpoints() []checkpointAttempt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.checkpointCalls)
}

func (s *scriptedCheckpointSink) appends() []appendAttempt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.appendCalls)
}

func installCheckpointBackoffRecorder(t *testing.T, fn func(context.Context, time.Duration) error) func() []time.Duration {
	t.Helper()
	var (
		mu       sync.Mutex
		recorded []time.Duration
	)
	old := auditCheckpointBackoff
	auditCheckpointBackoff = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		recorded = append(recorded, d)
		mu.Unlock()
		if fn != nil {
			return fn(ctx, d)
		}
		return nil
	}
	t.Cleanup(func() { auditCheckpointBackoff = old })
	return func() []time.Duration {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(recorded)
	}
}

func newCheckpointCaptureTestRig(t *testing.T, sink wsaudit.Sink) *auditCapture {
	t.Helper()
	tap := &auditTap{
		Session: wsaudit.Session{ID: "s1", Class: wsaudit.SessionHostedLead},
		Sink:    sink,
	}
	harness, adapter := newClaudeMapper(leadSpec()).newAudit("s1")
	c := newAuditCapture(tap, harness, "h1", adapter, false)
	if c == nil {
		t.Fatal("newAuditCapture returned nil")
	}
	t.Cleanup(func() {
		c.close()
		wstestutil.WaitSignal(t, "capture shutdown", c.done)
	})
	return c
}

func newTestCheckpointInput(t *testing.T) (wsaudit.SourceID, wsaudit.Envelope) {
	t.Helper()
	ev, err := wsaudit.NewEnvelope("s1", "claude", time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), wsaudit.KindCompaction)
	if err != nil {
		t.Fatalf("NewEnvelope: %v", err)
	}
	return wsaudit.SourceID{Source: "ws-compact-1", Seq: 1}, ev
}

func closeAndReadNextSeq(t *testing.T, c *auditCapture) uint64 {
	t.Helper()
	c.close()
	wstestutil.WaitSignal(t, "capture shutdown", c.done)
	return c.nextSeq
}

func TestAuditCheckpointRetrySucceedsOnThirdAttempt(t *testing.T) {
	backoffs := installCheckpointBackoffRecorder(t, nil)
	sink := &scriptedCheckpointSink{
		checkpointErrs: []error{errors.New("transient 1"), errors.New("transient 2"), nil},
	}
	c := newCheckpointCaptureTestRig(t, sink)
	id, ev := newTestCheckpointInput(t)

	if err := c.commitCheckpoint(context.Background(), id, ev); err != nil {
		t.Fatalf("commitCheckpoint = %v, want nil", err)
	}
	calls := sink.checkpoints()
	if len(calls) != 3 {
		t.Fatalf("checkpoint attempts = %d, want 3", len(calls))
	}
	for i, call := range calls {
		if call.ev.Seq != 1 {
			t.Fatalf("attempt %d seq = %d, want 1", i+1, call.ev.Seq)
		}
	}
	wantBackoffs := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond}
	if got := backoffs(); !slices.Equal(got, wantBackoffs) {
		t.Fatalf("backoffs = %v, want %v", got, wantBackoffs)
	}
	if got := closeAndReadNextSeq(t, c); got != 2 {
		t.Fatalf("nextSeq = %d, want 2", got)
	}
}

func TestAuditCheckpointRetryExhaustsThreeAttempts(t *testing.T) {
	backoffs := installCheckpointBackoffRecorder(t, nil)
	errLast := errors.New("transient 3")
	sink := &scriptedCheckpointSink{
		checkpointErrs: []error{errors.New("transient 1"), errors.New("transient 2"), errLast},
	}
	c := newCheckpointCaptureTestRig(t, sink)
	id, ev := newTestCheckpointInput(t)

	err := c.commitCheckpoint(context.Background(), id, ev)
	if !errors.Is(err, errLast) {
		t.Fatalf("commitCheckpoint err = %v, want %v", err, errLast)
	}
	if got := len(sink.checkpoints()); got != 3 {
		t.Fatalf("checkpoint attempts = %d, want 3", got)
	}
	wantBackoffs := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond}
	if got := backoffs(); !slices.Equal(got, wantBackoffs) {
		t.Fatalf("backoffs = %v, want %v", got, wantBackoffs)
	}
	if got := closeAndReadNextSeq(t, c); got != 1 {
		t.Fatalf("nextSeq = %d, want 1", got)
	}
}

func TestAuditCheckpointNoRetryOnNonRetryableErrors(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		sentinel error
	}{
		{name: "deadline exceeded", err: context.DeadlineExceeded, sentinel: context.DeadlineExceeded},
		{name: "wrapped deadline exceeded", err: fmt.Errorf("sink: %w", context.DeadlineExceeded), sentinel: context.DeadlineExceeded},
		{name: "canceled", err: context.Canceled, sentinel: context.Canceled},
		{name: "wrapped canceled", err: fmt.Errorf("sink: %w", context.Canceled), sentinel: context.Canceled},
		{name: "store closed", err: wsauditstore.ErrClosed, sentinel: wsauditstore.ErrClosed},
		{name: "wrapped store closed", err: fmt.Errorf("sink: %w", wsauditstore.ErrClosed), sentinel: wsauditstore.ErrClosed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backoffs := installCheckpointBackoffRecorder(t, nil)
			sink := &scriptedCheckpointSink{
				checkpointErrs: []error{tc.err, nil},
			}
			c := newCheckpointCaptureTestRig(t, sink)
			id, ev := newTestCheckpointInput(t)

			err := c.commitCheckpoint(context.Background(), id, ev)
			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("commitCheckpoint err = %v, want %v", err, tc.sentinel)
			}
			if got := len(sink.checkpoints()); got != 1 {
				t.Fatalf("checkpoint attempts = %d, want 1", got)
			}
			if got := backoffs(); len(got) != 0 {
				t.Fatalf("backoffs = %v, want none", got)
			}
			if got := closeAndReadNextSeq(t, c); got != 1 {
				t.Fatalf("nextSeq = %d, want 1", got)
			}
		})
	}
}

func TestAuditCheckpointErrDuplicateSourceOnRetryIsSuccessWithoutSeqAdvance(t *testing.T) {
	backoffs := installCheckpointBackoffRecorder(t, nil)
	sink := &scriptedCheckpointSink{
		checkpointErrs: []error{
			errors.New("uncertain write"),
			fmt.Errorf("already landed: %w", wsaudit.ErrDuplicateSource),
			nil,
		},
	}
	c := newCheckpointCaptureTestRig(t, sink)
	id, ev := newTestCheckpointInput(t)

	if err := c.commitCheckpoint(context.Background(), id, ev); err != nil {
		t.Fatalf("commitCheckpoint = %v, want nil on duplicate", err)
	}
	if got := len(sink.checkpoints()); got != 2 {
		t.Fatalf("checkpoint attempts = %d, want 2", got)
	}
	wantBackoffs := []time.Duration{250 * time.Millisecond}
	if got := backoffs(); !slices.Equal(got, wantBackoffs) {
		t.Fatalf("backoffs = %v, want %v", got, wantBackoffs)
	}
	if got := closeAndReadNextSeq(t, c); got != 1 {
		t.Fatalf("nextSeq = %d, want 1 (unchanged on duplicate)", got)
	}
}

func TestAuditCheckpointUsesSingleOverallBudgetAcrossAttempts(t *testing.T) {
	installCheckpointBackoffRecorder(t, nil)
	sink := &scriptedCheckpointSink{
		checkpointErrs: []error{errors.New("transient 1"), errors.New("transient 2"), nil},
	}
	c := newCheckpointCaptureTestRig(t, sink)
	id, ev := newTestCheckpointInput(t)

	if err := c.commitCheckpoint(context.Background(), id, ev); err != nil {
		t.Fatalf("commitCheckpoint = %v, want nil", err)
	}
	calls := sink.checkpoints()
	if len(calls) != 3 {
		t.Fatalf("checkpoint attempts = %d, want 3", len(calls))
	}
	firstDeadline := calls[0].deadline
	for i, call := range calls {
		if !call.hasDeadline {
			t.Fatalf("attempt %d missing ctx deadline", i+1)
		}
		if call.remaining <= auditSinkTimeout || call.remaining > auditCheckpointTimeout {
			t.Fatalf("attempt %d remaining deadline = %s, want (%s, %s]", i+1, call.remaining, auditSinkTimeout, auditCheckpointTimeout)
		}
		if !call.deadline.Equal(firstDeadline) {
			t.Fatalf("attempt %d deadline = %v, want shared deadline %v", i+1, call.deadline, firstDeadline)
		}
	}
}

func TestAuditCheckpointBackoffCtxErrorAbortsWithoutFurtherAttempt(t *testing.T) {
	backoffs := installCheckpointBackoffRecorder(t, func(context.Context, time.Duration) error {
		return context.DeadlineExceeded
	})
	sink := &scriptedCheckpointSink{
		checkpointErrs: []error{errors.New("transient 1"), nil},
	}
	c := newCheckpointCaptureTestRig(t, sink)
	id, ev := newTestCheckpointInput(t)

	err := c.commitCheckpoint(context.Background(), id, ev)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("commitCheckpoint err = %v, want context.DeadlineExceeded", err)
	}
	if got := len(sink.checkpoints()); got != 1 {
		t.Fatalf("checkpoint attempts = %d, want 1", got)
	}
	wantBackoffs := []time.Duration{250 * time.Millisecond}
	if got := backoffs(); !slices.Equal(got, wantBackoffs) {
		t.Fatalf("backoffs = %v, want %v", got, wantBackoffs)
	}
	if got := closeAndReadNextSeq(t, c); got != 1 {
		t.Fatalf("nextSeq = %d, want 1", got)
	}
}

func TestAuditRoutineAppendRetainsAuditSinkTimeout(t *testing.T) {
	t.Parallel()
	sink := &scriptedCheckpointSink{}
	c := newCheckpointCaptureTestRig(t, sink)

	c.line([]byte(`{"type":"system","subtype":"status","status":"ok"}`), 0, false)
	c.close()
	wstestutil.WaitSignal(t, "capture shutdown", c.done)

	calls := sink.appends()
	if len(calls) != 1 {
		t.Fatalf("routine append calls = %d, want 1", len(calls))
	}
	if !calls[0].hasDeadline {
		t.Fatal("routine append missing ctx deadline")
	}
	if calls[0].remaining <= 0 || calls[0].remaining > auditSinkTimeout {
		t.Fatalf("routine append remaining deadline = %s, want (0, %s]", calls[0].remaining, auditSinkTimeout)
	}
}

func TestAuditCheckpointBackoffStopsWhenContextCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := auditCheckpointBackoff(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("already-canceled backoff err = %v, want context.Canceled", err)
	}
}
