package wsagent

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Exercise the durable admission transaction directly so the pending assertion
// observes the committed boundary, without depending on scheduler timing.
func TestCollectionDurableHeldAdmission(t *testing.T) {
	for _, input := range []string{"child report", "exec completion", "steer", "live exec"} {
		for _, ending := range []string{"done", "failed", "closed", "timeout"} {
			t.Run(input+"/"+ending, func(t *testing.T) {
				const backend = "fixture"
				dir := t.TempDir()
				var received []TurnReport
				r := NewRunner(Options{Dir: dir,
					SupervisorAlert: func(ParentRef, string) {},
					Backends:        map[string]BackendRegistration{backend: {ProcessKind: ProcessDurable}},
					Report: func(rep TurnReport) {
						received = append(received, rep)
						if h := rep.CollectionHold(); h != nil {
							h.Enqueued()
						}
					},
				})
				r.openDurableAgentRecords()
				t.Cleanup(r.Close)
				rec := Record{ReplyID: "member", WSKey: "member-key", Backend: backend,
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
				if err := c.settleTurn(TurnDone, "", 1); err != nil {
					t.Fatal(err)
				}
				if c.heldRes == nil {
					t.Fatal("interim was not held for sibling")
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
				if len(received) != 0 || c.heldRes != nil || c.rec.HeldTurn != nil ||
					!strings.Contains(r.CollectionRestoreState(leadParent.ReplyID), "member: terminal") {
					t.Fatalf("continuation released interim: reports=%v state=%s", received, r.CollectionRestoreState(leadParent.ReplyID))
				}
				if ending == "timeout" {
					g.expire()
					if r.CollectionRestoreState(leadParent.ReplyID) != "" || g.timeoutNotice == "" {
						t.Fatal("stalled continuation lost its timeout bound")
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
					if err := c.settleTurn(TurnFailed, "failure", 2); err != nil {
						t.Fatal(err)
					}
				default:
					if err := c.settleTurn(TurnDone, "", 2); err != nil {
						t.Fatal(err)
					}
				}
				if r.CollectionRestoreState(leadParent.ReplyID) != "" {
					t.Fatal("collection leaked after terminal outcome")
				}
				if ending != "closed" && (len(received) != 1 || received[0].Result.Message != "terminal") {
					t.Fatalf("terminal report = %+v", received)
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
			h, _ := agentHarness(t, nil)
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
			eventually(t, "member held", func() bool { return h.record(member).HeldTurn != nil })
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
			if got, _ := pp.steered(); len(got) != 0 {
				t.Fatalf("interim escaped: %v", got)
			}
			// Closing leaves no open descendant to hold the terminal member report.
			for _, id := range []string{first, sibling} {
				if _, err := h.runner.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
			}
			mp.reply("terminal")
			eventually(t, "terminal report delivered", func() bool {
				got, _ := pp.steered()
				return len(got) == 1 && strings.Contains(got[0], "terminal") && !strings.Contains(got[0], "interim")
			})
			if h.runner.CollectionRestoreState(parent) != "" {
				t.Fatal("terminal member leaked collection")
			}
		})
	}
}
