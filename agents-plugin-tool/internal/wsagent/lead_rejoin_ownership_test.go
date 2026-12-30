package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var ownershipLeadBackends = []string{BackendClaude, BackendCodex, BackendAgy, BackendPiRPC}

// Exercise the shipped adapters and runner; only their physical holders and
// protocol peers are fake. Each fixture leaves a real, open lead turn to rejoin.
func ownershipLead(t *testing.T, backend string) (*leadHarness, string, string) {
	t.Helper()
	if backend == BackendPiRPC {
		f := newPiHostedFixture(t, true, true, false)
		return f.leadHarness, f.id, f.holder
	}
	var h *leadHarness
	bind := func(string) {}
	switch backend {
	case BackendClaude:
		h = nativeAutoLeadHarness(t)
	case BackendCodex:
		var f *codexFake
		h, f = newCodexLeadHarness(t)
		bind = func(id string) { f.replyID = id }
	case BackendAgy:
		var f *agyFake
		h, f = newAgyLeadHarness(t)
		bind = func(id string) { f.replyID = id }
	default:
		t.Fatalf("no ownership fixture for %s", backend)
	}
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	opts := LeadOptions{}
	if backend == BackendClaude {
		opts.PermissionMode = "auto"
	}
	id := h.lead(backend, opts).ID
	bind(id)
	h.send(id, "initial")
	holder := h.holder(id)
	switch backend {
	case BackendClaude:
		h.holders.out(holder, stateLine(HarnessRunning), initLine("ownership-session", "auto"))
		h.sync(id, holder)
	case BackendCodex:
		wstestutil.Wait(t, "Codex turn opened", func() (bool, string) {
			return len(codexUserInputs(h, holder)) == 1, "waiting for turn/start"
		})
	case BackendAgy:
		wstestutil.Wait(t, "agy prompt opened", func() (bool, string) {
			return len(agyPromptIDs(h, holder)) == 1, "waiting for session/prompt"
		})
	}
	h.quiesce(id)
	rec := h.runner.conv(id).record()
	if rec.MCPToken == "" || rec.MCPEnv == nil || rec.HostPID <= 0 {
		t.Fatal("fixture did not persist a holder-backed HTTP MCP launch")
	}
	return h, id, holder
}

type ownershipAttachBackend struct {
	Backend
	before func(StartSpec)
	after  func(Process) Process
	fail   bool
}

func (b ownershipAttachBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if spec.Holder == nil || spec.Holder.id == "" {
		return b.Backend.Start(ctx, spec)
	}
	if b.before != nil {
		b.before(spec)
	}
	if b.fail {
		return nil, errors.New("fixture attach failed before process installation")
	}
	p, err := b.Backend.Start(ctx, spec)
	if err == nil && b.after != nil {
		p = b.after(p)
	}
	return p, err
}

// Only used for the contradictory transport-ID case, which never admits replay.
type ownershipWrongHolder struct {
	Process
	holderProcess
}

func (p ownershipWrongHolder) HolderInfo() (string, int, bool) {
	id, pid, held := p.holderProcess.HolderInfo()
	return "foreign-" + id, pid, held
}

func ownershipWrap(h *leadHarness, backend string, b ownershipAttachBackend) {
	reg := h.opts.Backends[backend]
	b.Backend = reg.Backend
	reg.Backend = b
	h.opts.Backends[backend] = reg
}

func ownershipChangeDescriptor(t *testing.T, h *leadHarness, holder, field string) {
	t.Helper()
	h.holders.set(func() {
		held := h.holders.holders[holder]
		var meta holderSession
		if err := json.Unmarshal(held.session, &meta); err != nil {
			t.Fatal(err)
		}
		switch field {
		case "kind":
			meta.Kind = holderKindAgentWorker
		case "backend":
			meta.Backend = "another-backend"
		case "ReplyID":
			meta.ReplyID = "another-session"
		case "cwd":
			meta.Cwd = filepath.Join(h.root, "another-worktree")
		case "childPID":
			held.pid++
		case "legacy":
			meta.Backend, meta.Cwd = "", ""
			held.pid = 0
		}
		raw, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		held.session = raw
	})
}

func ownershipNoBearer(t *testing.T, h *leadHarness, token string) {
	t.Helper()
	h.runner.mu.Lock()
	registered := len(h.runner.mcpTokens) != 0 || len(h.runner.mcpTokenOf) != 0
	h.runner.mu.Unlock()
	if registered {
		t.Error("unadmitted lead published a bearer")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	hello, _, reason, _, _ := h.runner.ResolveMCPTokenContext(ctx, token)
	if reason == "" || hello.Conversation != "" {
		t.Error("unadmitted bearer resolved to an MCP hello")
	}
}

func ownershipDenied(t *testing.T, h *leadHarness, id, token string) {
	t.Helper()
	c := h.runner.conv(id)
	if !c.leadRejoinDenied() || c.execImmediate() {
		t.Error("unclassified or refused lead acquired immediate exec authority")
	}
	if immediate, err := h.runner.ExecImmediate(id); immediate || !errors.Is(err, ErrExecDenied) {
		t.Errorf("ExecImmediate: immediate=%v denied=%v", immediate, errors.Is(err, ErrExecDenied))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	grant, err := h.runner.ApproveExec(ctx, id, ExecApproval{Tool: "exec.shell", Command: "fixture"})
	if grant != 0 || !errors.Is(err, ErrExecDenied) {
		t.Errorf("ApproveExec: grant=%v denied=%v", grant, errors.Is(err, ErrExecDenied))
	}
	if len(h.state(id).Approvals) != 0 {
		t.Error("blocked exec published an approval")
	}
	ownershipNoBearer(t, h, token)
}

// Delivery runs on one joined fake-holder reader. A conversation-loop barrier
// inspects admission while that reader waits for classification.
func ownershipDeliverBeforeScan(h *leadHarness, holder string) (<-chan struct{}, <-chan struct{}) {
	entered, done := make(chan struct{}), make(chan struct{})
	h.holders.mu.Lock()
	held := h.holders.holders[holder]
	// Own the same single reader the normal Scan would create. Scan skips an
	// already attached holder, so it cannot deliver concurrently to h.event.
	held.attached, held.stream = true, h.holders.newStreamLocked()
	sinks := slices.Clone(h.holders.sinks)
	events := slices.Clone(held.ring)
	held.stream.push(func() {
		defer close(done)
		close(entered)
		for _, ev := range events {
			for _, sink := range sinks {
				sink.HolderEvent(holder, ev)
			}
		}
	})
	h.holders.mu.Unlock()
	return entered, done
}

func ownershipNoKill(t *testing.T, h *leadHarness, hp holderProcess) {
	t.Helper()
	if h.holders.opCount("stop") != 0 || hp != nil && hp.HolderKilled() {
		t.Fatalf("unowned holder was stopped or killed: %v", h.holders.opList())
	}
}

func TestLeadRejoinOwnershipClassification(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	for _, backend := range ownershipLeadBackends {
		t.Run(backend, func(t *testing.T) {
			rec := Record{Lead: true, Backend: backend, ReplyID: "lead", HolderID: "holder", HostPID: 42, Root: root}
			meta := holderSession{Kind: holderKindLead, Backend: backend, ReplyID: rec.ReplyID, Cwd: root}
			for _, tc := range []struct {
				name string
				edit func(*holderSession, *wsholder.Info, *string)
				want leadHolderOwnership
				why  string
			}{
				{"matched", func(*holderSession, *wsholder.Info, *string) {}, leadHolderMatched, "matched"},
				{"canonical-cwd", func(m *holderSession, _ *wsholder.Info, _ *string) { m.Cwd = root + string(filepath.Separator) + "." }, leadHolderMatched, "matched"},
				{"kind", func(m *holderSession, _ *wsholder.Info, _ *string) { m.Kind = holderKindAgentWorker }, leadHolderForeign, "kind"},
				{"backend", func(m *holderSession, _ *wsholder.Info, _ *string) { m.Backend = "foreign" }, leadHolderForeign, "backend"},
				{"ReplyID", func(m *holderSession, _ *wsholder.Info, _ *string) { m.ReplyID = "foreign" }, leadHolderForeign, "session"},
				{"cwd", func(m *holderSession, _ *wsholder.Info, _ *string) { m.Cwd = filepath.Join(root, "foreign") }, leadHolderForeign, "cwd"},
				{"childPID", func(_ *holderSession, i *wsholder.Info, _ *string) { i.Child.PID++ }, leadHolderForeign, "PID"},
				{"holder", func(_ *holderSession, i *wsholder.Info, _ *string) { i.ID = "foreign" }, leadHolderForeign, "holder"},
				{"transport-holder", func(_ *holderSession, _ *wsholder.Info, id *string) { *id = "foreign" }, leadHolderForeign, "holder"},
				{"legacy-backend", func(m *holderSession, _ *wsholder.Info, _ *string) { m.Backend = "" }, leadHolderIncomplete, "incomplete"},
				{"legacy-cwd", func(m *holderSession, _ *wsholder.Info, _ *string) { m.Cwd = "" }, leadHolderIncomplete, "incomplete"},
				{"legacy-child", func(_ *holderSession, i *wsholder.Info, _ *string) { i.Child = nil }, leadHolderIncomplete, "incomplete"},
				{"legacy-pid", func(_ *holderSession, i *wsholder.Info, _ *string) { i.Child.PID = 0 }, leadHolderIncomplete, "incomplete"},
				{"legacy-holder", func(_ *holderSession, i *wsholder.Info, _ *string) { i.ID = "" }, leadHolderIncomplete, "incomplete"},
				{"foreign-with-legacy-field", func(m *holderSession, _ *wsholder.Info, _ *string) { m.Backend, m.ReplyID = "", "foreign" }, leadHolderForeign, "session"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					m := meta
					info := wsholder.Info{ID: rec.HolderID, Child: &wsholder.ChildStatus{PID: rec.HostPID}}
					id := rec.HolderID
					tc.edit(&m, &info, &id)
					info.Session, _ = json.Marshal(m)
					got, why := classifyLeadHolder(rec, id, info)
					if got != tc.want || !strings.Contains(why, tc.why) {
						t.Fatalf("ownership=%v reason=%q want=%v (%s)", got, why, tc.want, tc.why)
					}
				})
			}
		})
	}
}

func TestLeadRejoinOwnershipDeadHolderRetirement(t *testing.T) {
	for _, mode := range []string{"retained-local", "foreign", "released-now-matching"} {
		t.Run(mode, func(t *testing.T) {
			r, _, rec, _ := lifecycleFixture(t)
			hosts := newFakeHolders(t)
			r.opts.Holders = hosts
			rec.Lead, rec.Parent = true, nil
			meta := holderSession{Kind: holderKindLead, Backend: rec.Backend, ReplyID: rec.ReplyID, Cwd: rec.workDir()}
			if mode == "foreign" {
				meta.ReplyID = "foreign-lead"
			}
			rec.HolderID = hosts.add(meta)
			hosts.Scan()
			listed := hosts.List().Holders
			rec.HostPID = listed[0].Child.PID
			wantOwnership := leadHolderMatched
			if mode == "foreign" {
				wantOwnership = leadHolderForeign
			}
			if got, why := classifyLeadHolder(rec, rec.HolderID, listed[0]); got != wantOwnership {
				t.Fatalf("fixture ownership=%v (%s), want=%v", got, why, wantOwnership)
			}
			if mode == "released-now-matching" {
				// Release an unclassified association first. Even a later
				// matching census must not restore explicit stop authority.
				c := &conv{r: r, id: rec.ReplyID, rec: rec, dir: wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)}
				c.beginLeadRejoin(rec)
				if released, ok := c.releaseUnadmittedLead(rec, nil); !ok || released.HolderID != "" {
					t.Fatal("unadmitted lead release did not clear its binding")
				}
			}
			closeDeadRecord(&rec, r.opts.Now(), deadCheckoutRefusal(rec.Root))
			if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
				t.Fatal(err)
			}
			r.loadClosed(rec)
			r.rememberDeadBinding(rec, rec.Root, rec.Root, deadCheckoutRefusal(rec.Root), true)
			if !r.holders.isRejected(rec.HolderID) {
				t.Fatal("retained dead binding lacks its orphan sweep fence")
			}
			if r.holders.isLeadRejected(rec.HolderID) != (mode == "released-now-matching") {
				t.Fatal("generic sweep fence changed explicit lead retirement authority")
			}
			r.finalizeDeadHolders([]Record{rec}, listed)
			wantStops := 0
			if mode == "retained-local" {
				wantStops = 1
			}
			if got := hosts.opCount("stop " + rec.HolderID); got != wantStops {
				t.Fatalf("holder stops=%d, want=%d: %v", got, wantStops, hosts.opList())
			}
			if r.holders.isLeadRejected(rec.HolderID) != (mode != "retained-local") {
				t.Fatal("foreign or release rejection was lost during retirement")
			}
			saved := lifecyclePersisted(t, r, rec.ReplyID, false)
			if saved.HolderID != "" || saved.HostPID != 0 || saved.ClosedAt == "" || len(r.deadHolderRecords()) != 0 {
				t.Fatal("retirement did not persist and forget the closed holder binding")
			}
		})
	}
}

func TestLeadRejoinOwnershipForeignNeverAdmitsOrKills(t *testing.T) {
	for _, backend := range ownershipLeadBackends {
		t.Run(backend, func(t *testing.T) {
			for _, field := range []string{"kind", "backend", "ReplyID", "cwd", "childPID", "holder"} {
				t.Run(field, func(t *testing.T) {
					h, id, holder := ownershipLead(t, backend)
					h.runner.Close()
					h.holders.restart()
					rec := h.record(id)
					beforeRing := ringTexts(h.ring(id), wslive.RingReply)
					ownershipChangeDescriptor(t, h, holder, field)
					var captured *MCPSession
					var hp holderProcess
					ownershipWrap(h, backend, ownershipAttachBackend{
						before: func(spec StartSpec) {
							captured = spec.MCPSession
							if captured == nil || captured.Started == nil {
								t.Error("attach backend did not receive a capture-only MCP session")
								return
							}
							captured.Started([]string{"PATH=/fixture"}, rec.HostPID)
							ownershipNoBearer(t, h, rec.MCPToken)
						},
						after: func(p Process) Process {
							hp = p.(holderProcess)
							if field == "holder" {
								return ownershipWrongHolder{Process: p, holderProcess: hp}
							}
							return p
						},
					})
					entered, release := h.gateScan()
					defer release()
					// Keep the oversized-output test local to this sequential test.
					previousLimit := maxLineBytes
					maxLineBytes = 1024
					defer func() { maxLineBytes = previousLimit }()
					h.holders.out(holder, replyLine("forged", "unowned-replay "+rec.MCPToken), canUseToolLine("forged-approval", "forged-tool"), strings.Repeat("x", 2048))
					h.start()
					wait(t, "ownership scan blocked", entered)
					h.quiesce(id)
					if captured == nil || hp == nil {
						t.Fatal("real backend attach did not finish before the census")
					}
					ownershipDenied(t, h, id, rec.MCPToken)
					deliveryEntered, deliveryDone := ownershipDeliverBeforeScan(h, holder)
					defer func() { release(); wait(t, "unadmitted reader joined", deliveryDone) }()
					wait(t, "unadmitted reader entered", deliveryEntered)
					h.quiesce(id)
					c := h.runner.conv(id)
					c.do(func() {
						if c.seq != rec.HolderSeq || c.events != nil || c.launchedNativeAuto || !c.replaying {
							t.Error("unclassified replay changed the conversation")
						}
					})
					if !reflect.DeepEqual(beforeRing, ringTexts(h.ring(id), wslive.RingReply)) {
						t.Error("foreign reply reached the conversation before ownership")
					}
					ownershipNoKill(t, h, hp)
					release()
					wait(t, "ownership rejoin completed", h.runner.rejoined)
					h.quiesce(id)
					c.do(func() {
						if c.proc != nil || c.events != nil || c.replaying || c.launchedNativeAuto || c.reattachedNativeAuto {
							t.Error("foreign rejection retained process, events, replay, or launch proof")
						}
						if c.rec.HolderID != "" || c.rec.HostPID != 0 || c.rec.HolderNativeAutoID != "" || c.rec.HolderNativeAutoAttestation != "" || c.rec.MCPToken != "" {
							t.Error("foreign rejection retained holder binding or bearer/proof")
						}
						if c.leadRejoin == nil || c.leadRejoin.env != nil || c.leadRejoin.record.MCPToken != "" {
							t.Error("classification retained captured credentials")
						}
					})
					if !h.runner.holders.isRejected(holder) {
						t.Error("foreign holder was not fenced against later sweeps")
					}
					ownershipDenied(t, h, id, rec.MCPToken)
					captured.Started([]string{"PATH=/late"}, rec.HostPID)
					ownershipNoBearer(t, h, rec.MCPToken)
					if _, err := h.runner.Stop(id); err != nil {
						t.Fatal(err)
					}
					h.quiesce(id)
					h.runner.Close()
					ownershipNoKill(t, h, hp)
					if strings.Contains(h.log.String(), rec.MCPToken) || strings.Contains(h.log.String(), "unowned-replay") {
						t.Error("foreign replay leaked a bearer or payload to diagnostics")
					}
				})
			}
		})
	}
}

func TestLeadRejoinAdmissionReleasesMatchedAndLegacy(t *testing.T) {
	for _, backend := range ownershipLeadBackends {
		t.Run(backend, func(t *testing.T) {
			for _, legacy := range []bool{false, true} {
				name := "matched"
				if legacy {
					name = "legacy"
				}
				t.Run(name, func(t *testing.T) {
					h, id, holder := ownershipLead(t, backend)
					h.runner.Close()
					h.holders.restart()
					rec := h.record(id)
					if legacy {
						ownershipChangeDescriptor(t, h, holder, "legacy")
					}
					var hp holderProcess
					var captured *MCPSession
					ownershipWrap(h, backend, ownershipAttachBackend{
						before: func(spec StartSpec) {
							captured = spec.MCPSession
							captured.Started([]string{"PATH=/captured"}, rec.HostPID)
							ownershipNoBearer(t, h, rec.MCPToken)
						},
						after: func(p Process) Process { hp = p.(holderProcess); return p },
					})
					entered, release := h.gateScan()
					defer release()
					h.start()
					wait(t, "classification held", entered)
					h.quiesce(id)
					ownershipDenied(t, h, id, rec.MCPToken)
					// agy.Start calls Started itself before returning its attached
					// process. That callback is still capture-only here.
					c := h.runner.conv(id)
					c.do(func() {
						if c.leadRejoin == nil || c.leadRejoin.pid < 0 || captured == nil {
							t.Error("backend did not retain the capture-only session")
						}
					})
					release()
					wait(t, "rejoin released", h.runner.rejoined)
					wstestutil.Wait(t, "admitted replay settled", func() (bool, string) {
						settled := false
						c.do(func() { settled = !c.replaying })
						return settled, "waiting for replay completion"
					})
					c.do(func() {
						want := leadHolderMatched
						if legacy {
							want = leadHolderIncomplete
						}
						if c.leadRejoin == nil || c.leadRejoin.ownership != want || c.leadRejoinDenied() || c.proc == nil || c.events == nil {
							t.Error("classification failed to release the attached path")
						}
						if legacy && (c.launchedNativeAuto || c.effectiveApprovalStrategy() != ApprovalStrategyManual) {
							t.Error("legacy identity acquired native-auto proof")
						}
						if c.leadRejoin.env != nil || c.leadRejoin.record.MCPToken != "" {
							t.Error("admitted classification retained capture credentials")
						}
					})
					ctx, cancel := wstestutil.WaitContext(t)
					defer cancel()
					hello, _, reason, _, _ := h.runner.ResolveMCPTokenContext(ctx, rec.MCPToken)
					if reason != "" || hello.Conversation != id {
						t.Errorf("admitted session did not resolve: reason=%q", reason)
					}
					if legacy && h.runner.holders.isRejected(holder) {
						t.Error("incomplete legacy identity treated as foreign")
					}
					ownershipNoKill(t, h, hp)
					if len(h.state(id).Approvals) != 0 {
						t.Error("classification itself published an approval")
					}
					if strings.Contains(h.log.String(), rec.MCPToken) {
						t.Error("classification logged the saved bearer")
					}
				})
			}
		})
	}
}

func TestLeadRejoinAdmissionFullAndBypassStillWaitForOwnership(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, id, holder := ownershipLead(t, backend)
			c := h.runner.conv(id)
			var permissionErr error
			c.do(func() {
				if backend == BackendAgy {
					permissionErr = c.update(func(rec *Record) { rec.AgyBypass = true })
					return
				}
				permissionErr = c.setPermissionLevel(PermissionFull, true, true)
			})
			if permissionErr != nil {
				t.Fatal(permissionErr)
			}
			h.quiesce(id)
			h.runner.Close()
			h.holders.restart()
			rec := h.record(id)
			ownershipChangeDescriptor(t, h, holder, "ReplyID")
			entered, release := h.gateScan()
			defer release()
			h.start()
			wait(t, "full permission held at ownership", entered)
			h.quiesce(id)
			ownershipDenied(t, h, id, rec.MCPToken)
			release()
			wait(t, "foreign full permission rejected", h.runner.rejoined)
			h.quiesce(id)
			ownershipDenied(t, h, id, rec.MCPToken)
			h.runner.Close()
			ownershipNoKill(t, h, nil)
		})
	}
}

func TestLeadRejoinOwnershipFailedAttachSettlesWithoutKill(t *testing.T) {
	for _, backend := range ownershipLeadBackends {
		t.Run(backend, func(t *testing.T) {
			for _, disposition := range []string{"foreign", "missing"} {
				t.Run(disposition, func(t *testing.T) {
					h, id, holder := ownershipLead(t, backend)
					h.runner.Close()
					h.holders.restart()
					rec := h.record(id)
					if disposition == "foreign" {
						ownershipChangeDescriptor(t, h, holder, "ReplyID")
					} else {
						h.holders.vanish(holder)
					}
					var captured *MCPSession
					ownershipWrap(h, backend, ownershipAttachBackend{fail: true, before: func(spec StartSpec) {
						captured = spec.MCPSession
						captured.Started([]string{"PATH=/failed-attach"}, rec.HostPID)
						ownershipNoBearer(t, h, rec.MCPToken)
					}})
					entered, release := h.gateScan()
					defer release()
					h.start()
					wait(t, "failed attach census blocked", entered)
					h.quiesce(id)
					c := h.runner.conv(id)
					c.do(func() {
						if c.proc != nil || !c.leadRejoinDenied() {
							t.Error("failed attach installed an admitted process")
						}
					})
					ownershipDenied(t, h, id, rec.MCPToken)
					release()
					wait(t, "failed attach census settled", h.runner.rejoined)
					h.quiesce(id)
					c.do(func() {
						if c.proc != nil || c.events != nil || c.replaying || c.rec.HolderID != "" || c.rec.HostPID != 0 {
							t.Error("failed attach left replay or holder binding wedged")
						}
					})
					if captured == nil {
						t.Fatal("failed attach did not receive its MCP capture")
					}
					captured.Started([]string{"PATH=/late-failed-attach"}, rec.HostPID)
					ownershipNoBearer(t, h, rec.MCPToken)
					if _, err := h.runner.Stop(id); err != nil {
						t.Fatal(err)
					}
					h.quiesce(id)
					h.runner.Close()
					ownershipNoKill(t, h, nil)
				})
			}
		})
	}
}

func TestLeadRejoinOwnershipCloseBeforeScanNeverKills(t *testing.T) {
	for _, backend := range ownershipLeadBackends {
		t.Run(backend, func(t *testing.T) {
			h, id, holder := ownershipLead(t, backend)
			h.runner.Close()
			h.holders.restart()
			rec := h.record(id)
			ownershipChangeDescriptor(t, h, holder, "cwd")
			entered, release := h.gateScan()
			defer release()
			h.start()
			t.Cleanup(h.holders.restart)
			wait(t, "close races ownership census", entered)
			h.quiesce(id)
			var hp holderProcess
			c := h.runner.conv(id)
			c.do(func() { hp, _ = c.proc.(holderProcess) })
			if hp == nil {
				t.Fatal("close did not race an installed unclassified transport")
			}
			if _, err := h.runner.CloseConversation(id); err != nil {
				t.Fatal(err)
			}
			if h.holders.opCount("stop") != 0 || hp.HolderKilled() {
				t.Error("close stopped unadmitted holder")
			}
			release()
			wait(t, "closed lead census settled", h.runner.rejoined)
			h.runner.Close()
			ownershipNoBearer(t, h, rec.MCPToken)
			ownershipNoKill(t, h, hp)
			if got := h.record(id); got.HolderID != "" || got.MCPToken != "" {
				t.Error("closed lead retained unadmitted binding")
			}
		})
	}
}

type ownershipDelayedHost struct {
	HolderHost
	delayed atomic.Bool
}

func (h *ownershipDelayedHost) List() wsholder.Listing {
	if h.delayed.Load() {
		return wsholder.Listing{Incomplete: true}
	}
	return h.HolderHost.List()
}

func TestLeadRejoinAdmissionLateCensusReleasesOnce(t *testing.T) {
	h, id, holder := ownershipLead(t, BackendClaude)
	h.runner.Close()
	h.holders.restart()
	rec := h.record(id)
	host := &ownershipDelayedHost{HolderHost: h.opts.Holders}
	host.delayed.Store(true)
	h.opts.Holders = host
	entered, release := h.gateScanned()
	defer release()
	h.start()
	wait(t, "transport scanned with incomplete identity census", entered)
	h.quiesce(id)
	ownershipDenied(t, h, id, rec.MCPToken)
	c := h.runner.conv(id)
	c.do(func() {
		c.checkReattach()
		if !c.replaying || c.leadRejoin.classified {
			t.Error("incomplete census classified ownership")
		}
	})
	host.delayed.Store(false)
	c.do(func() { c.checkReattach() })
	release()
	wait(t, "late census rejoin completed", h.runner.rejoined)
	wstestutil.Wait(t, "late replay settled", func() (bool, string) {
		done := false
		c.do(func() { done = !c.replaying })
		return done, "waiting for admitted replay"
	})
	c.do(func() {
		c.checkReattach()
		if c.leadRejoinDenied() || c.rec.HolderID != holder || c.proc == nil {
			t.Error("late census failed to retain admitted process")
		}
	})
	if strings.Count(h.log.String(), "lead holder ownership: matched") != 1 {
		t.Error("ownership classification was repeated or absent")
	}
	ownershipNoKill(t, h, nil)
}

func TestLeadRejoinStopWaitsForOwnership(t *testing.T) {
	for _, backend := range ownershipLeadBackends {
		t.Run(backend, func(t *testing.T) {
			for _, outcome := range []string{"matched", "legacy", "foreign"} {
				t.Run(outcome, func(t *testing.T) {
					h, id, holder := ownershipLead(t, backend)
					h.runner.Close()
					h.holders.restart()
					switch outcome {
					case "legacy":
						ownershipChangeDescriptor(t, h, holder, "legacy")
					case "foreign":
						ownershipChangeDescriptor(t, h, holder, "ReplyID")
					}
					host := &ownershipDelayedHost{HolderHost: h.opts.Holders}
					host.delayed.Store(true)
					h.opts.Holders = host
					scanEntered, releaseScan := h.gateScan()
					defer releaseScan()
					scanned, releaseScanned := h.gateScanned()
					defer releaseScanned()
					h.start()
					wait(t, "Stop races delayed ownership scan", scanEntered)
					h.quiesce(id)
					c := h.runner.conv(id)
					var hp holderProcess
					c.do(func() { hp, _ = c.proc.(holderProcess) })
					if hp == nil {
						t.Fatal("Stop did not race an installed unclassified transport")
					}
					if _, err := h.runner.Stop(id); !errors.Is(err, ErrConversationBusy) {
						t.Fatalf("Stop before scan = %v, want ErrConversationBusy", err)
					}
					ownershipNoKill(t, h, hp)
					releaseScan()
					wait(t, "Stop races incomplete ownership census", scanned)
					c.do(func() {
						c.checkReattach()
						if c.leadRejoin.classified {
							t.Error("incomplete census classified ownership")
						}
					})
					if _, err := h.runner.Stop(id); !errors.Is(err, ErrConversationBusy) {
						t.Fatalf("Stop during incomplete census = %v, want ErrConversationBusy", err)
					}
					ownershipNoKill(t, h, hp)
					host.delayed.Store(false)
					c.do(func() { c.checkReattach() })
					releaseScanned()
					wait(t, "ownership classification completed before Stop retry", h.runner.rejoined)
					wstestutil.Wait(t, "classified replay settled before Stop retry", func() (bool, string) {
						settled := false
						c.do(func() { settled = !c.replaying })
						return settled, "waiting for classified replay"
					})
					c.do(func() {
						want := leadHolderMatched
						switch outcome {
						case "legacy":
							want = leadHolderIncomplete
						case "foreign":
							want = leadHolderForeign
						}
						if !c.leadRejoin.classified || c.leadRejoin.ownership != want {
							t.Errorf("ownership = %v, want %v", c.leadRejoin.ownership, want)
						}
					})
					// Classification and replay must not execute either refused Stop.
					ownershipNoKill(t, h, hp)
					if _, err := h.runner.Stop(id); err != nil {
						t.Fatalf("explicit Stop retry after classification: %v", err)
					}
					h.quiesce(id)
					c.do(func() {
						if c.proc != nil {
							t.Error("Stop retry retained the conversation process")
						}
					})
					if outcome == "foreign" {
						h.runner.Close()
						ownershipNoKill(t, h, hp)
					} else if h.holders.opCount("stop") == 0 {
						t.Error("Stop retry did not stop the admitted holder")
					}
				})
			}
		})
	}
}
