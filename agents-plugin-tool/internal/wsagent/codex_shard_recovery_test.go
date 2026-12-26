package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCodexShardRecoveryCredentialDrain(t *testing.T) {
	for _, cause := range []string{"sign_in", "login_failure"} {
		t.Run(cause, func(t *testing.T) {
			f := newCodexShardHarness(t)
			lead, sibling, worker := f.startLead("slot-a"), f.startLead("slot-a"), f.startWorker()
			if lead.HostPID != sibling.HostPID || lead.HostPID == worker.HostPID {
				t.Fatal("expected a sibling lead on the lead shard and the worker on its own")
			}
			var generation uint64
			if cause == "sign_in" {
				f.endTurn(lead, "")
				f.idle(lead.ReplyID)
				f.runner.AccountSignedIn(BackendCodex, "slot-a")
				generation = 1
				if !f.state(lead.ReplyID).CredentialStale {
					t.Fatal("sign-in did not mark the existing lead stale")
				}
			} else {
				f.endTurn(lead, "unauthorized")
				codexApplied(t, f.leadHarness, lead.ReplyID, lead.HolderID)
				if !loginFailure(f.leadHarness, lead.ReplyID) {
					t.Fatal("unauthorized turn did not request login")
				}
			}
			if _, err := f.runner.AuthRefresh(lead.ReplyID, authRefreshNow, 0); err != nil {
				t.Fatal(err)
			}
			fresh := f.replacement(lead, "thread/resume")
			want := []shardDrainCall{{harness: BackendCodex, slot: "slot-a", credGen: generation}}
			if got := f.host.drainCalls(); !slices.Equal(got, want) {
				t.Fatalf("drains = %+v, want %+v", got, want)
			}
			key, _ := f.host.shardKeyFor(fresh.HolderID)
			if key.CredGen != generation || fresh.HostPID == sibling.HostPID || fresh.HostPID == worker.HostPID {
				t.Fatal("refresh reused a drained shard")
			}
			for _, active := range []Record{sibling, worker} {
				if f.host.opCount("stop "+active.HolderID) != 0 || !f.turnOpen(active.ReplyID) {
					t.Fatal("refresh interrupted an active conversation")
				}
			}
			f.checkHello(sibling)
			f.checkHello(worker)
			f.endTurn(worker, "")
			eventually(t, "draining worker completed", func() bool { return len(f.mailLog.lead()) == 1 })
			assertSettledOpenTurnChild(t, f.leadHarness, f.mailLog, worker.ReplyID, TurnDone, "done "+worker.HolderID, "")
		})
	}
}

func TestCodexShardRecoveryCrashNoReplay(t *testing.T) {
	f := newCodexShardHarness(t)
	lead, sibling, worker := f.startLead("slot-a"), f.startLead("slot-a"), f.startWorker()
	if lead.HostPID != sibling.HostPID || lead.HostPID == worker.HostPID {
		t.Fatal("expected a shared lead host and a separate worker host before crash")
	}
	// Model the adapter's exit fan-out at the holder boundary.
	f.host.exit(lead.HolderID, 1)
	f.host.exit(sibling.HolderID, 1)
	f.host.exit(worker.HolderID, 1)
	eventually(t, "failed worker report", func() bool { return len(f.mailLog.lead()) == 1 })
	for _, before := range []Record{lead, sibling, worker} {
		id := before.ReplyID
		eventually(t, "crashed virtual process retired", func() bool { return !f.state(id).Process })
		f.quiesce(id)
		after := f.record(id)
		if after.HostPID != 0 || after.HolderID != "" || after.TurnOpen || after.MCPToken != "" || f.turnOpen(id) || f.state(id).Error == "" {
			t.Fatalf("crashed process still bound or missing error on %s", id)
		}
		if _, _, ok := f.runner.ResolveMCPToken(before.MCPToken); ok {
			t.Fatalf("crash left a valid bearer for %s", id)
		}
	}
	assertSettledOpenTurnChild(t, f.leadHarness, f.mailLog, worker.ReplyID, TurnFailed, "", "")
	if len(f.host.launches()) != 3 || f.host.opCount("spawn ") != 3 || f.host.opCount("launch ") != 0 {
		t.Fatalf("crash relaunched work: %v", f.host.opList())
	}
}

func TestCodexShardRecoveryRestart(t *testing.T) {
	for _, scan := range []string{"complete", "pending_worker"} {
		t.Run(scan, func(t *testing.T) {
			f := newCodexShardHarness(t)
			lead, sibling, worker := f.startLead("slot-a"), f.startLead("slot-a"), f.startWorker()
			if lead.HostPID != sibling.HostPID || lead.HostPID == worker.HostPID || worker.HolderSeq == 0 {
				t.Fatal("missing shared lead PID, separate worker PID or worker replay cursor")
			}
			f.runner.Close()
			f.host.restart()
			// The lead finishes offline. Keep the worker in flight through
			// replay, since replayDone puts a finished idle child to sleep.
			f.endTurn(lead, "")
			census := &shardCensusHolders{HolderHost: f.host}
			if scan == "pending_worker" {
				generation, _, _ := strings.Cut(strings.TrimPrefix(worker.HolderID, "gs-"), "-")
				census.setState(true, worker.HolderID, wsholder.Info{ID: generation, PID: 6301})
				f.opts.Holders = census
				f.opts.Alive = func(pid int) bool { return pid == lead.HostPID || pid == worker.HostPID || pid == 6301 }
				f.opts.heartbeat = time.Hour
			}
			f.startRunner()
			f.checkHello(lead)
			if scan == "pending_worker" {
				// A cancelled request identifies the pending recovery without
				// installing a package-global miss hook or waiting for expiry.
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				_, _, reason, attempt, transient := f.runner.ResolveMCPTokenContext(ctx, worker.MCPToken)
				if !transient || reason != "request canceled" || !strings.HasPrefix(attempt, "rec-") {
					t.Fatalf("expected pending worker token, got %q (transient %v)", reason, transient)
				}
				if len(f.mailLog.lead()) != 0 || f.record(worker.ReplyID).HolderID != worker.HolderID {
					t.Fatal("incomplete census settled the missing worker")
				}
				census.setState(false, "")
				c := f.runner.conv(worker.ReplyID)
				if c == nil || !c.do(c.heartbeat) {
					t.Fatal("worker unavailable for census recovery")
				}
			}
			f.checkHello(worker)
			for _, old := range []Record{lead, sibling, worker} {
				waitRejoinedReplayFinished(t, f.leadHarness, old.ReplyID, "replayed Codex shard output")
				codexApplied(t, f.leadHarness, old.ReplyID, old.HolderID)
				rec := f.record(old.ReplyID)
				if rec.HolderID != old.HolderID || rec.HostPID != old.HostPID || rec.MCPToken != old.MCPToken || rec.SessionID != old.SessionID {
					t.Fatalf("reattach changed holder %s to %s, pid %d to %d (token changed %v, thread changed %v)", old.HolderID, rec.HolderID, old.HostPID, rec.HostPID, rec.MCPToken != old.MCPToken, rec.SessionID != old.SessionID)
				}
				if len(f.host.acpInputs(old.HolderID, "initialize")) != 1 || len(f.host.acpInputs(old.HolderID, "turn/start")) != 1 || len(f.host.acpInputs(old.HolderID, "thread/resume")) != 0 {
					t.Fatal("reattach repeated the handshake or input")
				}
			}
			if got := ringTexts(f.ring(lead.ReplyID), wslive.RingReply); !slices.Equal(got, []string{"done " + lead.HolderID}) {
				t.Fatalf("replayed lead replies %q", got)
			}
			if !f.turnOpen(worker.ReplyID) || len(f.mailLog.lead()) != 0 {
				t.Fatal("replay settled an active worker")
			}
			f.endTurn(worker, "")
			eventually(t, "rejoined child result", func() bool { return len(f.mailLog.lead()) == 1 })
			assertSettledOpenTurnChild(t, f.leadHarness, f.mailLog, worker.ReplyID, TurnDone, "done "+worker.HolderID, "")
			if f.host.opCount("spawn ") != 3 || f.host.opCount("stop ") != 0 {
				t.Fatalf("rejoin disrupted held children: %v", f.host.opList())
			}
		})
	}
}

func TestCodexShardRecoverySerializedWakes(t *testing.T) {
	f := newCodexShardHarness(t)
	first, second := f.startLead("slot-a"), f.startLead("slot-a")
	for _, rec := range []Record{first, second} {
		f.endTurn(rec, "")
		f.idle(rec.ReplyID)
		if _, err := f.runner.Stop(rec.ReplyID); err != nil {
			t.Fatal(err)
		}
		eventually(t, "lead stopped before resume", func() bool { return !f.state(rec.ReplyID).Process })
	}
	hold := newGate(t, func() {})
	f.host.set(func() {
		answer := f.host.acp
		f.host.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
			if method == "thread/resume" && jsonAt(params, "threadId") == first.SessionID {
				hold.wait()
			}
			return answer(holder, method, params)
		}
	})
	wake := func(rec Record) {
		t.Helper()
		if _, err := f.runner.Send(rec.ReplyID, "wake"); err != nil {
			t.Fatal(err)
		}
	}
	wake(first)
	hold.awaitEntered(t)
	wake(second)
	wstestutil.Wait(t, "second wake queued behind first resume", func() (bool, string) {
		codexShardGates.mu.Lock()
		defer codexShardGates.mu.Unlock()
		refs := 0
		if entry := codexShardGates.slots["slot-a"]; entry != nil {
			refs = entry.refs
		}
		return refs == 2, fmt.Sprintf("slot-a gate references %d", refs)
	})
	other := f.startLead("slot-b")
	if launches := f.host.launches(); len(launches) != 4 || launches[3].holderID != other.HolderID {
		t.Fatal("another slot did not overtake the waiting wake")
	}
	hold.release()
	for _, rec := range []Record{first, second} {
		fresh := f.replacement(rec, "thread/resume")
		f.openTurn(fresh.ReplyID)
	}
	codexShardGates.mu.Lock()
	remaining := codexShardGates.slots["slot-a"]
	codexShardGates.mu.Unlock()
	if remaining != nil {
		t.Fatal("slot gate still held after both handshakes")
	}
}
