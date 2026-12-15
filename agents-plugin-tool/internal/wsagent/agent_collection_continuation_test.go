package wsagent

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercise the durable admission transaction directly so the pending assertion
// observes the committed boundary, without depending on scheduler timing.
func TestCollectionDurableHeldAdmission(t *testing.T) {
	for _, input := range []string{"child report", "exec completion", "steer", "live exec"} {
		for _, ending := range []string{"done", "failed", "closed", "timeout"} {
			t.Run(input+"/"+ending, func(t *testing.T) {
				const backend = "fixture"
				dir := t.TempDir()
				mail := &childMailRecorder{}
				r := NewRunner(Options{Dir: dir,
					SupervisorAlert: func(ParentRef, string) {},
					Backends:        map[string]BackendRegistration{backend: {ProcessKind: ProcessDurable}},
					ChildMail: func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
						_ = mail.add(recipient, env, hold)
						if hold != nil {
							hold.Enqueued()
						}
						return nil
					},
				})
				r.openDurableAgentRecords()
				t.Cleanup(r.Close)
				memberID := wsmailbox.ReplyID("member-key")
				rec := Record{ReplyID: memberID, WSKey: "member-key", Backend: backend,
					Profile: AgentWorkerProfile(backend), Root: dir, Parent: &leadParent,
					TurnOpen: true, DurableTurn: &durableTurnInput{ID: "first", Text: "work"},
				}
				sessionDir := wsdashboard.SessionDir(dir, rec.ReplyID)
				if err := os.MkdirAll(sessionDir, 0700); err != nil {
					t.Fatal(err)
				}
				c := &conv{r: r, rec: rec, dir: sessionDir, reply: "interim", settleC: make(chan struct{})}
				c.live = newLiveWriter(sessionDir, rec.WSKey, backend, r.opts.Now, r.opts.Log)
				if err := r.persistAgentRecord(sessionDir, rec); err != nil {
					t.Fatal(err)
				}
				g := r.newSpawnCollection(leadParent, CollectionTurnDone, 60)
				m := &collectionMember{group: g}
				m.enroll(rec)
				g.seal()
				// Fire the real expiry handler explicitly below; no wall-clock wait.
				g.timer.Stop()
				childParent := ParentRef{Kind: ParentConversation, ReplyID: rec.ReplyID}
				sibling := &conv{r: r, rec: Record{ReplyID: "sibling", Parent: &childParent, TurnOpen: true}}
				sibling.done = make(chan struct{})
				close(sibling.done) // no loop: off-loop release notifications must fail open
				r.convs["sibling"] = sibling
				t.Cleanup(func() { r.mu.Lock(); delete(r.convs, "sibling"); r.mu.Unlock() })
				if err := c.completeTurn(TurnDone, "", 1); err != nil {
					t.Fatal(err)
				}
				if !c.holding || len(mail.list()) != 0 || c.rec.TurnOpen || c.rec.LastTurn != nil || c.rec.Voided != 1 {
					t.Fatalf("interim was not suppressed by holding: holding=%v mail=%+v rec=%+v", c.holding, mail.list(), c.rec)
				}
				if input == "child report" {
					c.rec.Reports = []string{"first child finished"}
				}
				if input == "live exec" {
					r.ExpectExecJobs()
				}
				c.proc = &recordingMCPProcess{Process: &fakeProc{sent: make(chan string, 1)}}
				admitted, err := c.admitDurableTurn(input, nil, 2, r.opts.Now().UnixMilli(), false, input == "child report", false, false)
				if err != nil || !admitted {
					t.Fatalf("admission: %v, %v", admitted, err)
				}
				if len(mail.list()) != 0 || c.holding || !c.rec.TurnOpen || c.rec.DurableTurn == nil ||
					!strings.Contains(r.CollectionRestoreState(leadParent.ReplyID), memberID+": terminal") {
					t.Fatalf("continuation released interim: mail=%+v holding=%v turnOpen=%v state=%s", mail.list(), c.holding, c.rec.TurnOpen, r.CollectionRestoreState(leadParent.ReplyID))
				}
				if ending == "timeout" {
					g.expire()
					if r.CollectionRestoreState(leadParent.ReplyID) != "" || g.timeoutNotice == "" {
						t.Fatal("stalled continuation lost its timeout bound")
					}
					got := mail.list()
					if len(got) != 1 || got[0].recipient != leadParent.ReplyID || got[0].env.Label != wsmailbox.SystemLabel || !strings.Contains(got[0].env.Content, g.id) || !strings.Contains(got[0].env.Content, memberID) {
						t.Fatalf("timeout notice mail = %+v", got)
					}
				}
				sibling.rec.TurnOpen = false
				r.BindExecJobs(nil)
				c.turn = false
				c.reply = "terminal"
				switch ending {
				case "closed":
					c.collectionClosed()
				case "failed":
					if err := c.completeTurn(TurnFailed, "failure", 2); err != nil {
						t.Fatal(err)
					}
				default:
					if err := c.completeTurn(TurnDone, "", 2); err != nil {
						t.Fatal(err)
					}
				}
				if r.CollectionRestoreState(leadParent.ReplyID) != "" {
					t.Fatal("collection leaked after terminal outcome")
				}
				got := mail.list()
				switch ending {
				case "closed":
					if len(got) != 0 {
						t.Fatalf("closed outcome emitted unexpected mail: %+v", got)
					}
				case "failed":
					if len(got) != 1 || got[0].recipient != leadParent.ReplyID || got[0].env.From != "" || got[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+memberID ||
						got[0].env.Content != "turn failed: failure\n\nterminal" || got[0].hold == nil || got[0].hold.Held() {
						t.Fatalf("terminal failure mail = %+v", got)
					}
					if c.rec.TurnOpen || c.rec.LastTurn == nil || c.rec.LastTurn.Mark != 2 || c.rec.LastTurn.Result.Status != TurnFailed {
						t.Fatalf("durable record = %+v", c.rec)
					}
				case "timeout":
					if len(got) != 2 || got[1].recipient != leadParent.ReplyID || got[1].env.From != "" || got[1].env.ReplyTo != wsmailbox.ReplyIDPrefix+memberID ||
						got[1].env.Content != "terminal" || got[1].hold != nil {
						t.Fatalf("post-timeout terminal mail = %+v", got)
					}
					if c.rec.TurnOpen || c.rec.LastTurn == nil || c.rec.LastTurn.Mark != 2 || c.rec.LastTurn.Result.Status != TurnDone {
						t.Fatalf("durable record = %+v", c.rec)
					}
				default:
					if len(got) != 1 || got[0].recipient != leadParent.ReplyID || got[0].env.From != "" || got[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+memberID ||
						got[0].env.Content != "terminal" || got[0].hold == nil || got[0].hold.Held() {
						t.Fatalf("terminal mail = %+v", got)
					}
					if c.rec.TurnOpen || c.rec.LastTurn == nil || c.rec.LastTurn.Mark != 2 || c.rec.LastTurn.Result.Status != TurnDone {
						t.Fatalf("durable record = %+v", c.rec)
					}
				}
				// Synthetic children have no loop; do not make Runner.Close wait on one.
				r.mu.Lock()
				delete(r.convs, "sibling")
				r.mu.Unlock()
			})
		}
	}
}

func TestCollectionNativeHeldAdmission(t *testing.T) {
	for _, input := range []string{"child report", "steer"} {
		t.Run(input, func(t *testing.T) {
			h, got := agentHarness(t, nil)
			parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
			out, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
				Collect: true, Agents: []AgentBatchItem{collectionItem("orchestrate")},
			}, nil)
			if err != nil || out.Collection == nil {
				t.Fatalf("batch: %+v, %v", out, err)
			}
			member := out.Collection.Members[0]
			mp := h.backend.waitProc(t, 1)
			mp.nextSent(t)
			first, fp := h.agentRunning(h.holderOf(member), AgentSpawnRequest{Prompt: "first", Tier: "small", Authority: "read-only"})
			sibling, _ := h.agentRunning(h.holderOf(member), AgentSpawnRequest{Prompt: "sibling", Tier: "small", Authority: "read-only"})
			mp.reply("interim")
			wstestutil.Wait(t, "member idle and holding", func() (bool, string) {
				st := h.state(member)
				return st.Status == StatusIdle && st.Holding, "status=" + st.Status
			})
			// Holding is published before the interim commit; join that loop step.
			h.settledLoop(member)
			if mails := got.forRecipient(parent); len(mails) != 0 {
				t.Fatalf("interim mail emitted while holding: %+v", mails)
			}
			if rec := h.record(member); rec.TurnOpen || rec.LastTurn != nil || rec.Voided != 1 {
				t.Fatalf("interim settled record = %+v", rec)
			}
			if input == "child report" {
				fp.reply("first child report")
				mp.nextSent(t)
			} else {
				if _, err := h.runner.Send(member, "continue work"); err != nil {
					t.Fatal(err)
				}
				mp.nextSent(t)
			}
			// nextSent establishes that the successor has passed admission.
			c := h.runner.conv(member)
			c.do(func() {})
			if state := h.runner.CollectionRestoreState(parent); !strings.Contains(state, member+": terminal") {
				t.Fatalf("successor released collection: %s", state)
			}
			h.runner.conv(parent).do(func() {})
			if steered, _ := pp.steered(); len(steered) != 0 {
				t.Fatalf("interim escaped: %v", steered)
			}
			// Closing leaves no open descendant to hold the terminal member report.
			wantCloseNotices := 1
			if input == "steer" {
				wantCloseNotices = 2
			}
			for _, id := range []string{first, sibling} {
				if _, err := h.runner.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
			}
			// Acknowledge the abnormal-exit system notices steered into mp so
			// c.steered is empty when mp finishes its terminal turn.
			var notices []string
			wstestutil.Wait(t, "close notices steered into member", func() (bool, string) {
				notices, _ = mp.steered()
				return len(notices) == wantCloseNotices, "steered count not reached"
			})
			for _, s := range notices {
				mp.events <- Event{SteerAnswer: &SteerAnswer{Text: s}}
				mp.events <- Event{UserTaken: s}
			}
			c.do(func() {})
			mp.reply("terminal")
			wstestutil.Wait(t, "terminal child mail delivered", func() (bool, string) {
				steered, _ := pp.steered()
				return len(steered) == 1 && strings.Contains(steered[0], "terminal") && !strings.Contains(steered[0], "interim"), "parent steered not received"
			})
			if mails := got.forRecipient(parent); len(mails) != 1 || mails[0].env.From != "" || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+member || mails[0].env.Content != "terminal" || mails[0].hold == nil || mails[0].hold.Held() {
				t.Fatalf("parent child mail = %+v", mails)
			}
			h.settledLoop(member)
			if rec := h.record(member); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
				t.Fatalf("terminal record = %+v", rec)
			}
			if h.runner.CollectionRestoreState(parent) != "" {
				t.Fatal("terminal member leaked collection")
			}
		})
	}
}
