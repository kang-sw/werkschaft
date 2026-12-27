package wsagent

import (
	"fmt"
	"strings"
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

// After a holder replay showed the held worker's auto init, the first live
// init past the replay target (the next turn after a daemon reload) still
// reports auto and must not kill the worker. Without that replayed auto init
// (none, or a dontAsk one), a Manual worker's live auto init is refused and
// kills the child.
func TestClaudeInitLiveAutoAfterReplayedAuto(t *testing.T) {
	t.Parallel()
	for _, replayed := range []string{"auto", "dontAsk", "none"} {
		t.Run(replayed, func(t *testing.T) {
			p, h := claudeReplayInitFixture(t, true)
			c := &claudeInitRefusalChild{}
			p.child = c
			drain := func() error {
				var fatal error
				for len(p.events) > 0 {
					if ev := <-p.events; ev.Fatal != nil && fatal == nil {
						fatal = ev.Fatal
					}
				}
				return fatal
			}
			target := uint64(0)
			if replayed != "none" {
				// Seq 2 is past skipTo but before the replay target: the runner
				// applies it, and the mapper sees it as a replayed init.
				h.event(wsholder.Event{Event: "output", Seq: 2, Stream: "stdout", Data: childInitLine(replayed, "Read")})
				target = 2
			}
			h.replayUntil(1, target)
			if err := drain(); err != nil || c.killed {
				t.Fatalf("replay: %v, killed=%v", err, c.killed)
			}
			if h.buffered(3) {
				t.Fatal("fixture: live record still counts as buffered")
			}
			h.event(wsholder.Event{Event: "output", Seq: 3, Stream: "stdout", Data: childInitLine("auto", "Read")})
			err := drain()
			if replayed == "auto" {
				if err != nil || c.killed {
					t.Fatalf("live auto init after replayed auto: %v, killed=%v", err, c.killed)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "permission mode") || !c.killed {
				t.Fatalf("live auto init after %s replay: %v, killed=%v", replayed, err, c.killed)
			}
		})
	}
}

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
