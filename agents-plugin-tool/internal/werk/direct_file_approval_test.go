package werk

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestDirectFileAdmissionUsesOnePrompt(t *testing.T) {
	for _, tc := range []struct {
		name, tool     string
		outside, reask bool
		level          Authority
	}{
		{"outside-write", "fs_write", true, false, AuthorityWorkdirWrite},
		{"outside-edit", "fs_edit", true, false, AuthorityWorkdirWrite},
		{"inside-write", "fs_write", false, false, AuthorityWorkdirWrite},
		{"outside-reask", "fs_write", true, true, AuthorityWorkdirWrite},
		{"read-only", "fs_write", true, false, AuthorityReadOnly},
		{"full", "fs_write", true, false, AuthorityFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(t, err)
			targetDir := root
			if tc.outside {
				targetDir, err = filepath.EvalSymlinks(t.TempDir())
				must(t, err)
			}
			target := filepath.Join(targetDir, "target")
			must(t, os.WriteFile(target, []byte("old"), 0600))
			args := map[string]any{"path": target, "content": "new"}
			if tc.tool == "fs_edit" {
				args = map[string]any{"path": target, "edits": []map[string]string{{"oldText": "old", "newText": "new"}}}
			}
			raw, err := json.Marshal(args)
			must(t, err)
			normal, outside, dispatched := 0, 0, 0
			tool := &correlatedFileFixture{}
			a, err := New(Config{Dir: root, Lead: true, Authority: tc.level, Endpoint: &scripted{}, WS: tool,
				Approve: func(context.Context, string, json.RawMessage) error { normal++; return nil }})
			must(t, err)
			defer a.Close()
			const id = "direct"
			if tc.reask {
				must(t, a.writeApproval("approval_pending", id))
			}
			tool.call = func(ctx context.Context, call wsfs.FileCall) (CallResult, error) {
				dispatched++
				call.Authority = wsfs.Authority(a.Authority())
				approved := ""
				if a.Authority() == AuthorityWorkdirWrite {
					var err error
					if tc.outside {
						err = a.ApproveOutsideFileCall(ctx, call, func(context.Context) error { outside++; return nil })
						approved = target
					} else {
						err = a.ApproveFileCall(ctx, call)
					}
					if err != nil {
						return CallResult{}, err
					}
				}
				files := wsfs.Files{Root: root, Authority: call.Authority, ApprovedOutsideTarget: approved,
					RecordMutation: func(ctx context.Context, intent wsfs.FileIntent) error {
						call.Intent = intent
						return a.RecordFileCall(ctx, call)
					}}
				var text string
				var err error
				if call.Tool == "fs.edit" {
					text, err = files.Edit(ctx, call.Arguments)
				} else {
					text, err = files.Write(ctx, call.Arguments)
				}
				return CallResult{Text: text}, err
			}
			a.append(json.RawMessage(callOf(id, tc.tool, string(raw))))
			res, failed := a.invokeMutating(ctx, map[string]toolEntry{tc.tool: {ws: tc.tool}}, functionCall{CallID: id, Name: tc.tool, Arguments: string(raw), reask: tc.reask})
			wantPrompts := 1
			if tc.level != AuthorityWorkdirWrite {
				wantPrompts = 0
			}
			if normal+outside != wantPrompts {
				t.Fatalf("normal=%d outside=%d", normal, outside)
			}
			if tc.level == AuthorityReadOnly {
				if !failed || dispatched != 0 {
					t.Fatalf("read-only dispatched=%d failed=%v", dispatched, failed)
				}
			} else if failed {
				t.Fatalf("mutation failed: %s", res.Text)
			}
			got, err := os.ReadFile(target)
			must(t, err)
			want := "new"
			if tc.level == AuthorityReadOnly {
				want = "old"
			}
			if string(got) != want {
				t.Fatalf("content=%q want %q", got, want)
			}
			must(t, a.Close())
			store, _, err := OpenStore(root, a.Session(), nil)
			must(t, err)
			defer store.Close()
			if _, ok := store.fileIntent(id); ok != (tc.level != AuthorityReadOnly) {
				t.Fatalf("intent=%v", ok)
			}
			if store.isPendingApproval(id) {
				t.Fatal("completed call pending")
			}
			data, err := os.ReadFile(segmentPath(root, a.Session()))
			must(t, err)
			var barriers []string
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				var row approvalLine
				must(t, json.Unmarshal([]byte(line), &row))
				if row.CallID == id && strings.HasPrefix(row.K, "approval_") {
					barriers = append(barriers, row.K)
				}
			}
			var wantBarriers []string
			if wantPrompts == 1 {
				wantBarriers = []string{"approval_pending", "approval_dispatch"}
			}
			if !reflect.DeepEqual(barriers, wantBarriers) {
				t.Fatalf("barriers=%v want %v", barriers, wantBarriers)
			}
		})
	}
}
