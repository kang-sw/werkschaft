package werk

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const trimFileBody = "package a\n\nfunc A() {}\n"

// newTrimAgent opens a Werk agent over a worktree holding a.go (3 lines) and
// records every committed checkpoint line.
func newTrimAgent(t *testing.T, lead bool, hook func(context.Context, CompactionSummaryRequest) (CompactionSummaryResult, error), state func() CompactionState) (*Agent, *[]Line) {
	t.Helper()
	dir, root, session := t.TempDir(), t.TempDir(), NewSessionID()
	must(t, os.WriteFile(filepath.Join(root, "a.go"), []byte(trimFileBody), 0o600))
	var checkpoints []Line
	cfg := Config{
		Dir: dir, Root: root, Cwd: root, Session: session, Lead: lead, Model: "fixture",
		Authority: AuthorityReadOnly, Endpoint: &scripted{},
		Emit: func(line Line) {
			if line.T == LineCheckpoint {
				checkpoints = append(checkpoints, line)
			}
		},
		RereadLineCounts: func(paths []string) map[string]wscompact.LineCount {
			return wsdashboard.CountWorktreeTextLines(root, paths, wscompact.RereadLineScanBytes)
		},
		SummarizeCompaction: hook,
	}
	if state != nil {
		cfg.CompactionState = func(time.Time) CompactionState { return state() }
	}
	a, err := New(cfg)
	must(t, err)
	t.Cleanup(func() { _ = a.Close() })
	return a, &checkpoints
}

// appendReads appends a user turn that read a.go (readable) and missing.go
// (absent from the worktree).
func appendReads(a *Agent, text string) {
	a.append(userItem(text))
	a.append(json.RawMessage(callOf("read-a", "read_file", `{"path":"a.go"}`)))
	a.append(functionOutputItem("read-a", "file body"))
	a.append(json.RawMessage(callOf("read-missing", "read_file", `{"path":"missing.go"}`)))
	a.append(functionOutputItem("read-missing", "file body"))
	a.append(json.RawMessage(msgItem("done reading")))
}

func lastCheckpoint(t *testing.T, lines *[]Line) Line {
	t.Helper()
	if len(*lines) == 0 {
		t.Fatal("no checkpoint was committed")
	}
	return (*lines)[len(*lines)-1]
}

func rereadsBlock(text string) string {
	_, rest, ok := strings.Cut(text, "\n<rereads>\n")
	if !ok {
		return ""
	}
	block, _, _ := strings.Cut(rest, "</rereads>")
	return block
}

func fullProse(value string) []string {
	prose := make([]string, len(wscompact.ProseFields()))
	for i := range prose {
		prose[i] = value
	}
	return prose
}

// (2909) A hook returning valid prose is accepted without <dialog>, whatever
// its summary pass; Pass == 0 must not be mistaken for the fallback.
func TestWerkHookProseOmitsDialogRegardlessOfPass(t *testing.T) {
	for _, pass := range []int{0, 2} {
		t.Run(map[int]string{0: "pass0", 2: "pass2"}[pass], func(t *testing.T) {
			hook := func(context.Context, CompactionSummaryRequest) (CompactionSummaryResult, error) {
				return CompactionSummaryResult{Prose: fullProse("hook prose"), Link: CompactionCutLink{Pass: pass}}, nil
			}
			a, lines := newTrimAgent(t, false, hook, nil)
			appendReads(a, "hook turn")
			a.reportCompaction(context.Background(), nil)
			cp := lastCheckpoint(t, lines)
			if !strings.Contains(cp.Text, "hook prose") {
				t.Fatalf("hook prose was not accepted:\n%s", cp.Text)
			}
			for _, stale := range []string{"<dialog>", "## Dialog", "hook turn", "<rereads>"} {
				if strings.Contains(cp.Text, stale) {
					t.Fatalf("accepted hook checkpoint retained %q:\n%s", stale, cp.Text)
				}
			}
		})
	}
}

// Every route into compactFallback retains <dialog>; a worker's readable
// auto-extracted paths render as a line-count index without bodies, and the
// committed text reparses to the same paths.
func TestWerkFallbackRetainsDialogAndIndexesReadablePaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		hook func(context.Context, CompactionSummaryRequest) (CompactionSummaryResult, error)
	}{
		{"hook error", func(context.Context, CompactionSummaryRequest) (CompactionSummaryResult, error) {
			return CompactionSummaryResult{Prose: fullProse("ignored")}, errors.New("summary unavailable")
		}},
		{"hook nil prose", func(context.Context, CompactionSummaryRequest) (CompactionSummaryResult, error) {
			return CompactionSummaryResult{Link: CompactionCutLink{Pass: 1}}, nil
		}},
		{"no hook", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, lines := newTrimAgent(t, false, tc.hook, nil)
			appendReads(a, "fallback turn")
			a.reportCompaction(context.Background(), nil)
			cp := lastCheckpoint(t, lines)
			if !strings.Contains(cp.Text, "<dialog>") || !strings.Contains(cp.Text, "fallback turn") {
				t.Fatalf("fallback checkpoint lost <dialog>:\n%s", cp.Text)
			}
			if strings.Contains(cp.Text, "ignored") {
				t.Fatalf("errored hook prose was accepted:\n%s", cp.Text)
			}
			block := rereadsBlock(cp.Text)
			if !strings.Contains(block, "- a.go (3 lines)\n") || strings.Contains(block, "missing.go") || strings.Contains(cp.Text, "<file path=") || strings.Contains(cp.Text, "func A()") {
				t.Fatalf("fallback rereads = %q\n%s", block, cp.Text)
			}
			if cp.CompactionSummary == nil || !slices.Equal(cp.CompactionSummary.Reread, []string{"a.go"}) {
				t.Fatalf("structured summary paths = %+v", cp.CompactionSummary)
			}
			if parsed := wscompact.ParseCheckpointSummary(cp.Text); parsed == nil || !slices.Equal(parsed.Paths, []string{"a.go"}) {
				t.Fatalf("checkpoint reparse paths = %+v", parsed)
			}
		})
	}
}

func TestWerkLeadFallbackRetainsDialogWithoutPaths(t *testing.T) {
	a, lines := newTrimAgent(t, true, nil, nil)
	appendReads(a, "lead fallback turn")
	a.reportCompaction(context.Background(), nil)
	cp := lastCheckpoint(t, lines)
	if !strings.Contains(cp.Text, "<dialog>") || !strings.Contains(cp.Text, "lead fallback turn") {
		t.Fatalf("lead fallback lost <dialog>:\n%s", cp.Text)
	}
	if strings.Contains(cp.Text, "<rereads>") || (cp.CompactionSummary != nil && len(cp.CompactionSummary.Reread) != 0) {
		t.Fatalf("lead fallback carried reread paths:\n%s", cp.Text)
	}
}

// An explicit draft renders its reread paths as the index, without bodies or
// <dialog>, and the committed text reparses to the readable paths.
func TestWerkExplicitDraftRendersRereadIndexWithoutDialog(t *testing.T) {
	for _, lead := range []bool{true, false} {
		t.Run(map[bool]string{true: "lead", false: "worker"}[lead], func(t *testing.T) {
			a, lines := newTrimAgent(t, lead, nil, nil)
			appendReads(a, "draft turn")
			draft, _, err := wscompact.ParseLeadSummaryDraft(json.RawMessage(`{"current_work":"drafted","reread":["a.go","missing.go"]}`))
			must(t, err)
			a.reportCompaction(context.Background(), draft)
			cp := lastCheckpoint(t, lines)
			if block := rereadsBlock(cp.Text); !strings.Contains(block, "- a.go (3 lines)\n") || strings.Contains(block, "missing.go") {
				t.Fatalf("draft rereads = %q\n%s", block, cp.Text)
			}
			for _, stale := range []string{"<dialog>", "draft turn", "<file path=", "func A()"} {
				if strings.Contains(cp.Text, stale) {
					t.Fatalf("draft checkpoint retained %q:\n%s", stale, cp.Text)
				}
			}
			if parsed := wscompact.ParseCheckpointSummary(cp.Text); parsed == nil || !slices.Equal(parsed.Paths, []string{"a.go"}) {
				t.Fatalf("checkpoint reparse paths = %+v", parsed)
			}
		})
	}
}

// (2914) A zero-delta compaction right after a fallback checkpoint carries the
// prior prose and index but drops the fallback's <dialog>.
func TestWerkZeroDeltaAfterFallbackOmitsDialog(t *testing.T) {
	hookCalls := 0
	hook := func(context.Context, CompactionSummaryRequest) (CompactionSummaryResult, error) {
		hookCalls++
		return CompactionSummaryResult{}, errors.New("summary unavailable")
	}
	a, lines := newTrimAgent(t, false, hook, nil)
	appendReads(a, "fallback turn")
	a.reportCompaction(context.Background(), nil)
	first := lastCheckpoint(t, lines)
	if !strings.Contains(first.Text, "<dialog>") || hookCalls != 1 {
		t.Fatalf("expected a fallback checkpoint with <dialog> (hook calls %d):\n%s", hookCalls, first.Text)
	}
	a.reportCompaction(context.Background(), nil)
	cp := lastCheckpoint(t, lines)
	if cp.ID == first.ID || hookCalls != 1 {
		t.Fatalf("zero-delta compaction did not commit without the hook (hook calls %d)", hookCalls)
	}
	if strings.Contains(cp.Text, "<dialog>") || strings.Contains(cp.Text, "fallback turn") {
		t.Fatalf("zero-delta checkpoint retained the fallback dialog:\n%s", cp.Text)
	}
	if block := rereadsBlock(cp.Text); !strings.Contains(block, "- a.go (3 lines)\n") {
		t.Fatalf("zero-delta checkpoint lost the reread index: %q\n%s", block, cp.Text)
	}
}

// Werk checkpoints render live state only: in-flight children and running
// exec jobs when present, never finished children, and no empty sections.
func TestWerkCheckpointRendersLiveStateOnly(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state CompactionState
		want  []string
		stale []string
	}{
		{
			name:  "live",
			state: CompactionState{ChildrenInFlight: []string{"in-flight child"}, ChildrenFinished: []string{"finished child"}, ExecJobs: []string{"exec_1 · running"}},
			want:  []string{"<children>", "in-flight child", "<exec-jobs>", "exec_1 · running"},
			stale: []string{"finished child", "Child agents finished", "(none)"},
		},
		{
			name:  "finished only",
			state: CompactionState{ChildrenFinished: []string{"finished child"}},
			stale: []string{"<children>", "<exec-jobs>", "finished child", "(none)"},
		},
		{
			name:  "empty",
			stale: []string{"<children>", "<exec-jobs>", "(none)"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, lines := newTrimAgent(t, true, nil, func() CompactionState { return tc.state })
			a.append(userItem("state turn"))
			draft, _, err := wscompact.ParseLeadSummaryDraft(json.RawMessage(`{"current_work":"state check"}`))
			must(t, err)
			a.reportCompaction(context.Background(), draft)
			cp := lastCheckpoint(t, lines)
			for _, want := range tc.want {
				if !strings.Contains(cp.Text, want) {
					t.Fatalf("checkpoint missing %q:\n%s", want, cp.Text)
				}
			}
			for _, stale := range tc.stale {
				if strings.Contains(cp.Text, stale) {
					t.Fatalf("checkpoint retained %q:\n%s", stale, cp.Text)
				}
			}
		})
	}
}
