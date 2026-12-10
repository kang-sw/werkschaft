package wsagent

import (
	"strings"
	"sync"
	"testing"
)

func TestSessionAddress(t *testing.T) {
	for _, tc := range []struct{ repo, dir, branch, id, label, want string }{
		{"/repo", "/linked", "topic", "abc", "Lead", `<ws:session-address repo="repo" branch="topic" mailbox="id:abc" label="Lead"/>`},
		{"/repo", "/linked", "", "abc", "Lead", `<ws:session-address repo="repo" mailbox="id:abc" label="Lead"/>`},
		{"", "/plain", "", "abc", "", `<ws:session-address dir="plain" mailbox="id:abc"/>`},
		{"", "/plain", "", "", "  ", `<ws:session-address dir="plain"/>`},
		{"/r&<x>", "", "", "abc", `old" & <name>`, `<ws:session-address repo="r&amp;&lt;x&gt;" mailbox="id:abc" label="old &amp; &lt;name&gt;"/>`},
	} {
		if got := SessionAddress(tc.repo, tc.dir, tc.branch, tc.id, tc.label); got != tc.want {
			t.Errorf("got %s; want %s", got, tc.want)
		}
	}
}
func TestSessionAddressAmbientDelivery(t *testing.T) {
	for _, lead := range []bool{true, false} {
		for _, steer := range []bool{true, false} {
			label, branch := "first", "develop"
			c := &conv{rec: Record{Lead: lead, Root: "/repo", ReplyID: "abc"}, r: &Runner{opts: Options{SessionAddressContext: func(string, string, string) (string, string, string) { return "/repo", branch, label }}}}
			render := func() string {
				if steer {
					return c.steerWithDirective("mail", nil)
				}
				return c.appendAmbient("turn", false)
			}
			check := func(want bool) {
				t.Helper()
				got := render()
				if strings.Contains(got, "<ws:session-address") != want {
					t.Fatalf("lead=%v steer=%v want=%v got=%s", lead, steer, want, got)
				}
			}
			check(true)
			c.compactionAmbientSettled(false)
			check(true)
			c.compactionAmbientSettled(true)
			check(false)
			label = "renamed"
			check(true)
			c.compactionAmbientSettled(true)
			check(false)
			branch = "topic"
			check(true)
			c.compactionAmbientSettled(true)
			check(false)
			c.cmpCount++
			check(true)
			c.compactionAmbientSettled(true)
			check(false)
			label = "first"
			check(true)
			c.compactionAmbientSteerQueued("unconfirmed")
			check(true)
			c.compactionAmbientSettled(false)
			render()
			c.compactionAmbientSteerQueued("accepted")
			c.compactionAmbientSteerAccepted("accepted")
			check(false)
			c.dropAmbientSteer("unconfirmed")
		}
	}
}

// These are the retained file/SQLite label values covered by the dashboard
// reload regression; serialization must keep their display-only legacy input safe.
func TestSessionAddressLegacyQuotedLabel(t *testing.T) {
	got := SessionAddress("", "/plain", "", "legacy", `Lead "A" & <B>`)
	want := `<ws:session-address dir="plain" mailbox="id:legacy" label="Lead A &amp; &lt;B&gt;"/>`
	if got != want {
		t.Fatalf("unsafe legacy address: %s", got)
	}
}

func TestSessionAddressWorkerMailSteerLiveChange(t *testing.T) {
	var mu sync.RWMutex
	branch := "develop"
	h, mail := mailHarness(t, func(o *Options) {
		o.SessionAddressContext = func(string, string, string) (string, string, string) {
			mu.RLock()
			defer mu.RUnlock()
			return "/repo", branch, "worker"
		}
	})
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "workdir-write"})
	key := h.keyOf(id)
	eventually(t, "worker mailbox watched", func() bool { return mail.watched(key) })
	mu.Lock()
	branch = "renamed-branch"
	mu.Unlock()
	mail.deliver(key, "mail after branch change")
	eventually(t, "changed identity in worker mail steer", func() bool {
		got, _ := p.steered()
		return len(got) == 1 && strings.Contains(got[0], `branch="renamed-branch"`)
	})
}
