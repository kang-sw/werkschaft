package werk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
)

func outsideFixture(t *testing.T) (*Agent, *[]string) {
	t.Helper()
	var rows []string
	a, err := New(Config{Dir: t.TempDir(), Lead: true, Authority: AuthorityWorkdirWrite, Endpoint: &scripted{},
		Approve: func(context.Context, string, json.RawMessage) error { return nil },
		BeforeAppend: func(raw json.RawMessage) error {
			var row approvalLine
			if json.Unmarshal(raw, &row) == nil && strings.HasPrefix(row.K, "approval_") {
				rows = append(rows, row.K+":"+row.CallID)
			}
			return nil
		}})
	must(t, err)
	t.Cleanup(func() { _ = a.Close() })
	return a, &rows
}

func outsideDirect() wsfs.FileCall {
	return wsfs.FileCall{ID: "file", Tool: "fs.write", Arguments: json.RawMessage(`{"path":"outside","content":"new"}`), Authority: wsfs.AuthorityWorkdirWrite}
}

func outsideBegin(t *testing.T, a *Agent, ctx context.Context, call wsfs.FileCall, reask, explicit bool) {
	t.Helper()
	id, tool, args := call.ID, call.Tool, call.Arguments
	if call.Outer != nil {
		id, tool, args = call.Outer.ID, "do", json.RawMessage(`{"code":"outer script"}`)
	}
	end, err := a.beginMutationCall(ctx, id, tool, args, reask, explicit)
	must(t, err)
	t.Cleanup(end)
}

func outsideReloadPending(t *testing.T, a *Agent, id string) bool {
	t.Helper()
	must(t, a.Close())
	s, _, err := OpenStore(a.cfg.Dir, a.Session(), nil)
	must(t, err)
	defer s.Close()
	return s.isPendingApproval(id)
}

func TestOutsideFileDirectAlwaysPrompts(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		for _, reask := range []bool{false, true} {
			t.Run(fmt.Sprintf("explicit=%v/reask=%v", explicit, reask), func(t *testing.T) {
				a, rows := outsideFixture(t)
				call := outsideDirect()
				if reask {
					must(t, a.writeApproval("approval_pending", call.ID))
				}
				if explicit {
					must(t, a.writeApproval("approval_dispatch", call.ID))
				}
				*rows = nil
				outsideBegin(t, a, context.Background(), call, reask, explicit)
				prompts := 0
				must(t, a.ApproveOutsideFileCall(context.Background(), call, func(context.Context) error {
					prompts++
					want := []string{"approval_pending:file"}
					if reask && !explicit {
						want = nil
					}
					if !reflect.DeepEqual(*rows, want) {
						t.Fatalf("before prompt: %v want %v", *rows, want)
					}
					return nil
				}))
				want := []string{"approval_dispatch:file"}
				if !reask || explicit {
					want = append([]string{"approval_pending:file"}, want...)
				}
				if prompts != 1 || !reflect.DeepEqual(*rows, want) {
					t.Fatalf("prompts=%d barriers=%v", prompts, *rows)
				}
				must(t, a.RecordFileCall(context.Background(), call))
				if outsideReloadPending(t, a, call.ID) {
					t.Fatal("dispatched call pending")
				}
			})
		}
	}
}

func TestOutsideFileInnerGrantIsOneShot(t *testing.T) {
	a, _ := outsideFixture(t)
	ctx := context.Background()
	first, second := innerFileCall("batch", 1), innerFileCall("batch", 2)
	outsideBegin(t, a, ctx, first, true, false)
	prompts := 0
	ask := func(context.Context) error { prompts++; return nil }
	must(t, a.ApproveOutsideFileCall(ctx, first, ask))
	must(t, a.RecordFileCall(ctx, first))
	if err := a.RecordFileCall(ctx, second); err == nil || !strings.Contains(err.Error(), "needs operator approval") {
		t.Fatalf("second record: %v", err)
	}
	normal := 0
	a.cfg.Approve = func(context.Context, string, json.RawMessage) error { normal++; return nil }
	must(t, a.ApproveFileCall(ctx, second))
	if normal != 1 {
		t.Fatal("outside approval leaked to script")
	}
	must(t, a.RecordFileCall(ctx, second))
	must(t, a.ApproveOutsideFileCall(ctx, innerFileCall("batch", 3), ask))
	if prompts != 2 {
		t.Fatal("script grant skipped outside prompt")
	}
}

func TestOutsideFileRefusalStaysPending(t *testing.T) {
	for _, mode := range []string{"deny", "cancel", "read-only"} {
		t.Run(mode, func(t *testing.T) {
			a, rows := outsideFixture(t)
			call := outsideDirect()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			outsideBegin(t, a, ctx, call, false, false)
			err := a.ApproveOutsideFileCall(ctx, call, func(context.Context) error {
				switch mode {
				case "deny":
					return errors.New("denied")
				case "cancel":
					cancel()
				case "read-only":
					a.SetAuthority(AuthorityReadOnly)
				}
				return nil
			})
			if err == nil {
				t.Fatal("refusal accepted")
			}
			if a.mutationCall.approving {
				t.Fatal("approval flag leaked")
			}
			if err := a.RecordFileCall(ctx, call); err == nil {
				t.Fatal("refused call recorded")
			}
			if !reflect.DeepEqual(*rows, []string{"approval_pending:file"}) {
				t.Fatalf("barriers: %v", *rows)
			}
			if !outsideReloadPending(t, a, call.ID) {
				t.Fatal("restart lost pending approval")
			}
		})
	}
}

func TestOutsideFileRejectsInvalidAdmission(t *testing.T) {
	for _, mode := range []string{"id", "args", "recorded", "approving", "nil-ask", "nil-broker", "read-only", "cancelled", "unbound", "bad-json"} {
		t.Run(mode, func(t *testing.T) {
			a, rows := outsideFixture(t)
			call := outsideDirect()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			outsideBegin(t, a, ctx, call, false, false)
			asks := 0
			ask := func(context.Context) error { asks++; return nil }
			switch mode {
			case "id":
				call.ID = "wrong"
			case "args":
				call.Arguments = json.RawMessage(`{"path":"wrong"}`)
			case "recorded":
				a.mutationCall.recorded = true
			case "approving":
				a.mutationCall.approving = true
			case "nil-ask":
				ask = nil
			case "nil-broker":
				a.cfg.Approve = nil
			case "read-only":
				a.SetAuthority(AuthorityReadOnly)
			case "cancelled":
				cancel()
			case "unbound":
				a.mutationCall = nil
			case "bad-json":
				call.Arguments = json.RawMessage("{")
			}
			if err := a.ApproveOutsideFileCall(ctx, call, ask); err == nil {
				t.Fatal("invalid call approved")
			}
			if asks != 0 || len(*rows) != 0 {
				t.Fatalf("asks=%d rows=%v", asks, *rows)
			}
		})
	}
}

func TestOutsideFileBarrierFailuresDoNotGrant(t *testing.T) {
	for _, kind := range []string{"approval_pending", "approval_dispatch"} {
		t.Run(kind, func(t *testing.T) {
			call := outsideDirect()
			b, err := New(Config{Dir: t.TempDir(), Lead: true, Authority: AuthorityWorkdirWrite, Endpoint: &scripted{},
				Approve: func(context.Context, string, json.RawMessage) error { return nil },
				BeforeAppend: func(raw json.RawMessage) error {
					var row approvalLine
					if json.Unmarshal(raw, &row) == nil && row.K == kind {
						return errors.New("barrier failed")
					}
					return nil
				}})
			must(t, err)
			defer b.Close()
			outsideBegin(t, b, context.Background(), call, false, false)
			asks := 0
			if b.ApproveOutsideFileCall(context.Background(), call, func(context.Context) error { asks++; return nil }) == nil {
				t.Fatal("failed barrier approved")
			}
			if b.mutationCall.explicit || b.mutationCall.approving {
				t.Fatal("failed barrier retained grant")
			}
			want := 0
			if kind == "approval_dispatch" {
				want = 1
			}
			if asks != want {
				t.Fatalf("asks=%d want %d", asks, want)
			}
		})
	}
}

func TestOutsideFilePendingAndDispatchRecovery(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprintf("allow=%v", allow), func(t *testing.T) {
			a, rows := outsideFixture(t)
			call := outsideDirect()
			outsideBegin(t, a, context.Background(), call, false, false)
			err := a.ApproveOutsideFileCall(context.Background(), call, func(context.Context) error {
				// The pending barrier must already be durable when the prompt opens.
				if !reflect.DeepEqual(*rows, []string{"approval_pending:file"}) {
					t.Fatalf("prompt barriers: %v", *rows)
				}
				if !allow {
					return errors.New("process interrupted while waiting")
				}
				return nil
			})
			if (err == nil) != allow {
				t.Fatalf("approval: %v", err)
			}
			// No file intent is written: recovery must reask only the undispatched call.
			if got := outsideReloadPending(t, a, call.ID); got == allow {
				t.Fatalf("pending=%v allow=%v", got, allow)
			}
		})
	}
}

func TestOutsideFileRejectsConcurrentApproval(t *testing.T) {
	a, _ := outsideFixture(t)
	call := outsideDirect()
	ctx := context.Background()
	outsideBegin(t, a, ctx, call, false, false)
	must(t, a.ApproveOutsideFileCall(ctx, call, func(context.Context) error {
		asks := 0
		err := a.ApproveOutsideFileCall(ctx, call, func(context.Context) error { asks++; return nil })
		if err == nil || asks != 0 {
			t.Fatalf("concurrent approval: err=%v asks=%d", err, asks)
		}
		if a.RecordFileCall(ctx, call) == nil {
			t.Fatal("recorded during prompt")
		}
		return nil
	}))
	must(t, a.RecordFileCall(ctx, call))
}
