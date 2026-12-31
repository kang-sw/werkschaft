package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The test drives the replay stream only after the new runner has matched
// its holder inventory and requested the replay boundary.
type executeAttachedHolder struct {
	lifecycleHolders
	lead   string
	status chan struct{}
}

func (h executeAttachedHolder) List() wsholder.Listing {
	return wsholder.Listing{Holders: []wsholder.Info{{
		ID: "fake-lead", Attached: true,
		Session: json.RawMessage(fmt.Sprintf(`{"kind":"lead","backend":"claude","reply_id":%q}`, h.lead)),
	}}}
}

func (h executeAttachedHolder) Status(string) (wsholder.AttachInfo, error) {
	close(h.status)
	return wsholder.AttachInfo{FirstSeq: 1, NextSeq: 3}, nil
}

// Observe destructive and replay calls separately from the transport-only Detach.
type executeForeignHolder struct {
	executeAttachedHolder
	executeLeadBackend
	stopped, replayed atomic.Bool
}

func (h *executeForeignHolder) Stop(string) error {
	h.stopped.Store(true)
	return nil
}

func (h *executeForeignHolder) Start(ctx context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	p, err := h.executeLeadBackend.Start(ctx, spec)
	if err != nil {
		return p, err
	}
	return executeForeignProcess{executeHeldLead: p.(executeHeldLead), holder: h}, nil
}

type executeForeignProcess struct {
	executeHeldLead
	holder *executeForeignHolder
}

func (p executeForeignProcess) Close() error {
	p.holder.stopped.Store(true)
	return p.executeHeldLead.Close()
}

func (p executeForeignProcess) ReplayUntil(uint64, uint64) {
	p.holder.replayed.Store(true)
}

func TestWhiteboardExecuteInputReattach(t *testing.T) {
	testExecuteActiveInput(t, false)
}

func TestWhiteboardExecuteInputDurableResume(t *testing.T) {
	testExecuteActiveInput(t, true)
}

func TestWhiteboardExecuteInputReattachRejectsStaleTurn(t *testing.T) {
	for _, kind := range []string{"different lead", "ended", "later turn"} {
		t.Run(kind, func(t *testing.T) {
			f := newExecuteInputLead(t)
			lead := wsmailbox.ReplyID(f.key)
			f.send(t, wsinbox.Entry{Parts: []string{"Only for the old turn."}})
			wstestutil.Wait(t, "old turn checkpoint", func() (bool, string) {
				return f.row(t, lead).BoardSidecarActive != nil, "waiting for acceptance"
			})
			h := executeAttachedHolder{lead: lead, status: make(chan struct{})}
			var foreign *executeForeignHolder
			if kind == "different lead" {
				h.lead = "unrelated"
				foreign = &executeForeignHolder{executeAttachedHolder: h, executeLeadBackend: executeLeadBackend{f.backend}}
				f.opts.Backends = maps.Clone(f.opts.Backends)
				reg := f.opts.Backends[wsagent.BackendClaude]
				reg.Backend = foreign
				f.opts.Backends[wsagent.BackendClaude] = reg
			}
			f.opts.Holders = h
			if foreign != nil {
				f.opts.Holders = foreign
			}
			f.restart(t)
			p := receiveMCPResearch(t, "reattached lead", f.backend.started).proc
			if foreign != nil {
				wstestutil.Wait(t, "foreign holder rejected and old turn settled", func() (bool, string) {
					row := f.row(t, lead)
					return row.HolderID == "" && !row.TurnOpen && row.BoardSidecarActive == nil,
						fmt.Sprintf("holder=%q open=%v stamp=%+v", row.HolderID, row.TurnOpen, row.BoardSidecarActive)
				})
				// Settlement follows Detach; this runner call also observes the cleared active inputs.
				ids, warning, resident := f.host.BoardSidecarInputs(f.key)
				if !resident || len(ids) != 0 || warning != nil {
					t.Fatalf("foreign holder retained stale deliveries: ids=%v resident=%v warning=%v", ids, resident, warning)
				}
				select {
				case <-h.status:
					t.Fatal("foreign holder Status called before rejection")
				default:
				}
				if foreign.replayed.Load() || foreign.stopped.Load() {
					t.Fatalf("foreign holder replayed=%v stopped=%v", foreign.replayed.Load(), foreign.stopped.Load())
				}
				return
			}
			wstestutil.WaitSignal(t, "inventory checked", h.status)
			p.events <- wsagent.Event{TurnStart: true, Replay: true, Seq: 1}
			if kind != "different lead" {
				p.events <- wsagent.Event{TurnEnd: true, Replay: true, Seq: 2}
			}
			if kind == "later turn" {
				p.events <- wsagent.Event{TurnStart: true, Replay: true, Seq: 3}
			}
			p.events <- wsagent.Event{ReplayDone: true}
			// A persisted event following replay provides the negative barrier.
			p.events <- wsagent.Event{SessionID: "after-replay"}
			wstestutil.Wait(t, "replay consumed", func() (bool, string) {
				return f.row(t, lead).SessionID == "after-replay", "waiting for session marker"
			})
			ids, warning, resident := f.host.BoardSidecarInputs(f.key)
			if !resident || len(ids) != 0 || warning != nil || f.row(t, lead).BoardSidecarActive != nil {
				t.Fatalf("stale deliveries after %s: ids=%v resident=%v warning=%v", kind, ids, resident, warning)
			}
		})
	}
}

func testExecuteActiveInput(t *testing.T, durable bool) {
	t.Helper()
	f := newExecuteInputLead(t)
	ctx := context.Background()
	lead := wsmailbox.ReplyID(f.key)
	if durable {
		// Only the lead uses the durable journal. Keep the usual external
		// fake executor so both paths perform the same keyed board commit.
		resolver := f.server.sessionResolver(f.key, builtinConfigDefaults())
		routing := json.RawMessage(`{"nodes":{"whiteboard-executor":{"*":"claude.medium"}}}`)
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, routing, wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
		f.host.Close()
		rec := f.row(t, lead)
		rec.Profile, rec.Backend, rec.Model = wsagent.LeadProfileWerk, wsagent.BackendWerk, "fixture"
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.db.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{ReplyID: lead, Backend: rec.Backend, JSON: raw}); err != nil {
			t.Fatal(err)
		}
		reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendWerk]
		reg.Backend, reg.ExecCutover = wsagent.WrapDurableBackend(f.backend), nil
		f.opts.Backends = maps.Clone(f.opts.Backends)
		f.opts.Backends[rec.Backend] = reg
		f.restart(t)
	}

	floor, _ := f.send(t, wsinbox.Entry{Parts: []string{"Open a question."}})
	call := f.execute(t, ctx, executeArgs())
	w := f.worker(t, call)
	receiveMCPResearch(t, "inline timer", f.clock.registered)
	mcpResearchText(t, w.update("plan", `<wb:topic name="design"><wb:add class="policy"><wb:title>Choose</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`), false)
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatal(got)
	}
	f.awaitSettlement(t, w)
	f.finish(t, "Opened.")

	const excerpt = "Use the original option."
	entry := wsinbox.Entry{Parts: []string{excerpt}, SentAt: 2000, Chips: []wsinbox.Chip{{ID: "1", Answer: "a"}}}
	var want []string
	var origin, prompt string
	attached := executeAttachedHolder{lead: lead, status: make(chan struct{})}
	if durable {
		origin, prompt = f.send(t, entry)
	} else {
		first, _ := f.send(t, wsinbox.Entry{Parts: []string{"Consider the options."}})
		want = append(want, first)
		dir, err := f.server.sessionInboxDir(f.key)
		if err != nil {
			t.Fatal(err)
		}
		entry.User, entry.Steer, entry.WhiteboardFirst = true, true, true
		name, _, err := wsinbox.Send(dir, entry, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		origin = (wsinbox.Record{Name: name}).ID()
		f.host.InboxChanged(lead)
		wstestutil.WaitSignal(t, "holder accepted the answer steer", f.proc.inputSent)
		f.opts.Holders = attached
	}
	want = append(want, origin)
	wstestutil.Wait(t, "accepted deliveries in the active SQLite checkpoint", func() (bool, string) {
		row := f.row(t, lead)
		s := row.BoardSidecarActive
		return row.TurnOpen == durable && s != nil && slices.Equal(s.IDs, want), fmt.Sprintf("open=%v stamp=%+v", row.TurnOpen, s)
	})
	before := f.row(t, lead)
	_, old, _ := f.host.BoardSidecarInputs(f.key)
	f.restart(t)
	f.proc = receiveMCPResearch(t, "recovered lead", f.backend.started).proc
	if durable {
		wstestutil.WaitSignal(t, "resumed journal prompt", f.proc.inputSent)
		row := f.row(t, lead)
		if row.DurableTurn == nil || row.DurableTurn.ID != before.DurableTurn.ID || !slices.Equal(f.proc.sent(), []string{prompt}) || strings.Count(prompt, excerpt) != 1 {
			t.Fatalf("different durable prompt after recovery: %q", f.proc.sent())
		}
	} else {
		wstestutil.WaitSignal(t, "matched holder inventory", attached.status)
		f.proc.events <- wsagent.Event{TurnStart: true, Replay: true, Seq: before.TurnStartSeq + 1}
		f.proc.events <- wsagent.Event{ReplayDone: true}
	}
	wstestutil.Wait(t, "active deliveries on the fresh runner", func() (bool, string) {
		ids, cell, resident := f.host.BoardSidecarInputs(f.key)
		return resident && cell != nil && cell != old && slices.Equal(ids, want), fmt.Sprintf("ids=%v resident=%v", ids, resident)
	})
	if !durable && len(f.proc.sent()) != 0 {
		t.Fatal("rejoin resent the prompt or steer")
	}

	call = f.execute(t, ctx, executeArgs())
	f.continued(t, w, call)
	f.detach(t, call, w, true)
	f.finish(t, "Dispatched.")
	if f.row(t, lead).BoardSidecarActive != nil {
		t.Fatal("settled lead retained the prior turn's delivery checkpoint")
	}
	later, _ := f.send(t, wsinbox.Entry{Parts: []string{"Actually choose B."}, SentAt: 3000, Chips: []wsinbox.Chip{{ID: "1", Answer: "b"}}})
	mcpResearchText(t, w.update("plan", `<wb:answer id="1" value="a">A</wb:answer>`), false)
	w.proc.reply(`{"plan":"done"}`)
	f.awaitSettlement(t, w)
	entries := inputEntries(t, &whiteboardFixture{s: f.server, root: f.root, key: f.key})
	if len(entries) < 2 || entries[0].InputsFloor != floor {
		t.Fatalf("missing activation floor %s: %+v", floor, entries)
	}
	answer := entries[len(entries)-1]
	if !(wswhiteboard.EntryView{Entry: answer}).OwnerAnswer() || answer.ItemID != 1 || answer.AnswerSentAt != 2000 {
		t.Fatalf("wrong answer attribution: %+v", answer)
	}
	stamps := stampList(t, answer)
	var credited []string
	for _, stamp := range stamps {
		credited = append(credited, stamp.InboxID)
	}
	if !slices.Equal(credited, want) {
		t.Fatalf("credited=%v want=%v later=%s", credited, want, later)
	}
	if s := stamps[len(stamps)-1]; s.InboxID != origin || s.SentAt != 2000 || s.Excerpt != excerpt || !slices.Equal(s.ChipIDs, []string{"1"}) {
		t.Fatalf("original answer evidence: %+v", s)
	}
	f.finish(t, "OK.")
}
