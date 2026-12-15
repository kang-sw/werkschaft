package mcp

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

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
)

const doFileBatch = `ws.fs.read({path:"seed",format:"json"});
const results = [];
try { results.push(ws.fs.write({path:"a",content:"one"})); } catch(e) { results.push(String(e)); }
try { results.push(ws.fs.edit({path:"seed",edits:[{oldText:"old",newText:"new"}]})); } catch(e) { results.push(String(e)); }
try { results.push(ws.fs.write({path:"b",content:"two"})); } catch(e) { results.push(String(e)); }
return results;`

func doFileServer(t *testing.T) (*Server, string, *FileWriteSession) {
	t.Helper()
	s, key := newParallelDoTestServer(t)
	s.conversation, s.execCutover = "bound", wsagent.BackendWerk
	binding := &FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
	s.fileWrites = binding
	mustWrite(t, s.root, "seed", "old")
	return s, key, binding
}

func runDoFileBatch(t *testing.T, s *Server, key, callID string) response {
	t.Helper()
	return s.callTool(context.Background(), doRequest(json.RawMessage("21"), "do",
		map[string]any{"session_key": key, "code": doFileBatch},
		map[string]any{mcpframe.ToolCallIDMeta: callID}))
}

func assertBatchFiles(t *testing.T, s *Server, applied bool) {
	t.Helper()
	for path, want := range map[string]string{"seed": "new", "a": "one", "b": "two"} {
		data, err := os.ReadFile(filepath.Join(s.root, path))
		if !applied {
			if path != "seed" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Errorf("refused %s = %q, %v", path, data, err)
				}
				continue
			}
			want = "old"
		}
		if err != nil || string(data) != want {
			t.Errorf("%s = %q, %v; want %q", path, data, err, want)
		}
	}
}

func TestDoFileWriteApprovalAndIdentity(t *testing.T) {
	t.Parallel()
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprintf("refused=%v", refused), func(t *testing.T) {
			s, key, binding := doFileServer(t)
			var approvals int
			var recorded []FileWriteCall
			binding.Approve = func(_ context.Context, call FileWriteCall) error {
				approvals++
				if call.ID != "call_x#2" || call.Tool != "fs.write" || call.Authority != wsfs.AuthorityWorkdirWrite ||
					call.Outer == nil || call.Outer.ID != "call_x" || call.Outer.Seq != 2 || call.Outer.Script != doFileBatch {
					t.Fatalf("approval = %+v outer=%+v", call, call.Outer)
				}
				var args map[string]any
				if err := json.Unmarshal(call.Arguments, &args); err != nil ||
					!reflect.DeepEqual(args, map[string]any{"path": "a", "content": "one"}) {
					t.Fatalf("preview = %s, %v", call.Arguments, err)
				}
				if refused {
					return errors.New("operator refused batch")
				}
				return nil
			}
			binding.Record = func(_ context.Context, call FileWriteCall) error {
				recorded = append(recorded, call)
				step := len(recorded) + 1
				if call.ID != fmt.Sprintf("call_x#%d", step) || call.Outer == nil ||
					call.Outer.ID != "call_x" || call.Outer.Seq != step || call.Outer.Script != doFileBatch ||
					call.Intent.Outcome() != "not applied" {
					t.Errorf("intent = %+v outer=%+v", call, call.Outer)
				}
				return nil
			}
			resp := runDoFileBatch(t, s, key, "call_x")
			values := doValue(t, resp).([]any)
			wantRecords := 3
			if refused {
				wantRecords = 0
			}
			if approvals != 1 || len(recorded) != wantRecords || len(values) != 3 {
				t.Fatalf("approvals=%d recorded=%d results=%v", approvals, len(recorded), values)
			}
			for _, value := range values {
				if strings.Contains(value.(string), "operator refused batch") != refused {
					t.Fatalf("per-call result = %v", value)
				}
			}
			text := doResponseText(resp)
			if refused && (strings.Count(text, " error ") != 3 || strings.Contains(strings.ToLower(text), "rollback")) {
				t.Fatalf("refusal trace = %s", text)
			}
			assertBatchFiles(t, s, !refused)

			// A new outer invocation gets its own approval, including after refusal.
			// Intent assertions above describe the first mutation of each target.
			binding.Record = nil
			_ = runDoFileBatch(t, s, key, "call_x")
			if approvals != 2 {
				t.Fatalf("approval escaped outer-call lifetime: %d", approvals)
			}
		})
	}
}

func TestDoFileWriteRecorderRequiresOuterModelIdentity(t *testing.T) {
	t.Parallel()
	s, key, binding := doFileServer(t)
	binding.Record = func(context.Context, FileWriteCall) error {
		t.Fatal("unidentified inner mutation was recorded")
		return nil
	}
	binding.Approve = func(context.Context, FileWriteCall) error {
		t.Fatal("unidentified inner mutation requested approval")
		return nil
	}
	for _, callID := range []string{"", "  "} {
		resp := runDoFileBatch(t, s, key, callID)
		for _, value := range doValue(t, resp).([]any) {
			if !strings.Contains(value.(string), "the active model call identity is required") {
				t.Fatal(value)
			}
		}
		assertBatchFiles(t, s, false)
	}
}

func TestDoFileWriteExternalAudit(t *testing.T) {
	t.Parallel()
	for _, callID := range []string{"", "call_external"} {
		t.Run("outer="+callID, func(t *testing.T) {
			s, key, binding := doFileServer(t)
			binding.PerCallAuthority = func(bool) (wsfs.Authority, func()) {
				return wsfs.AuthorityWorkdirWrite, func() {}
			}
			var events []wsaudit.Envelope
			s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
				events = append(events, ev)
				return nil
			})
			_ = doValue(t, runDoFileBatch(t, s, key, callID))
			assertBatchFiles(t, s, true)
			if len(events) != 8 {
				t.Fatalf("audit rows = %+v", events)
			}
			for i, ev := range events {
				step := i/2 + 1
				wantID := callID
				if wantID == "" {
					// The fallback shares the server sequence of the audit call ID.
					wantID = ev.CallID[:strings.LastIndex(ev.CallID, "-")]
				}
				if step == 1 {
					if _, present := ev.Meta["mutation_id"]; present {
						t.Fatalf("read has mutation identity: %+v", ev)
					}
				} else if ev.Meta["mutation_id"] != fmt.Sprintf("%s#%d", wantID, step) {
					t.Fatalf("mutation audit = %+v", ev)
				}
				if ev.Meta["step"] != step || ev.CallID != events[i/2*2].CallID ||
					(i%2 == 0 && ev.Kind != wsaudit.KindToolCall) || (i%2 == 1 && ev.Kind != wsaudit.KindToolResult) {
					t.Fatalf("audit pair = %+v", ev)
				}
			}
		})
	}
}

func TestFileWriteDirectApprovalRemainsPerCall(t *testing.T) {
	t.Parallel()
	s, _, binding := doFileServer(t)
	var approvals, records int
	binding.Approve = func(_ context.Context, call FileWriteCall) error {
		approvals++
		if call.Outer != nil || call.ID != fmt.Sprintf("direct_%d", approvals) {
			t.Fatalf("direct approval = %+v", call)
		}
		return nil
	}
	binding.Record = func(_ context.Context, call FileWriteCall) error {
		records++
		if call.Outer != nil || call.ID != fmt.Sprintf("direct_%d", records) {
			t.Fatalf("direct intent = %+v", call)
		}
		return nil
	}
	for i := 1; i <= 2; i++ {
		if text, failed := rawCorrelatedToolCall(t, s, "fs.write", fmt.Sprintf("direct_%d", i),
			map[string]any{"path": "a", "content": fmt.Sprint(i)}); failed {
			t.Fatal(text)
		}
	}
	if approvals != 2 || records != 2 {
		t.Fatalf("approvals=%d records=%d", approvals, records)
	}
}

func TestDoFileWriteLoweringWithHeldApproval(t *testing.T) {
	t.Parallel()
	for _, approve := range []bool{false, true} {
		t.Run(fmt.Sprintf("approve=%v", approve), func(t *testing.T) {
			s, key, binding := doFileServer(t)
			level := wsfs.AuthorityWorkdirWrite
			var approvals int
			binding.PerCallAuthority = func(hold bool) (wsfs.Authority, func()) {
				admitted := level
				return admitted, func() {
					if hold {
						// Lower only after the first mutation releases admission.
						level = wsfs.AuthorityReadOnly
					}
				}
			}
			if approve {
				binding.Approve = func(context.Context, FileWriteCall) error {
					approvals++
					return nil
				}
				// Approval releases admission before waiting; lower on Record
				// instead so the first approved write completes.
				binding.PerCallAuthority = func(bool) (wsfs.Authority, func()) { return level, func() {} }
				binding.Record = func(context.Context, FileWriteCall) error {
					level = wsfs.AuthorityReadOnly
					return nil
				}
			}
			values := doValue(t, runDoFileBatch(t, s, key, "lower")).([]any)
			if strings.Contains(values[0].(string), "Error") || !strings.Contains(values[1].(string), "authority") ||
				!strings.Contains(values[2].(string), "authority") || approvals != map[bool]int{false: 0, true: 1}[approve] {
				t.Fatalf("approvals=%d results=%v", approvals, values)
			}
			if data, err := os.ReadFile(filepath.Join(s.root, "a")); err != nil || string(data) != "one" {
				t.Fatalf("first mutation = %q, %v", data, err)
			}
			if data, err := os.ReadFile(filepath.Join(s.root, "seed")); err != nil || string(data) != "old" {
				t.Fatalf("refused edit = %q, %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(s.root, "b")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refused write = %v", err)
			}
		})
	}
}

func TestDoFileWriteApprovalTimerAndReacquire(t *testing.T) {
	t.Parallel()

	for _, outcome := range []string{"approved", "refused", "lowered"} {
		t.Run(outcome, func(t *testing.T) {
			var pauses, resumes, approvals, held int
			level := wsfs.AuthorityWorkdirWrite
			state := &doCallState{id: "timer", script: "preview"}
			refusal := errors.New("refused")
			binding := &FileWriteSession{
				PerCallAuthority: func(bool) (wsfs.Authority, func()) {
					held++
					return level, func() { held-- }
				},
				Approve: func(context.Context, FileWriteCall) error {
					approvals++
					if held != 0 || pauses != 1 || resumes != 0 {
						t.Fatalf("approval under hold or active timer: held=%d pauses=%d resumes=%d", held, pauses, resumes)
					}
					if outcome == "refused" {
						return refusal
					}
					if outcome == "lowered" {
						level = wsfs.AuthorityReadOnly
					}
					return nil
				},
			}
			opts := dispatchOptions{doCall: state, inner: &wsdo.CallRequest{
				PauseTimer: func() { pauses++ }, ResumeTimer: func() { resumes++ },
			}}
			for i := 0; i < 2; i++ {
				call := &FileWriteCall{}
				release, _, err := admitFileWrite(context.Background(), binding, call, opts, nil)
				if outcome == "refused" {
					if err != refusal || release != nil {
						t.Fatalf("refusal = %v", err)
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					want := wsfs.AuthorityWorkdirWrite
					if outcome == "lowered" {
						want = wsfs.AuthorityReadOnly
					}
					if call.Authority != want || held != 1 {
						t.Fatalf("reacquired call=%+v held=%d", call, held)
					}
					release()
				}
			}
			if pauses != 1 || resumes != 1 || approvals != 1 || held != 0 {
				t.Fatalf("pauses=%d resumes=%d approvals=%d held=%d", pauses, resumes, approvals, held)
			}
		})
	}
}
