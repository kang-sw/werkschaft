package wsagent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func migrationBacklog(n int) []string {
	texts := make([]string, n)
	for i := range texts {
		texts[i] = fmt.Sprintf("queued-%03d", i)
	}
	return texts
}

// The dashboard uses this specific blocker to render the localized drain
// instruction. BlockMail would instead ask the user to settle turn input.
func assertMoveCapacityRefusal(t *testing.T, err error) {
	t.Helper()
	refusal := assertMigrationRefusal(t, "mail capacity", err)
	if refusal.Ineligible != "" || !slices.Equal(blockerKinds(refusal.Blockers), []string{wsdashboard.BlockMailCapacity}) {
		t.Fatalf("capacity refusal=%+v", refusal)
	}
	if text := ErrMoveMailCapacity.Error(); !strings.Contains(text, "drain") || !strings.Contains(text, "below 200") {
		t.Fatalf("missing mailbox drain remedy: %q", text)
	}
}

func assertMoveSourceIntact(t *testing.T, h *leadHarness, stores *fakeMigrationStores, store *wsmeta.Store, src string, claims, queued []string) {
	t.Helper()
	assertMigrationSettled(t, store, stores)
	assertRedirect(t, h.runner, src, "")
	if row, found, err := store.SessionRedirect(context.Background(), src); err != nil || found {
		t.Fatalf("refused Move left durable redirect %+v err=%v", row, err)
	}
	c := h.runner.resident(src)
	if c == nil || c.migrationHold.Load() || !slices.Equal(stores.queueOf(src), queued) {
		t.Fatalf("source held, lost or missing queue after refusal: %q", stores.queueOf(src))
	}
	for _, rec := range []Record{h.record(src), c.record()} {
		if rec.ClosedAt != "" || rec.RetiredNonRecoverable || rec.RedirectTo != "" || !slices.Equal(rec.Mail, claims) {
			t.Fatalf("refusal changed source claims or retirement: %+v", rec)
		}
	}
}

func TestSessionMigrationCapacityPreviewAndClone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, stores, store := startMigrationMetaWithServing(t, make(chan struct{}))
	src := h.lead(BackendClaude, LeadOptions{}).ID
	claims, queued := []string{"claimed"}, migrationBacklog(200)
	seedMoveClaims(t, h, src, claims)
	stores.mailQueues = map[string][]string{src: slices.Clone(queued)}
	ready, err := h.runner.SessionMigrationReadiness(ctx, src)
	if err != nil || !ready.Eligible || ready.MoveReady || !ready.CloneReady || !slices.Equal(blockerKinds(ready.MoveBlockers), []string{wsdashboard.BlockMailCapacity}) {
		t.Fatalf("preview with 201 envelopes=%+v err=%v", ready, err)
	}
	req := wsdashboard.SessionMigrationRequest{Mode: wsdashboard.MigrationMove, SourceReplyID: src, TargetRoot: t.TempDir()}
	_, err = h.runner.ExecuteSessionMigration(ctx, req)
	assertMoveCapacityRefusal(t, err)
	if got := stores.recordedCalls(); len(got) != 0 {
		t.Fatalf("preflight refusal copied or transferred data: %v", got)
	}
	assertMoveSourceIntact(t, h, stores, store, src, claims, queued)

	req.Mode = wsdashboard.MigrationClone
	result, err := h.runner.ExecuteSessionMigration(ctx, req)
	if err != nil || result.SourceRetired || result.ReplyID == src || !h.runner.residentConv(result.ReplyID) {
		t.Fatalf("Clone with 201 source envelopes=%+v err=%v", result, err)
	}
	if len(h.record(result.ReplyID).Mail) != 0 || len(stores.queueOf(result.ReplyID)) != 0 {
		t.Fatal("Clone copied the source mailbox")
	}
	assertMoveSourceIntact(t, h, stores, store, src, claims, queued)

	// The capacity guard must not replace the ordinary mail blocker.
	c := h.runner.resident(src)
	c.do(func() {
		c.mu.Lock()
		c.rec.Queued = []QueuedInput{{Text: "pending"}}
		c.mu.Unlock()
	})
	ready, err = h.runner.SessionMigrationReadiness(ctx, src)
	if err != nil || !ready.CloneReady || ready.MoveReady || !slices.Equal(blockerKinds(ready.MoveBlockers), []string{wsdashboard.BlockMail, wsdashboard.BlockMailCapacity}) {
		t.Fatalf("combined blockers=%+v err=%v", ready, err)
	}
}

func TestExecuteSessionMigrationCapacityReservation(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		queued                    int
		addSource, addDestination bool
		admitted                  bool
	}{
		{"source at 200", 198, false, false, true},
		{"destination makes 200", 197, false, true, true},
		{"destination makes 201", 198, false, true, false},
		{"racing source makes 201", 198, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h, stores, store := startMigrationMetaWithServing(t, make(chan struct{}))
			src := h.lead(BackendClaude, LeadOptions{}).ID
			claims, queue := []string{"same", "same"}, migrationBacklog(tc.queued)
			seedMoveClaims(t, h, src, claims)
			stores.mailQueues = map[string][]string{src: slices.Clone(queue)}
			if ready, err := h.runner.SessionMigrationReadiness(ctx, src); err != nil || !ready.MoveReady || !ready.CloneReady {
				t.Fatalf("source-only preview=%+v err=%v", ready, err)
			}

			// Pause the source actor at the actual reservation, after
			// execute rechecked readiness and created the destination.
			gate := newMigrationGate(t)
			stores.onReserveMoveMail = func(op, from, to string, claimed int) error {
				if op != migrationOperationID(src, to) || from != src || claimed != len(claims) {
					return fmt.Errorf("bad reservation: %s %s -> %s claims=%d", op, from, to, claimed)
				}
				return gate.pause(to)
			}
			dst := gate.start(t, h, src, wsdashboard.MigrationMove)
			op := migrationOperationID(src, dst)
			if row, found, err := store.SessionRedirect(ctx, src); err != nil || found || h.runner.RetiredByMove(src) {
				t.Fatalf("redirect before admission: %+v err=%v", row, err)
			}
			assertMigrationSettled(t, store, stores)
			if rec := h.record(src); rec.ClosedAt != "" || !slices.Equal(rec.Mail, claims) {
				t.Fatalf("claims released before admission: %+v", rec)
			}
			var backlog []string
			if tc.addDestination {
				backlog = []string{"at destination"}
			}
			if tc.addSource {
				queue = append(queue, "racing source mail")
			}
			stores.mu.Lock()
			if tc.addSource {
				stores.mailQueues[src] = append(stores.mailQueues[src], "racing source mail")
			}
			stores.mailQueues[dst] = slices.Clone(backlog)
			stores.mu.Unlock()
			result, err := gate.finish(t)
			if stores.moveFenced(op, dst) {
				t.Fatal("reservation leaked after execute")
			}
			if !tc.admitted {
				assertMoveCapacityRefusal(t, err)
				assertMoveRolledBack(t, h, stores, src, dst)
				assertMoveSourceIntact(t, h, stores, store, src, claims, queue)
				if len(stores.transferCalls) != 0 || !slices.Equal(stores.queueOf(dst), backlog) {
					t.Fatalf("refused reservation reached transfer or consumed backlog: %+v", stores.transferCalls)
				}
				return
			}
			if err != nil || result.ReplyID != dst || !result.SourceRetired || len(stores.transferCalls) != 2 {
				t.Fatalf("Move at 200=%+v err=%v sweeps=%d", result, err, len(stores.transferCalls))
			}
			assertMigrationSettled(t, store, stores)
			assertMoveRecipientReady(t, h, stores, op, dst)
			if got := stores.queueOf(dst); len(got) != 200 || !slices.Equal(got, slices.Concat(claims, queue, backlog)) || len(stores.queueOf(src)) != 0 {
				t.Fatalf("Move lost or reordered mail at capacity: %q", got)
			}
		})
	}
}
