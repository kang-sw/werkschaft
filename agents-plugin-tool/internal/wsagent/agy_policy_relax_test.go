package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAgyAuthFailuresAreTerminalAndNeverQuota(t *testing.T) {
	for _, text := range []string{"403", "HTTP 403", "status: 401", "Forbidden", "Unauthorized", "UNAUTHENTICATED", "PERMISSION_DENIED", "account suspended", "credential revoked", "authentication failed", "HTTP 403: quota access revoked"} {
		t.Run(text, func(t *testing.T) {
			if !isAuthFailureText(text) || isAgyQuotaText(text) {
				t.Fatalf("auth/quota classification: %q", text)
			}
			if got := agyModelFailureClass(text); got != "authentication/access denied" {
				t.Fatalf("class = %q", got)
			}
			h, _, got := agyWatchdogHarnessWithSilence(t, "45", "3", false)
			id, p := startAgyWatchdogTurn(t, h, true)
			m := newAgyMapper("s")
			m.promptSent("ws-p-watchdog-1")
			feedAgyWatchdogLines(m, p, agyFailureChunk("⚠ API error (attempt 1): "+text))
			wstestutil.Wait(t, "auth failure stops without waiting for a prompt response", func() (bool, string) {
				st := h.state(id)
				return !st.Process, fmt.Sprintf("process=%v status=%s", st.Process, st.Status)
			})
			mail, res := waitAgyWatchdogChildMail(t, h, got, id)
			if len(got.list()) != 1 || !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": ") || !strings.Contains(mail.env.Content, "authentication/access denied") {
				t.Fatalf("child mail: %+v (all=%+v)", mail, got.list())
			}
			if res.Status != TurnFailed || !strings.Contains(res.Error, "authentication/access denied") {
				t.Fatalf("wait result: %+v", res)
			}
			c := h.runner.conv(id)
			c.do(func() {
				if c.modelWaitRetries != 0 || c.modelWaitBackoffC != nil || c.modelWaitDrainC != nil || c.quotaFailoverSlot != "" {
					t.Error("auth failure armed recovery or failover")
				}
			})
			if st := h.state(id); st.Failure != nil {
				t.Fatalf("auth failure raised a quota alert: %+v", st.Failure)
			}
		})
	}
	for _, text := range []string{"HTTP 429 RESOURCE_EXHAUSTED", "quota exceeded", "HTTP 503 UNAVAILABLE", "line 1403", "port 4030"} {
		if isAuthFailureText(text) {
			t.Fatalf("transient/quota text classified as auth: %q", text)
		}
	}
}

func TestAgyRPCAuthErrorsCannotTriggerQuotaOrCancelledRetry(t *testing.T) {
	for _, payload := range []string{
		`{"code":403,"message":"quota unavailable"}`,
		`{"code":401,"message":"sign in again"}`,
		`{"code":7,"message":"access rejected"}`,
		`{"code":16,"message":"access rejected"}`,
		`{"code":429,"message":"quota unavailable","data":{"status":"PERMISSION_DENIED"}}`,
		`{"code":-32603,"message":"quota unavailable","data":{"code":403}}`,
		`{"code":-32603,"message":"account suspended"}`,
	} {
		t.Run(payload, func(t *testing.T) {
			h, _, got := agyWatchdogHarnessWithSilence(t, "45", "3", false)
			id, p := startAgyWatchdogTurn(t, h, true)
			c := h.runner.conv(id)
			c.do(func() { c.modelWaitCancelling = true })
			m := newAgyMapper("s")
			m.promptSent("ws-p-watchdog-1")
			feedAgyWatchdogLines(m, p, `{"jsonrpc":"2.0","id":"ws-p-watchdog-1","error":`+payload+`}`)
			mail, res := waitAgyWatchdogChildMail(t, h, got, id)
			if len(got.list()) != 1 || !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": ") || !strings.Contains(mail.env.Content, "authentication/access denied") {
				t.Fatalf("child mail: %+v (all=%+v)", mail, got.list())
			}
			if res.Status != TurnFailed || !strings.Contains(res.Error, "authentication/access denied") {
				t.Fatalf("wait result: %+v", res)
			}
			if st := h.state(id); st.Failure != nil {
				t.Fatalf("auth error became quota: %+v", st.Failure)
			}
			c.do(func() {
				if c.modelWaitRetries != 0 || c.quotaFailoverSlot != "" {
					t.Error("auth RPC retried or failed over")
				}
			})
		})
	}
	var msg acpMessage
	if err := json.Unmarshal([]byte(`{"error":{"code":429,"message":"RESOURCE_EXHAUSTED: quota exceeded"}}`), &msg); err != nil {
		t.Fatal(err)
	}
	if isACPAuthError(msg) || agyUsageLimitAlert(msg, "", 1) == nil {
		t.Fatal("429 lost its quota classification")
	}
}

func TestAgyPermissionFallbackNeverPersistsDecisions(t *testing.T) {
	t.Parallel()
	for _, allow := range []bool{true, false} {
		m := newAgyMapper("s")
		m.approvals["a"] = &acpApproval{raw: json.RawMessage(`1`), options: []acpOption{{OptionID: "always", Kind: "allow_always"}, {OptionID: "never", Kind: "reject_always"}}}
		if _, option, err := m.answerFor("a", allow); err == nil || option != "" {
			t.Fatalf("persistent answer %q, %v", option, err)
		}
	}
	m := newAgyMapper("s")
	m.ephemeral = true
	replies := &agyRun{m: m, answers: map[string]controlAnswer{}}
	m.mapLine([]byte(`{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"options":[{"optionId":"never","kind":"reject_always"}]}}`), replies)
	raw, err := json.Marshal(replies.sent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"outcome":"cancelled"`) || strings.Contains(string(raw), `"optionId"`) {
		t.Fatalf("ephemeral answer: %s", raw)
	}
}

func TestAgyAutomaticCompanionSelectionStaysConservative(t *testing.T) {
	t.Parallel()
	h := agyRoutingHarness(t)
	if got := h.runner.companionAutoHarnesses([]string{BackendAgy, BackendClaude}); !slices.Equal(got, []string{BackendClaude}) {
		t.Fatalf("auto harnesses: %v", got)
	}
	if got := h.runner.companionAutoHarnesses([]string{BackendAgy}); len(got) != 0 {
		t.Fatalf("agy-only auto: %v", got)
	}
	if got := h.runner.ResolveCompanionTier(h.config.Config, "agy.small", "small"); !got.Available || got.Harness != BackendAgy {
		t.Fatalf("manual: %+v", got)
	}
	if h.runner.opts.Backends[BackendAgy].Lifecycle.SupervisorIneligible {
		t.Fatal("supervisor selection excluded agy")
	}
}

// Existing held records admit any spawner stamp, including no stamp or parent
// binding, and rejoin rather than entering the generic restriction retirement.
func TestAgyCrossHarnessWorkerRejoinsWithoutRetirement(t *testing.T) {
	t.Parallel()
	for _, spawner := range []string{"", BackendClaude, BackendCodex} {
		t.Run("spawner-"+spawner, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, BackendAgy)
			id, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
			detachFinishedAtShutdown(h)
			h.runner.Close()
			rewriteRecord(t, h, id, func(rec *Record) { rec.SpawnerBackend = spawner })
			h.holders.restart()
			h.startAt("http://127.0.0.1:1")
			eventually(t, "cross-harness holder rejoined", func() bool {
				c := h.runner.conv(id)
				if c == nil {
					return false
				}
				ok := false
				c.do(func() { ok = c.proc != nil && !c.replaying && !c.crossHarnessRejoin })
				return ok
			})
			if h.holders.opCount("stop "+holder) != 0 {
				t.Fatal("cross-harness holder retired")
			}
			if st := h.state(id); st.Error != "" || st.Status == StatusClosed {
				t.Fatalf("state: %+v", st)
			}
		})
	}
}
