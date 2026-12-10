package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func outsideWriteCall(tool string) wsfs.FileCall {
	return wsfs.FileCall{ID: "file-call", Tool: tool, Arguments: json.RawMessage(`{"content":"private-payload-秘密","edits":[{"oldText":"private-old","newText":"private-new"},{"oldText":"other-old","newText":"other-new"}]}`)}
}

func TestOutsideWriteApprovalInput(t *testing.T) {
	for _, tool := range []string{"fs.write", "fs.edit"} {
		call := outsideWriteCall(tool)
		input, desc, err := outsideWriteApprovalInput(call, "/outside/notes.md")
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"file_path": "/outside/notes.md", "tool": "ws/" + tool}
		if tool == "fs.write" {
			want["bytes"] = float64(len("private-payload-秘密"))
		} else {
			want["edits"] = float64(2)
		}
		var got map[string]any
		if err := json.Unmarshal(input, &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("preview = %s, %v; want %v", input, err, want)
		}
		for _, value := range []string{"private-payload", "private-old", "private-new", "other-old", "other-new"} {
			if strings.Contains(string(input)+desc, value) {
				t.Fatalf("preview leaks %q", value)
			}
		}
		for _, value := range []string{"ws/" + tool, "/outside/notes.md", "outside", "worktree/write roots", "one call only"} {
			if !strings.Contains(desc, value) {
				t.Fatalf("description %q lacks %q", desc, value)
			}
		}
	}
	for _, call := range []wsfs.FileCall{{Tool: "fs.write", Arguments: json.RawMessage("{")}, {Tool: "fs.read", Arguments: json.RawMessage("{}")}} {
		if _, _, err := outsideWriteApprovalInput(call, "/outside"); err == nil {
			t.Fatal("invalid preview accepted")
		}
	}
}

func askOutsideWrite(t *testing.T, c *conv, call wsfs.FileCall, target string) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done, result := make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(done)
		result <- c.approveOutsideWrite(ctx, call, target)
	}()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "outside write waiter ended", done)
	})
	return cancel, result
}

func outsideWriteResult(t *testing.T, result <-chan error) error {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case err := <-result:
		return err
	case <-timer.C:
		t.Fatal("outside write approval did not return")
		return nil
	}
}

func TestOutsideWriteApprovalOneCallAndRedactedLiveState(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id := h.lead(BackendClaude, LeadOptions{PermissionMode: "acceptEdits"}).ID
	c := h.runner.conv(id)
	target := filepath.Join(t.TempDir(), "notes.md")
	var previous string
	for i, tool := range []string{"fs.write", "fs.write", "fs.edit"} {
		call := outsideWriteCall(tool)
		_, result := askOutsideWrite(t, c, call, target)
		p := execPrompt(t, h, id)
		input, desc, _ := outsideWriteApprovalInput(call, target)
		if p.ID == previous || !strings.HasPrefix(p.ID, "fswrite-") || p.Tool != "ws/"+tool || string(p.Input) != string(input) || p.Description != desc || p.StartedAt == 0 {
			t.Fatalf("prompt = %+v; input %s", p, p.Input)
		}
		var live []byte
		c.do(func() { live, _ = json.Marshal(c.live.st.Snapshot(0)) })
		for _, secret := range []string{"private-payload", "private-old", "private-new"} {
			if strings.Contains(string(live), secret) {
				t.Fatalf("live permission state leaks %q: %s", secret, live)
			}
		}
		allow := i != 1
		if _, err := h.runner.AnswerApproval(id, p.ID, allow, "not now"); err != nil {
			t.Fatal(err)
		}
		err := outsideWriteResult(t, result)
		if allow && err != nil || !allow && (!errors.Is(err, errOutsideWriteDenied) || !strings.Contains(err.Error(), "not now")) {
			t.Fatalf("allow=%v result=%v", allow, err)
		}
		if len(h.state(id).Approvals) != 0 || len(h.record(id).Answered) != 0 {
			t.Fatal("daemon prompt remained or was persisted as answered")
		}
		if _, err := h.runner.AnswerApproval(id, p.ID, true, ""); !isConflict(err) {
			t.Fatalf("duplicate answer = %v; want 409", err)
		}
		previous = p.ID
	}
}

func TestOutsideWriteApprovalCancellationAndClose(t *testing.T) {
	t.Parallel()
	for _, closeConversation := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel", true: "close"}[closeConversation], func(t *testing.T) {
			h := newLeadHarness(t).start()
			id := h.lead(BackendClaude, LeadOptions{PermissionMode: "acceptEdits"}).ID
			c := h.runner.conv(id)
			cancel, result := askOutsideWrite(t, c, outsideWriteCall("fs.write"), "/outside/notes.md")
			p := execPrompt(t, h, id)
			if closeConversation {
				if _, err := h.runner.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
				if err := outsideWriteResult(t, result); err == nil || err.Error() != endedError(c.record()).Error() {
					t.Fatalf("closed waiter = %v", err)
				}
				return
			}
			cancel()
			if err := outsideWriteResult(t, result); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancelled waiter = %v", err)
			}
			if len(h.state(id).Approvals) != 0 {
				t.Fatal("cancelled prompt remains")
			}
			if _, err := h.runner.AnswerApproval(id, p.ID, true, ""); !isConflict(err) {
				t.Fatalf("late answer = %v; want 409", err)
			}
		})
	}
}

func TestOutsideWriteApprovalIdentity(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"worker", "child-lead", "companion", "studio"} {
		t.Run(name, func(t *testing.T) {
			h := newLeadHarness(t).start()
			id := h.lead(BackendClaude, LeadOptions{}).ID
			c := h.runner.conv(id)
			c.do(func() {
				c.setStatus(func() {
					switch name {
					case "worker":
						c.rec.Lead = false
					case "child-lead":
						c.rec.Parent = &leadParent
					case "companion":
						c.rec.CompanionRole = companionRoleBody
					case "studio":
						c.rec.CompanionRole = companionRoleRigStudio
					}
				})
			})
			_, result := askOutsideWrite(t, c, outsideWriteCall("fs.write"), "/outside")
			if err := outsideWriteResult(t, result); err == nil {
				t.Fatal("ineligible identity accepted")
			}
			if len(h.state(id).Approvals) != 0 {
				t.Fatal("ineligible identity parked a prompt")
			}
		})
	}
}

func TestOutsideWriteApprovalSurvivesDaemonSweeps(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.opts.Backends["outside-sweep"] = BackendRegistration{WorkerAutoApprove: true, ExecCutover: &ExecCutoverSupport{RejectTools: []string{"ws/fs.write"}}}
	h.start()
	id := h.lead(BackendClaude, LeadOptions{PermissionMode: "acceptEdits"}).ID
	c := h.runner.conv(id)
	_, result := askOutsideWrite(t, c, outsideWriteCall("fs.write"), "/outside/notes.md")
	p := execPrompt(t, h, id)
	if _, err := h.runner.setPermissionMode(id, "bypassPermissions", true); err != nil {
		t.Fatal(err)
	}
	var immediate bool
	c.do(func() { immediate = c.execImmediate(); c.recheckExecApprovals(); c.clearApprovals() })
	if !immediate {
		t.Fatal("fixture mode does not make exec immediate")
	}
	if got := execPrompt(t, h, id); got.ID != p.ID {
		t.Fatal("mode change or clear lost the outside prompt")
	}

	// Exercise policies that would otherwise allow/refuse this exact tool.
	// The outside waiter is established before each synchronous sweep.
	for _, sweep := range []string{"cutover", "bypass", "companion", "companion-failure"} {
		var answered, kept int
		c.do(func() {
			proc, rec, cutover := c.proc, c.rec, c.execCutover
			spy := &approvalSpy{Process: proc}
			c.proc = spy
			c.setStatus(func() { c.rec.Backend = "outside-sweep"; c.execCutover = true })
			switch sweep {
			case "cutover":
				c.rejectCutoverPending()
			case "bypass":
				c.setStatus(func() { c.rec.Lead = false })
				c.execCutover = false
				c.allowAgyBypassPending()
			case "companion", "companion-failure":
				c.setStatus(func() { c.rec.CompanionRole = companionRoleBody })
				if sweep == "companion-failure" {
					c.proc = nil
					c.setStatus(func() { c.approvals = append(c.approvals, ApprovalRequest{ID: "unanswerable", Tool: "native"}) })
				}
				c.settleCompanionPending()
			}
			answered, kept = len(spy.answered), len(c.approvals)
			c.setStatus(func() { c.rec, c.proc, c.execCutover = rec, proc, cutover })
		})
		if answered != 0 || kept != 1 {
			t.Fatalf("%s: process answers=%d approvals=%d", sweep, answered, kept)
		}
		select {
		case err := <-result:
			t.Fatalf("%s settled outside call: %v", sweep, err)
		default:
		}
	}
	if _, err := h.runner.AnswerApproval(id, p.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if err := outsideWriteResult(t, result); err != nil {
		t.Fatal(err)
	}
}
