package wsagent

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestLeadStartStateAcknowledgesOnlyAcceptedRetry(t *testing.T) {
	h := newLeadHarness(t)
	var mu sync.Mutex
	var calls [][3]string
	var delivered []int
	h.opts.LeadSessionState = func(backend, dir, key string) (LeadStartState, error) {
		mu.Lock()
		calls = append(calls, [3]string{backend, dir, key})
		attempt := len(calls)
		mu.Unlock()
		return LeadStartState{
			Text: fmt.Sprintf("## Session State\n\nRead %d", attempt),
			Delivered: func() {
				mu.Lock()
				delivered = append(delivered, attempt)
				mu.Unlock()
			},
		}, nil
	}
	h.start()
	h.holders.failInputs("user", 1)
	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "one")
	var second string
	eventually(t, "the retried first-turn state is accepted", func() bool {
		second = h.record(id).HolderID
		return second != "" && slices.Equal(h.userInputs(second), []string{"## Session State\n\nRead 2\n\n" + h.envelope("one")})
	})
	// Synchronize with the loop after Send acceptance, then exercise a duplicate
	// clear to prove its receipt cannot execute twice.
	c := h.runner.conv(id)
	c.do(func() { c.clearPendingNote() })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(delivered, []int{2}) || len(calls) != 2 {
		t.Fatalf("render calls %v; delivered %v; only the retry may commit", calls, delivered)
	}
	for _, call := range calls {
		if call[0] != BackendClaude || !sameDir(call[1], h.root) || call[2] != h.record(id).WSKey {
			t.Fatalf("renderer lost backend, directory, or key: %v", call)
		}
	}
}

func TestLeadStartStateRetriesReplacePendingReceipt(t *testing.T) {
	h := newLeadHarness(t).start()
	id, _ := h.runLead("initial")
	c := h.runner.conv(id)
	var reads int
	var delivered, beforeClear []int
	c.do(func() {
		h.runner.opts.LeadSessionState = func(_, _, _ string) (LeadStartState, error) {
			reads++
			attempt := reads
			return LeadStartState{Text: fmt.Sprint(attempt), Delivered: func() { delivered = append(delivered, attempt) }}, nil
		}
		c.compactNote = leadStartStateMarker
		_ = c.renderPendingNote(c.compactNote)
		_ = c.renderPendingNote(c.compactNote)
		beforeClear = slices.Clone(delivered)
		c.clearPendingNote()
		c.clearPendingNote()
	})
	if len(beforeClear) != 0 || !slices.Equal(delivered, []int{2}) {
		t.Fatalf("rendered receipts %v; delivered %v; only the last may commit", beforeClear, delivered)
	}
}

func TestLeadStartStateDurableRetryCommitsAfterSubmit(t *testing.T) {
	for _, continuation := range []bool{false, true} {
		t.Run(fmt.Sprint("continuation=", continuation), func(t *testing.T) {
			dir := t.TempDir()
			sessionDir := wsdashboard.SessionDir(dir, "startretry")
			if err := os.MkdirAll(sessionDir, 0o755); err != nil {
				t.Fatal(err)
			}
			fp := &failingDurableProc{quotaProc: newQuotaProc()}
			fp.failFirst.Store(true)
			t.Cleanup(func() { _ = fp.Close() })
			commits := 0
			r := NewRunner(Options{
				Dir:      dir,
				Backends: map[string]BackendRegistration{BackendCodex: {ProcessKind: ProcessDurable}},
				Now:      time.Now,
				LeadSessionState: func(_, _, _ string) (LeadStartState, error) {
					return LeadStartState{Text: "CURRENT START STATE", Delivered: func() { commits++ }}, nil
				},
			})
			r.SetEndpoint("http://127.0.0.1:1")
			r.Start(nil)
			t.Cleanup(r.Close)
			rec := Record{ReplyID: "startretry", Lead: true, Backend: BackendCodex, Root: t.TempDir(), WSKey: "k-start", OpenGen: 1}
			c := &conv{
				r: r, dir: sessionDir, inbox: wsinbox.Dir(sessionDir), id: rec.ReplyID,
				rec: rec, proc: fp, inboxC: make(chan struct{}, 1),
				live:        newLiveWriter(sessionDir, rec.WSKey, rec.Backend, time.Now, io.Discard),
				compactNote: leadStartStateMarker,
			}
			if continuation {
				c.compactDurableContinue()
			} else {
				if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{"first"}, Operator: true, User: true}, time.Now()); err != nil {
					t.Fatal(err)
				}
				c.kick()
			}
			if commits != 0 || c.rec.DurableTurn == nil || !strings.Contains(c.rec.DurableTurn.Text, "CURRENT START STATE") {
				t.Fatalf("failed submit consumed receipt or lost durable input: commits %d; input %+v", commits, c.rec.DurableTurn)
			}
			c.proc = fp
			c.resumeDurableTurn()
			if got := fp.nextSend(t); !strings.Contains(got.Text, "CURRENT START STATE") {
				t.Fatalf("retry lost start state: %s", got.Text)
			}
			c.acceptPendingNote()
			if commits != 1 {
				t.Fatalf("successful durable retry committed %d times", commits)
			}
		})
	}
}
