package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// With stopErr set to wsholder.ErrExitAckPending the fake holders behave as a
// hub on a retiring Core shard: the child exits when its input ends, its exit
// is delivered, and the holder stays listed until the acknowledgement
// (vanish). A joined error is one more failure the stop reported.

var errAckPendingOther = errors.New("holder busy")

func ackPendingJoined() error {
	return errors.Join(wsholder.ErrExitAckPending, errAckPendingOther)
}

func setHolderStopErr(f *fakeHolders, err error) { f.set(func() { f.stopErr = err }) }

// waitNextHolder waits for a process under a holder other than previous,
// which the record keeps naming until the next start.
func waitNextHolder(t *testing.T, h *leadHarness, id, previous string) string {
	t.Helper()
	var next string
	wstestutil.Wait(t, "a process under a new holder", func() (bool, string) {
		rec, err := h.readRecord(id)
		next = rec.HolderID
		return err == nil && next != "" && next != previous && rec.HostPID != 0,
			fmt.Sprintf("holder=%q pid=%d read=%v error=%q ops=%v", next, rec.HostPID, err, h.state(id).Error, h.holders.opList())
	})
	h.quiesce(id)
	return next
}

func TestExitAckPendingClassification(t *testing.T) {
	t.Parallel()
	pending := wsholder.ErrExitAckPending
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain", pending, true},
		{"wrapped", fmt.Errorf("outer: %w", fmt.Errorf("stop: %w", pending)), true},
		{"joined", ackPendingJoined(), false},
		{"wrapped join", fmt.Errorf("stop: %w", ackPendingJoined()), false},
		{"two wrapped errors", fmt.Errorf("%w: %w", pending, errAckPendingOther), false},
		{"stopping", wsholder.ErrStopping, false},
		{"unknown", wsholder.ErrUnknownHolder, false},
		{"unknown incomplete", wsholder.ErrUnknownHolderIncomplete, false},
		{"detached", wsholder.ErrDetached, false},
		{"same text", errors.New(pending.Error()), false},
	} {
		if got := exitAckPending(tc.err); got != tc.want {
			t.Errorf("%s: exitAckPending(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
	if errors.Is(pending, wsholder.ErrStopping) || errors.Is(pending, wsholder.ErrUnknownHolder) {
		t.Fatal("the pending acknowledgement must not read as a shutdown or an absent holder")
	}
}

// A lead whose child exited with the acknowledgement pending shows no error,
// keeps its holder fenced, and starts again whether or not the shard has
// acknowledged by then.
func TestLeadExitAckPendingStopThenStart(t *testing.T) {
	t.Parallel()
	for _, acknowledged := range []bool{false, true} {
		t.Run(map[bool]string{false: "still retiring", true: "acknowledged"}[acknowledged], func(t *testing.T) {
			t.Parallel()
			h := newLeadHarness(t).start()
			id, holder := h.runLead("one")
			h.holders.out(holder, turnLines("sess-1", "u1", "ok")...)
			h.idle(id)
			setHolderStopErr(h.holders, wsholder.ErrExitAckPending)
			if _, err := h.runner.Stop(id); err != nil {
				t.Fatal(err)
			}
			if st, rec := h.state(id), h.record(id); st.Process || st.Error != "" || rec.HolderID != holder {
				t.Fatalf("stopped lead = %+v, record holder %q, want no process, no error, holder %q", st, rec.HolderID, holder)
			}
			want := []string{"stop " + holder, "launch h2", "spawn h2"}
			if acknowledged {
				h.holders.vanish(holder)
				setHolderStopErr(h.holders, nil)
			} else {
				// The next start asks once more and gets the same answer.
				want = slices.Insert(want, 0, "stop "+holder)
			}
			h.send(id, "two")
			if next := waitNextHolder(t, h, id, holder); next != "h2" {
				t.Fatalf("next holder = %q, want h2", next)
			}
			if st := h.state(id); st.Error != "" || !st.Process {
				t.Fatalf("restarted lead = %+v", st)
			}
			if ops := h.holders.opList(); !slices.Equal(ops[2:], want) {
				t.Fatalf("holder calls after the first start = %v, want %v", ops[2:], want)
			}
			wstestutil.Wait(t, "the second message", func() (bool, string) {
				got := h.userInputs("h2")
				return slices.Equal(got, h.envelopes("two")), fmt.Sprintf("inputs=%q", got)
			})
		})
	}
}

func TestShardWorkerExitAckPendingStopThenStart(t *testing.T) {
	t.Parallel()
	for _, acknowledged := range []bool{false, true} {
		t.Run(map[bool]string{false: "still retiring", true: "acknowledged"}[acknowledged], func(t *testing.T) {
			t.Parallel()
			h, _, shardHost, _ := newRecycleAgyHarness(t, true)
			id, holder := recycleSpawnCompletedWorker(t, h, shardHost)
			entry := recycleEntryOf(h.runner, h.record(id).MCPToken)
			setHolderStopErr(h.holders, wsholder.ErrExitAckPending)
			if err := recycleStopEvidence(t, h, id, "idle_timeout"); err != nil {
				t.Fatalf("stop evidence for an exited child: %v", err)
			}
			// The fenced holder is no parking evidence for its MCP entry.
			recycleAssertTerminalVoid(t, h, id, entry)
			if st, rec := h.state(id), h.record(id); st.Process || st.Error != "" || rec.HolderID != holder {
				t.Fatalf("stopped worker = %+v, record holder %q, want no process, no error, holder %q", st, rec.HolderID, holder)
			}
			if acknowledged {
				h.holders.vanish(holder)
				setHolderStopErr(h.holders, nil)
			}
			h.send(id, "turn again")
			next := waitNextHolder(t, h, id, holder)
			wstestutil.Wait(t, "the restarted worker prompt", func() (bool, string) {
				n := len(agyPromptIDs(h, next))
				return n >= 1, fmt.Sprintf("prompts=%d", n)
			})
			if st := h.state(id); st.Error != "" {
				t.Fatalf("restarted worker error = %q", st.Error)
			}
		})
	}
}

// ackPendingForeignProc is a process whose holder is not the one the record
// names.
type ackPendingForeignProc struct {
	Process
	holderProcess
}

func (p *ackPendingForeignProc) HolderInfo() (string, int, bool) { return "gs-foreign-1", 1, true }

// Only the pending acknowledgement of the process's own holder is an ended
// child: every other failure of the stop stays visible.
func TestStopProcessExitAckPendingKeepsOtherFailures(t *testing.T) {
	t.Parallel()
	closeErr := errors.New("injected close failure")
	for _, tc := range []struct {
		name      string
		stopErr   error
		wrap      func(Process, holderProcess) Process
		want      error
		lastError bool
	}{
		{"joined failure", ackPendingJoined(), nil, errAckPendingOther, true},
		{"close failure", wsholder.ErrExitAckPending, func(p Process, hp holderProcess) Process {
			return &recycleCloseErrorProc{Process: p, holderProcess: hp, err: closeErr}
		}, closeErr, false},
		{"foreign holder", wsholder.ErrExitAckPending, func(p Process, hp holderProcess) Process {
			return &ackPendingForeignProc{Process: p, holderProcess: hp}
		}, wsholder.ErrExitAckPending, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, _, shardHost, _ := newRecycleAgyHarness(t, true)
			id, holder := recycleSpawnCompletedWorker(t, h, shardHost)
			setHolderStopErr(h.holders, tc.stopErr)
			if tc.wrap != nil {
				wrapped := false
				h.runner.conv(id).do(func() {
					c := h.runner.conv(id)
					if hp, ok := c.proc.(holderProcess); ok {
						c.proc, wrapped = tc.wrap(c.proc, hp), true
					}
				})
				if !wrapped {
					t.Fatal("the worker process is not holder-backed")
				}
			}
			if err := recycleStopEvidence(t, h, id, "idle_timeout"); !errors.Is(err, tc.want) {
				t.Fatalf("stop evidence = %v, want %v", err, tc.want)
			}
			if rec := h.record(id); rec.HolderID != holder {
				t.Fatalf("record holder = %q, want the fenced %q", rec.HolderID, holder)
			}
			if st := h.state(id); (st.Error != "") != tc.lastError {
				t.Fatalf("session error = %q, want present=%v", st.Error, tc.lastError)
			}
		})
	}
}

// A fenced holder missing from a partial listing is not proof that the
// acknowledgement finished, and a joined failure does not release the fence.
func TestRetireHolderExitAckPendingNeedsCompleteEvidence(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "ok")...)
	h.idle(id)
	setHolderStopErr(h.holders, wsholder.ErrExitAckPending)
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(id)
	retire := func() (err error) {
		t.Helper()
		if !c.do(func() { err = c.retireHolder() }) {
			t.Fatal("conversation loop ended")
		}
		return err
	}
	setHolderStopErr(h.holders, ackPendingJoined())
	if err := retire(); !errors.Is(err, errAckPendingOther) || h.record(id).HolderID != holder {
		t.Fatalf("joined failure retired the holder: %v", err)
	}
	h.holders.vanish(holder)
	h.holders.set(func() { h.holders.incomplete = true })
	if err := retire(); !errors.Is(err, wsholder.ErrUnknownHolderIncomplete) || h.record(id).HolderID != holder {
		t.Fatalf("partial listing retired the holder: %v", err)
	}
	h.holders.set(func() { h.holders.incomplete = false })
	if err := retire(); err != nil || h.record(id).HolderID != "" {
		t.Fatalf("complete listing kept the holder: %v", err)
	}
}
