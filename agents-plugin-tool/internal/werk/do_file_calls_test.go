package werk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func innerFileCall(id string, seq int) wsfs.FileCall {
	return wsfs.FileCall{
		ID: fmt.Sprintf("%s#%d", id, seq), Tool: "fs.write",
		Arguments: json.RawMessage(fmt.Sprintf("{\"path\":\"file-%d\",\"content\":\"new\"}", seq)),
		Outer:     &wsfs.FileCallOuter{ID: id, Seq: seq, Script: "outer script"},
		Authority: wsfs.AuthorityWorkdirWrite,
	}
}

func TestDoFileCallsShareApprovalAndRecordInnerIDs(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprintf("refused=%v", refused), func(t *testing.T) {
			ctx := context.Background()
			prompts := 0
			tool := &correlatedFileFixture{}
			a, err := New(Config{
				Dir: t.TempDir(), Lead: true, Authority: AuthorityWorkdirWrite, WS: tool, Endpoint: &scripted{},
				Approve: func(_ context.Context, name string, preview json.RawMessage) error {
					prompts++
					var got struct {
						Script    string
						Tool      string
						Arguments map[string]any
					}
					must(t, json.Unmarshal(preview, &got))
					if name != "fs.write" || got.Script != "outer script" || got.Tool != "fs.write" ||
						!reflect.DeepEqual(got.Arguments, map[string]any{"path": "file-2", "content": "new"}) {
						t.Errorf("approval preview: %s %s", name, preview)
					}
					if refused {
						return errors.New("operator refused")
					}
					return nil
				},
			})
			must(t, err)
			defer a.Close()
			tool.call = func(ctx context.Context, outer wsfs.FileCall) (CallResult, error) {
				if prompts != 0 {
					t.Error("outer do prompted before its first file call")
				}
				call := innerFileCall(outer.ID, 2)
				approvalErr := a.ApproveFileCall(ctx, call)
				if (approvalErr != nil) != refused {
					t.Errorf("approval = %v", approvalErr)
				}
				for seq := 2; seq <= 4; seq++ {
					call := innerFileCall(outer.ID, seq)
					call.Intent.Target = filepath.Join(a.cfg.Dir, fmt.Sprintf("file-%d", seq))
					err := a.RecordFileCall(ctx, call)
					if (err != nil) != refused {
						t.Errorf("record %d = %v", seq, err)
					}
				}
				return CallResult{}, nil
			}
			_, failed := a.invokeMutating(ctx, map[string]toolEntry{"do": {ws: "do"}},
				functionCall{CallID: "batch", Name: "do", Arguments: `{"code":"outer script"}`})
			if failed || prompts != 1 || a.mutationCall != nil {
				t.Fatalf("failed=%v prompts=%d active=%v", failed, prompts, a.mutationCall)
			}
			must(t, a.Close())
			raw, err := os.ReadFile(segmentPath(a.cfg.Dir, a.Session()))
			must(t, err)
			var rows []string
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				var row struct{ K, CallID string }
				var fields map[string]json.RawMessage
				must(t, json.Unmarshal([]byte(line), &fields))
				must(t, json.Unmarshal(fields["k"], &row.K))
				if field, ok := fields["call_id"]; ok {
					must(t, json.Unmarshal(field, &row.CallID))
					rows = append(rows, row.K+":"+row.CallID)
				}
			}
			want := []string{"approval_pending:batch#2"}
			if !refused {
				want = append(want, "approval_dispatch:batch#2", "file_intent:batch#2", "file_intent:batch#3", "file_intent:batch#4")
			}
			if !reflect.DeepEqual(rows, want) {
				t.Fatalf("barriers = %v, want %v", rows, want)
			}
		})
	}
}

func TestDoFileCallsRejectUnboundAndForgedMutations(t *testing.T) {
	ctx := context.Background()
	a, err := New(Config{Dir: t.TempDir(), Lead: true, Authority: AuthorityWorkdirWrite, Endpoint: &scripted{},
		Approve: func(context.Context, string, json.RawMessage) error { return nil },
	})
	must(t, err)
	defer a.Close()
	call := innerFileCall("batch", 2)
	reject := func(call wsfs.FileCall) {
		t.Helper()
		if a.ApproveFileCall(ctx, call) == nil || a.RecordFileCall(ctx, call) == nil {
			t.Fatalf("unbound call accepted: %+v", call)
		}
	}
	reject(call)
	end, err := a.beginMutationCall(ctx, "batch", "fs.write", call.Arguments, false, false)
	must(t, err)
	reject(call)
	end()
	live, cancel := context.WithCancel(ctx)
	defer cancel()
	end, err = a.beginMutationCall(live, "batch", "do", json.RawMessage(`{"code":"outer script"}`), false, false)
	must(t, err)
	defer end()
	wrongOuter := innerFileCall("wrong", 2)
	wrongID := innerFileCall("batch", 2)
	wrongID.ID = "batch#3"
	wrongTool := innerFileCall("batch", 2)
	wrongTool.Tool = "exec.run"
	badSeq := innerFileCall("batch", 0)
	for _, wrong := range []wsfs.FileCall{wrongOuter, wrongID, wrongTool, badSeq} {
		reject(wrong)
	}
	a.mutationCall.approving = true
	reject(call)
	a.mutationCall.approving = false
	if err := a.RecordFileCall(ctx, call); err == nil || !strings.Contains(err.Error(), "needs operator approval") {
		t.Fatalf("unapproved inner call = %v", err)
	}
	must(t, a.ApproveFileCall(ctx, call))
	must(t, a.ApproveFileCall(ctx, innerFileCall("batch", 3)))
	must(t, a.RecordFileCall(ctx, call))
	reject(call)
	if err := a.RecordExecLaunch(ctx, execjob.ModelLaunch{ID: "batch", Tool: "exec.run", JobID: "job", Arguments: json.RawMessage(`{"code":"outer script"}`)}); err == nil {
		t.Fatal("inner exec launch bound to do")
	}
	cancel()
	reject(innerFileCall("batch", 3))
}
