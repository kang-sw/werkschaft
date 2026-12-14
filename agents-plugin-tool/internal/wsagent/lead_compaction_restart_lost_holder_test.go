package wsagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type attachFailClaudeBackend struct {
	ClaudeBackend
	err error
}

func (b attachFailClaudeBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if spec.Holder != nil && spec.Holder.id != "" {
		return nil, b.err
	}
	return b.ClaudeBackend.Start(ctx, spec)
}

func TestLeadCompactionRestartLostHolder(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		hint      string
		probeName string
		prepare   func(t *testing.T, h *leadHarness, holder string)
	}{
		{
			name:      "vanished_holder",
			hint:      "lost-holder-vanished-hint",
			probeName: "lost-holder-vanished",
			prepare: func(_ *testing.T, h *leadHarness, holder string) {
				h.holders.restart()
				h.holders.vanish(holder)
			},
		},
		{
			name:      "attach_failure",
			hint:      "lost-holder-attach-fail-hint",
			probeName: "lost-holder-attach-fail",
			prepare: func(t *testing.T, h *leadHarness, _ string) {
				h.holders.restart()
				reg := h.opts.Backends[BackendClaude]
				base, ok := reg.Backend.(ClaudeBackend)
				if !ok {
					t.Fatalf("Claude backend = %T, want ClaudeBackend", reg.Backend)
				}
				reg.Backend = attachFailClaudeBackend{
					ClaudeBackend: base,
					err:           errors.New("injected attach failure"),
				}
				h.opts.Backends[BackendClaude] = reg
			},
		},
		{
			name:      "exited_during_rejoin",
			hint:      "lost-holder-exited-hint",
			probeName: "lost-holder-exited",
			prepare: func(_ *testing.T, h *leadHarness, holder string) {
				h.holders.restart()
				h.holders.exit(holder, 1)
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			probe := &restoreProbe{state: tc.probeName}
			h := newLeadQueueHarness(t, false, probe)
			id, holder := startActiveLeadTurn(t, h, "initial task")
			key := h.record(id).WSKey

			resume := true
			if res := h.runner.CompactWithHint(key, "", &resume, tc.hint); res.Status != "queued" {
				t.Fatalf("CompactWithHint = %+v, want queued", res)
			}
			assertPersistedLeadQueued(t, h, id, true, tc.hint)

			h.runner.Close()
			if rec := h.record(id); rec.HolderID == "" || rec.HolderID != holder {
				t.Fatalf("after daemon close HolderID = %q, want nonempty %q", rec.HolderID, holder)
			}

			tc.prepare(t, h, holder)
			h.start()

			wstestutil.WaitSignal(t, "runner rejoined", h.runner.rejoined)
			var c2 *conv
			wstestutil.Wait(t, "rejoin settled without running process", func() (bool, string) {
				c2 = h.runner.conv(id)
				if c2 == nil {
					return false, "waiting for conv"
				}
				var replaying, hasProc bool
				c2.do(func() {
					replaying = c2.replaying
					hasProc = c2.proc != nil
				})
				return !replaying && !hasProc, fmt.Sprintf("replaying=%v hasProc=%v", replaying, hasProc)
			})
			h.quiesce(id)

			var memPending *compactRequest
			var memPC *PendingCompaction
			var lastErr, compactNote string
			c2.do(func() {
				memPending = c2.compactPending
				memPC = c2.rec.PendingCompaction
				lastErr = c2.lastErr
				compactNote = c2.compactNote
			})
			if memPending != nil {
				t.Errorf("stale in-memory compactPending = %+v, want nil", memPending)
			}
			if memPC != nil {
				t.Errorf("stale in-memory rec.PendingCompaction = %+v, want nil", memPC)
			}
			if pc := h.record(id).PendingCompaction; pc != nil {
				t.Errorf("stale persisted PendingCompaction = %+v, want nil", pc)
			}
			if strings.Contains(lastErr, "compaction requires a running harness") {
				t.Errorf("unexpected lastErr = %q", lastErr)
			}
			if st := h.state(id); strings.Contains(st.Error, "compaction requires a running harness") {
				t.Errorf("unexpected State.Error = %q", st.Error)
			}
			if meta, ok := h.runner.SessionMeta(id); !ok || meta.Active || meta.Compacting || meta.HasProcess {
				t.Errorf("SessionMeta(%q) = %+v (ok=%v), want ok=true Active=false Compacting=false HasProcess=false", id, meta, ok)
			}
			if compactNote != restartRestoreMarker {
				t.Errorf("compactNote = %q, want %q", compactNote, restartRestoreMarker)
			}
			for _, call := range probe.snapshot() {
				if call.cause == RestoreCompaction {
					t.Errorf("unexpected RestoreCompaction call: %+v", call)
				}
			}

			h.send(id, "next real message")
			var h2 string
			wstestutil.Wait(t, "next real message delivered on replacement holder", func() (bool, string) {
				rec := h.record(id)
				h2 = rec.HolderID
				return h2 != "" && h2 != holder && rec.HostPID != 0 && len(h.userInputs(h2)) == 1,
					fmt.Sprintf("h2=%q pid=%d inputs=%d", h2, rec.HostPID, len(h.userInputs(h2)))
			})
			got := h.userInputs(h2)[0]
			if !strings.Contains(got, "restore["+tc.probeName+"]") || !strings.Contains(got, "cause=restart") ||
				!strings.Contains(got, "next real message") || strings.Contains(got, tc.hint) || strings.Contains(got, "cause=compaction") {
				t.Errorf("next real message = %q, want restore[%s] with cause=restart and no hint/compaction", got, tc.probeName)
			}
			h.holders.out(h2, turnLines("sess-2", "u2", "done")...)
			h.idle(id)
		})
	}
}
