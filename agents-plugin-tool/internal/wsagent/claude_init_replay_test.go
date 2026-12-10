package wsagent

import (
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
)

func claudeReplayInitFixture(t *testing.T, ws bool) (*streamProcess, *holderChild) {
	t.Helper()
	spec := claudeSpec(t, `{"backend":"claude","tools":["Read"],"ws_tools":["tickets.query"]}`)
	spec.Ephemeral = true
	if ws {
		spec.WSMCP = &MCPCommand{Command: "ws-mcp"}
	}
	p := newStreamProcess(newClaudeMapper(spec), claudeProtocol{})
	h := &holderChild{proc: p, skipTo: 1, replaying: true}
	p.child, p.holder = h, h
	return p, h
}

func claudeReplayInitLine(tool string) []byte {
	return []byte(fmt.Sprintf(`{"type":"system","subtype":"init","tools":[%q],"permissionMode":"dontAsk","session_id":"old-session"}`, tool))
}

func TestClaudeInitHolderReplayRetiredWSTool(t *testing.T) {
	t.Parallel()
	for _, targetSet := range []bool{false, true} {
		for _, seq := range []uint64{1, 2} {
			t.Run(fmt.Sprintf("targetSet=%v/seq=%d", targetSet, seq), func(t *testing.T) {
				p, h := claudeReplayInitFixture(t, true)
				if targetSet {
					h.replayUntil(1, 2)
				}
				h.event(wsholder.Event{Event: "output", Seq: seq, Stream: "stdout", Data: claudeReplayInitLine("mcp__ws__exec_probe")})
				session := false
				for len(p.events) > 0 {
					ev := <-p.events
					if ev.Fatal != nil {
						t.Fatal(ev.Fatal)
					}
					session = session || ev.SessionID == "old-session"
				}
				if !session {
					t.Fatal("replayed init did not initialize the worker")
				}
			})
		}
	}
}

func TestClaudeInitHolderReplayPreservesAuthority(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"Bash", "Edit", "Write", "mcp__other__search"} {
		t.Run(tool, func(t *testing.T) {
			p, h := claudeReplayInitFixture(t, true)
			h.event(wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Data: claudeReplayInitLine(tool)})
			want := "launch refused: claude reports tools outside the profile: " + tool
			found := false
			for len(p.events) > 0 {
				ev := <-p.events
				if ev.Fatal != nil {
					found = true
					if ev.Fatal.Error() != want {
						t.Fatalf("got %v, want %s", ev.Fatal, want)
					}
				}
			}
			if !found {
				t.Fatal("authority violation accepted on replay")
			}
		})
	}
	// A replay cannot grant access to an unattached ws server either.
	p, h := claudeReplayInitFixture(t, false)
	h.event(wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Data: claudeReplayInitLine("mcp__ws__exec_probe")})
	if ev := <-p.events; ev.Fatal == nil {
		t.Fatalf("unattached ws tool accepted: %+v", ev)
	}
}

type claudeInitRefusalChild struct {
	child
	killed bool
}

func (c *claudeInitRefusalChild) kill() { c.killed = true }

func TestClaudeInitLiveRetiredWSToolStrict(t *testing.T) {
	t.Parallel()
	for _, holder := range []bool{false, true} {
		t.Run(fmt.Sprintf("holder=%v", holder), func(t *testing.T) {
			p, h := claudeReplayInitFixture(t, true)
			if holder {
				h.replayUntil(1, 0)
				if ev := <-p.events; !ev.ReplayDone {
					t.Fatalf("expected completed replay, got %+v", ev)
				}
			} else {
				p.holder = nil
			}
			c := &claudeInitRefusalChild{}
			p.child = c
			p.feed(claudeReplayInitLine("mcp__ws__exec_probe"), 3, false)
			ev := <-p.events
			want := "launch refused: claude reports tools outside the profile: mcp__ws__exec_probe"
			if ev.Fatal == nil || ev.Fatal.Error() != want || !c.killed {
				t.Fatalf("live init = %+v, killed=%v, want %s", ev, c.killed, want)
			}
		})
	}
}
