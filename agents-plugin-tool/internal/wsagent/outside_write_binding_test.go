package wsagent

import (
	"context"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
)

type outsideBindingProcess struct {
	Process
	calls chan wsfs.FileCall
}

func (p *outsideBindingProcess) approveOutsideFileCall(ctx context.Context, call wsfs.FileCall, ask func(context.Context) error) error {
	p.calls <- call
	return ask(ctx)
}

func TestOutsideWriteBindingsIdentity(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"external", "durable", "worker", "durable-without-approver"} {
		for _, identity := range []string{"lead", "child", "companion", "studio"} {
			t.Run(kind+"/"+identity, func(t *testing.T) {
				r := NewRunner(Options{Dir: t.TempDir(), Backends: BuiltinBackendRegistrations()})
				r.SetEndpoint("http://127.0.0.1:1")
				rec := Record{ReplyID: "binding", Lead: true, Backend: BackendClaude, Root: t.TempDir(), PermissionMode: "acceptEdits"}
				switch identity {
				case "child":
					rec.Parent = &leadParent
				case "companion":
					rec.CompanionRole = companionRoleBody
				case "studio":
					rec.CompanionRole = companionRoleRigStudio
				}
				c := &conv{r: r, rec: rec, dir: t.TempDir()}
				session := r.attachMCP(rec.ReplyID, "", nil, rec.Root, 0, rec.Backend)
				proc := &outsideBindingProcess{}
				switch kind {
				case "external":
					c.bindExternalLeadMCP(session, rec)
				case "durable":
					c.bindDurableMCP(session, rec, proc, PermissionWorkdirWrite)
				case "durable-without-approver":
					c.bindDurableMCP(session, rec, &recordingMCPProcess{}, PermissionWorkdirWrite)
				case "worker":
					c.bindMCPFileWrites(session, rec, PermissionWorkdirWrite)
				}
				session.Started(nil, 1)
				hello, _, ok := r.ResolveMCPToken(session.Token)
				if !ok {
					t.Fatal("bound token did not resolve")
				}
				got := hello.FileWrites != nil && hello.FileWrites.ApproveOutside != nil
				want := identity == "lead" && (kind == "external" || kind == "durable")
				if got != want {
					t.Fatalf("outside callback = %v; want %v", got, want)
				}
				if kind == "external" && hello.FileWrites != nil && hello.FileWrites.Approve != nil {
					t.Fatal("external binding acquired ordinary mutation approval")
				}
			})
		}
	}
}

func TestOutsideWriteBindingRoutesDurableApprovalOnce(t *testing.T) {
	t.Parallel()
	for _, durable := range []bool{false, true} {
		t.Run(map[bool]string{false: "external", true: "durable"}[durable], func(t *testing.T) {
			h := newLeadHarness(t).start()
			h.runner.SetEndpoint("http://127.0.0.1:1")
			id := h.lead(BackendClaude, LeadOptions{PermissionMode: "acceptEdits"}).ID
			c, rec := h.runner.conv(id), h.record(id)
			session := h.runner.attachMCP(id, "", nil, rec.Root, 0, rec.Backend)
			proc := &outsideBindingProcess{calls: make(chan wsfs.FileCall, 1)}
			if durable {
				c.bindDurableMCP(session, rec, proc, PermissionWorkdirWrite)
			} else {
				c.bindExternalLeadMCP(session, rec)
			}
			session.Started(nil, 1)
			hello, _, ok := h.runner.ResolveMCPToken(session.Token)
			if !ok || hello.FileWrites == nil || hello.FileWrites.ApproveOutside == nil {
				t.Fatal("missing outside-write binding")
			}
			ctx, cancel := context.WithCancel(context.Background())
			done, result := make(chan struct{}), make(chan error, 1)
			go func() {
				defer close(done)
				result <- hello.FileWrites.ApproveOutside(ctx, outsideWriteCall("fs.edit"), "/outside/notes.md")
			}()
			t.Cleanup(func() { cancel(); <-done })
			p := execPrompt(t, h, id)
			if durable {
				select {
				case call := <-proc.calls:
					if call.ID != "file-call" || call.Tool != "fs.edit" {
						t.Fatalf("durable route lost call: %+v", call)
					}
				default:
					t.Fatal("durable prompt bypassed the process approval barrier")
				}
			}
			if p.Tool != "ws/fs.edit" {
				t.Fatalf("prompt = %+v", p)
			}
			if _, err := h.runner.AnswerApproval(id, p.ID, true, ""); err != nil {
				t.Fatal(err)
			}
			if err := outsideWriteResult(t, result); err != nil {
				t.Fatal(err)
			}
			if len(h.state(id).Approvals) != 0 {
				t.Fatal("extra durable approval prompt remains")
			}
		})
	}
}

func TestOutsideWriteWerkLoopCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := &werkLoop{ctx: ctx}
	if err := p.approveOutsideFileCall(context.Background(), wsfs.FileCall{}, nil); err != context.Canceled {
		t.Fatalf("ended werk loop = %v", err)
	}
}
