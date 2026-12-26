package wsagent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Stop only the dashboard. The next runner has no references to the old
// runner's streams, hub, token map or metadata connection.
func (f *piTestRig) detach() int {
	port := f.daemon.Endpoint().Port
	f.daemon.Close()
	f.daemon = nil
	return port
}

func (f *piTestRig) replay(r Record) {
	f.t.Helper()
	wstestutil.Wait(f.t, "reattach and replay Pi "+r.ReplyID, func() (bool, string) {
		st, err := f.runner.Get(r.ReplyID)
		_, out := f.hub.capture(r.HolderID)
		replayed := strings.Contains(out, "turn_start")
		return err == nil && st.Process && st.Status == StatusRunning && replayed, fmt.Sprintf("status=%s process=%v replayed=%v", st.Status, st.Process, replayed)
	})
	f.quiesce(r.ReplyID)
	rec := f.record(r.ReplyID)
	spawn, _ := f.hub.capture(r.HolderID)
	if len(spawn.Argv) != 0 || rec.HolderID != r.HolderID || rec.HostPID != r.HostPID || rec.SessionID != r.SessionID || !r.Lead && !rec.TurnOpen {
		f.t.Fatal("Pi rejoin lost the original process, session or turn")
	}
}

// Several workers can report to one parent, so select by sender.
func (f *piTestRig) reportsFrom(id string) []capturedChildMail {
	var out []capturedChildMail
	sender := wsmailbox.ReplyIDPrefix + id
	for _, mail := range f.got.list() {
		if mail.env.ReplyTo == sender || mail.env.From == sender {
			out = append(out, mail)
		}
	}
	return out
}

// Only the original fake child owns the in-flight turn and the bearer
// needed to finish it. A replacement child cannot complete this command.
func (f *piTestRig) finish(r Record) {
	f.t.Helper()
	if err := f.hub.Input(r.HolderID, []byte("{\"type\":\"steer\",\"id\":\"finish\"}\n"), false); err != nil {
		f.t.Fatal(err)
	}
	f.idle(r.ReplyID)
	if !r.Lead {
		wstestutil.Wait(f.t, "worker report", func() (bool, string) {
			n := len(f.reportsFrom(r.ReplyID))
			return n > 0, fmt.Sprintf("%d reports", n)
		})
		mail := f.reportsFrom(r.ReplyID)
		rec := f.record(r.ReplyID)
		if len(mail) != 1 || mail[0].recipient != leadParent.ReplyID || mail[0].env.Content != "reply-"+r.ReplyID+"-1" || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			f.t.Fatal("worker failed to deliver its own result exactly once")
		}
		return
	}
	f.checkReplies(r, 1)
}

func (f *piTestRig) checkReplies(r Record, want int) {
	f.t.Helper()
	n := 0
	for _, entry := range f.ring(r.ReplyID) {
		if entry.Kind != wslive.RingReply {
			continue
		}
		n++
		if entry.Text != fmt.Sprintf("reply-%s-%d", r.ReplyID, n) || entry.Source != fmt.Sprintf("pi-rpc/%s/%d/%d", r.SessionID, n, 2*n) {
			f.t.Fatalf("incorrect reply identity at turn %d for %s", n, r.ReplyID)
		}
	}
	if n != want {
		f.t.Fatalf("got %d lead replies, want %d", n, want)
	}
}

func (f *piTestRig) revoke(r Record) {
	f.t.Helper()
	hello, void, ok := f.runner.ResolveMCPToken(r.MCPToken)
	if !ok || hello.Conversation != r.ReplyID || hello.OwnerPID != r.HostPID || hello.Cwd != r.workDir() {
		f.t.Fatal("incorrect restored Pi MCP owner")
	}
	if _, err := f.runner.CloseConversation(r.ReplyID); err != nil {
		f.t.Fatal(err)
	}
	wstestutil.WaitSignal(f.t, "Pi MCP revoked after close", void)
	f.checkRoute(r, http.StatusUnauthorized)
}

func TestPiRPCHeldMidTurnRejoin(t *testing.T) {
	for _, role := range []string{"standard", "worker", "custom-lead"} {
		t.Run(role, func(t *testing.T) {
			f := newPiTestRig(t)
			r := f.begin(role)
			f.checkRoute(r, http.StatusOK)
			f.boot(f.detach(), r)
			f.replay(r)
			f.checkRoute(r, http.StatusOK)
			f.finish(r)
			if r.Lead {
				f.send(r.ReplyID, "second")
				f.idle(r.ReplyID)
				f.checkReplies(r, 2)
			}
			f.checkPrivacy(r)
			f.revoke(r)
		})
	}
}

func TestPiRPCRejoinRejectsCrossedHolders(t *testing.T) {
	f := newPiTestRig(t)
	records := []Record{f.begin("standard"), f.begin("worker"), f.begin("custom-lead")}
	for _, r := range records {
		f.checkRoute(r, http.StatusOK)
	}
	port := f.detach()
	store, err := wsmeta.Open(f.dir, wsmeta.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for i, r := range records {
		holder, _ := json.Marshal(records[(i+1)%len(records)].HolderID)
		if err := store.PatchRecord(ctx, r.ReplyID, map[string]json.RawMessage{"mcp_holder_id": holder}); err != nil {
			store.Close()
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	f.boot(port)
	for _, r := range records {
		f.replay(r)
		f.checkRoute(r, http.StatusUnauthorized)
		if _, _, ok := f.runner.ResolveMCPToken(r.MCPToken); ok {
			t.Fatal("crossed bearer registered on rejoin")
		}
		if r.Lead && f.record(r.ReplyID).MCPToken != "" {
			t.Fatal("stale lead bearer retained")
		}
	}
	if !strings.Contains(f.log.String(), "worker MCP rejoin: token holder mismatch") {
		t.Fatal("missing worker binding rejection")
	}
}
