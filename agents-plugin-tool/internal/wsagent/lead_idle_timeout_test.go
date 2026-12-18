package wsagent

import (
	"fmt"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type leadIdleKeys struct {
	compactionRootKeys
	value string
}

func (k leadIdleKeys) GetOverride(session, key string) (string, bool) {
	return k.value, session == "lead" && key == wsconfig.ItemHostedLeadIdleTimeoutSeconds && k.value != ""
}

func TestLeadIdleTimeoutResolution(t *testing.T) {
	t.Parallel()
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
		t.Run(string(scope), func(t *testing.T) {
			cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
			keys := leadIdleKeys{compactionRootKeys: compactionRootKeys{root: cfg.RepoRoot}}
			r := NewRunner(Options{Config: cfg, Keys: keys})
			c := &conv{r: r}
			rec := Record{WSKey: "lead", Root: t.TempDir()}
			resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
			for _, tc := range []struct {
				value string
				want  time.Duration
			}{{"", 15 * time.Minute}, {"42", 42 * time.Second}, {"0", 0}, {"-1", 15 * time.Minute}, {"invalid", 15 * time.Minute}, {"9223372036854775807", 15 * time.Minute}} {
				if scope == wsconfig.ScopeSession {
					r.opts.Keys = leadIdleKeys{compactionRootKeys: keys.compactionRootKeys, value: tc.value}
				} else if tc.value != "" {
					if err := resolver.Set(wsconfig.ItemHostedLeadIdleTimeoutSeconds, tc.value, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
						t.Fatal(err)
					}
				}
				c.idleAfter = c.resolveLeadIdleTimeout(rec, Profile{Lead: true})
				if c.idleAfter != tc.want {
					t.Fatalf("%q: got %v want %v", tc.value, c.idleAfter, tc.want)
				}
				for _, n := range []int{0, 75} {
					if got := c.resolveLeadIdleTimeout(rec, Profile{Lead: true, IdleTimeoutSeconds: &n}); got != time.Duration(n)*time.Second {
						t.Fatalf("explicit %d: %v", n, got)
					}
				}
				if got := c.resolveLeadIdleTimeout(rec, Profile{}); got != DefaultIdleTimeout {
					t.Fatalf("worker: %v", got)
				}
			}
		})
	}
}

func TestLeadIdleTimeoutWaitsForDaemonChild(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	lead, leadHolder := h.settledLead()
	child, err := h.runner.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite,
		delegatedAuthority: true, Root: h.root, Prompt: "work", Tier: "small",
		Parent: &ParentRef{Kind: ParentLead, ReplyID: lead},
	})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(child.ID)
	h.holders.out(holder, stateLine(HarnessRunning), initLine("child-s1", "dontAsk"))
	wstestutil.Wait(t, "child running", func() (bool, string) {
		st := h.state(child.ID)
		return st.Status == StatusRunning, fmt.Sprintf("status=%s", st.Status)
	})
	c := h.runner.conv(lead)
	c.do(func() {
		if c.idleNow() {
			t.Error("running daemon child allowed auto-parking")
		}
	})
	h.holders.out(holder, recoveryWorkerReply("done")...)
	h.idle(child.ID)
	if st := h.state(child.ID); !st.Process || st.Status != StatusIdle {
		t.Fatalf("settled child state = %+v, want Process=true Status=idle", st)
	}
	// Child completion mail starts a real turn on the hosted lead; wait for
	// the holder send and settle it before checking idle eligibility.
	wstestutil.Wait(t, "lead completion mail turn", func() (bool, string) {
		inputs := h.userInputs(leadHolder)
		return len(inputs) == 2, fmt.Sprintf("userInputs=%d", len(inputs))
	})
	h.holders.out(leadHolder, replyLine("u2", "done"), resultLine(), stateLine(HarnessIdle))
	h.idle(lead)
	if st := h.state(child.ID); !st.Process {
		t.Fatalf("settled child exited before lead auto-parking: %+v", st)
	}
	c.do(func() {
		if !c.idleNow() {
			t.Error("settled child prevented auto-parking")
		}
		// Expire the real idle timer immediately after establishing eligibility.
		c.idleAfter = time.Nanosecond
		c.armIdle()
	})
	wstestutil.Wait(t, "lead auto-parking", func() (bool, string) {
		st := h.state(lead)
		return !st.Process, fmt.Sprintf("process=%v status=%s", st.Process, st.Status)
	})
}
