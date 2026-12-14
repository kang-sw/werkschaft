package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// This pool validates against the actual shipped schema, rather than the
// small permissive schema used by the ordinary supervisor fixture.
type supervisorSchemaPool struct {
	next func(EphemeralRequest) string
}

func (p supervisorSchemaPool) SupportsHarness(string) bool { return true }

func (p supervisorSchemaPool) Execute(_ context.Context, req EphemeralRequest) (string, error) {
	var schema map[string]any
	if err := json.Unmarshal(req.ResponseSchema, &schema); err != nil {
		return "", err
	}
	return validateResponseJSON(p.next(req), schema)
}

func TestSupervisorLongSchemaRepliesClampAtConsumers(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	root := os.DirFS(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	load := func(role string) SupervisorStage {
		t.Helper()
		resource, err := wsrsrc.LoadFS(root, role, "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, schema, ok := strings.Cut(resource.Body, "```json")
		if !ok {
			t.Fatal("shipped role lacks schema")
		}
		schema, _, ok = strings.Cut(schema, "```")
		if !ok || !json.Valid([]byte(strings.TrimSpace(schema))) {
			t.Fatal("shipped schema is not JSON")
		}
		return SupervisorStage{Role: role, Size: resource.Meta.Tier, SystemPrompt: resource.Body,
			Schema: json.RawMessage(strings.TrimSpace(schema))}
	}
	stages := SupervisorStages{Triage: load(SupervisorTriageRole), Alert: load(SupervisorAlertRole)}
	reason, evidence := strings.Repeat("疑", 750), strings.Repeat("証", 1350)
	var triagePrompt, alertPrompt string
	pool := supervisorSchemaPool{next: func(req EphemeralRequest) string {
		reply := supervisorReply{}
		if req.Attribution.Role == "supervisor-stage1" {
			triagePrompt = req.Prompt
			raw, _ := json.Marshal(map[string]string{"verdict": supervisorWatch, "reason": reason})
			return string(raw)
		}
		alertPrompt = req.Prompt
		reply.Verdict, reply.Evidence = supervisorIntervene, evidence
		raw, _ := json.Marshal(map[string]string{"verdict": reply.Verdict, "evidence": reply.Evidence})
		return string(raw)
	}}
	wiring := env.h.runner.supervisorWiring()
	wiring.Pool = pool
	wiring.Stages = func() (SupervisorStages, error) { return stages, nil }
	env.h.runner.SetSupervisor(wiring)
	worker, _, start := env.worker(t, extLead, "long-verdict")
	env.tick(t, start.Add(11*time.Minute))
	wantNote := "## Triage note\n" + strings.Repeat("疑", supervisorReasonCap) + "…"
	if !strings.HasPrefix(alertPrompt, triagePrompt) || !strings.HasSuffix(alertPrompt, wantNote) {
		t.Fatalf("Stage 2 note did not clip at %d runes: %s", supervisorReasonCap, alertPrompt)
	}
	alerts := env.alerts.texts()
	if len(alerts) != 1 {
		t.Fatalf("long schema reply did not immediately escalate: alerts=%q, state=%+v", alerts, env.sup(worker.ID))
	}
	wantEvidence := "Evidence: " + strings.Repeat("証", supervisorBriefCap) + "…\n"
	if !strings.Contains(alerts[0], wantEvidence) || !strings.Contains(alerts[0], "may be stuck or wasting turn budget.") ||
		!strings.HasSuffix(alerts[0], supervisorFooter) || strings.Contains(alerts[0], evidence) {
		t.Fatalf("alert evidence or wording: %s", alerts[0])
	}
}

func TestSupervisorPromptTelemetryAndProbeGates(t *testing.T) {
	t.Parallel()
	now := time.Unix(100000, 0)
	for _, tc := range []struct {
		name                       string
		authority                  PermissionLevel
		telemetry                  wslive.TurnTelemetry
		diff, untracked, commits   string
		context                    string
		wantUntracked, wantCommits int
	}{
		{"window", PermissionWorkdirWrite, wslive.TurnTelemetry{HasContextTokens: true, ContextTokens: 750, ContextWindow: 1000, ContextPercent: 75, TurnAddedTokens: 250}, "", "", "abc concrete progress", "context: 750/1000 (75.0%) (+250 this turn)", 1, 1},
		{"windowless", PermissionFull, wslive.TurnTelemetry{HasContextTokens: true, ContextTokens: 750}, "", "1 untracked:\nnew.go", "", "context: 750 tokens", 1, 0},
		{"dirty", PermissionWorkdirWrite, wslive.TurnTelemetry{}, supDiffStat, "", "", "", 1, 0},
		{"readonly", PermissionReadOnly, wslive.TurnTelemetry{}, "", "", "", "", 0, 0},
		{"unknown", "", wslive.TurnTelemetry{}, "", "", "", "", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var untrackedCalls, commitCalls int
			r := &Runner{opts: Options{Now: func() time.Time { return now }}}
			r.supervisorDiff = func(context.Context, string) string { return tc.diff }
			r.supervisorUntracked = func(context.Context, string) string { untrackedCalls++; return tc.untracked }
			r.supervisorCommits = func(_ context.Context, dir string, sec int64) string {
				commitCalls++
				if dir != "cwd" || sec != now.Add(-time.Hour).Unix() {
					t.Errorf("commit probe args=(%q,%d)", dir, sec)
				}
				return tc.commits
			}
			snap := supervisorSnapshot{rec: Record{Label: "worker", TurnStartedAt: now.Add(-time.Hour).UnixMilli()},
				cwd: "cwd", authority: tc.authority, telemetry: tc.telemetry}
			snap.telemetry.ToolBatches, snap.telemetry.ToolCallsDone, snap.telemetry.ToolCallsFailed = 7, 10, 2
			prompt := r.supervisorPrompt(context.Background(), snap)
			if !strings.Contains(prompt, "## Worker\nlabel: worker") || !strings.Contains(prompt, "turn tools: 7 batches, 12 calls (2 failed)") {
				t.Fatal(prompt)
			}
			if tc.context != "" {
				if !strings.Contains(prompt, tc.context) {
					t.Fatal(prompt)
				}
			} else if strings.Contains(prompt, "context:") {
				t.Fatal(prompt)
			}
			if tc.authority != "" {
				if !strings.Contains(prompt, "authority: "+string(tc.authority)) {
					t.Fatal(prompt)
				}
			} else if strings.Contains(prompt, "authority:") {
				t.Fatal(prompt)
			}
			if untrackedCalls != tc.wantUntracked || commitCalls != tc.wantCommits {
				t.Fatalf("probe counts untracked=%d commits=%d", untrackedCalls, commitCalls)
			}
			for heading, text := range map[string]string{"## Untracked files": tc.untracked, "## Commits this turn": tc.commits} {
				if strings.Contains(prompt, heading) != (text != "") {
					t.Fatal(prompt)
				}
			}
			if tc.diff == "" && !strings.Contains(prompt, "(no uncommitted changes, or unavailable)") {
				t.Fatal(prompt)
			}
			if strings.Contains(prompt, "## Running background exec jobs") {
				t.Fatal(prompt)
			}
		})
	}
}

type supervisorExecList struct {
	*fakeExecJobs
	views []execjob.HostedView
	owner string
}

func (s *supervisorExecList) List(owner string) ([]execjob.HostedView, int) {
	s.owner = owner
	return s.views, 0
}

func TestSupervisorSnapshotResidentAuthorityTelemetryAndExec(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	worker, _, start := env.worker(t, extLead, "snapshot")
	c, r := env.h.runner.conv(worker.ID), env.h.runner
	now := start.Add(time.Hour)
	env.nowMu.Lock()
	env.now = now
	env.nowMu.Unlock()
	tokens := int64(900)
	c.do(func() {
		c.inputMu.Lock()
		defer c.inputMu.Unlock()
		c.mu.Lock()
		defer c.mu.Unlock()
		_, _ = c.live.st.Apply(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 1000}}, now.UnixMilli())
		c.live.st.RecordDoSubCall("call", "", "read", "a.go", now.Add(-time.Second).UnixMilli(), now.UnixMilli(), false)
	})
	src := &supervisorExecList{fakeExecJobs: newFakeExecJobs()}
	src.views = append(src.views, execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: "terminal", State: execjob.HostedExited}})
	for i := range 12 {
		src.views = append(src.views, execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: fmt.Sprintf("job%d", i), State: execjob.HostedRunning,
			Command: "  build\nall  ", StartedAt: now.Add(-3 * time.Second).UnixMilli()}})
	}
	src.views[2].Command, src.views[2].Argv, src.views[2].StartedAt = " \n ", []string{"go", "test", "./..."}, 0
	src.views[3].StartedAt = now.Add(time.Minute).UnixMilli()
	src.views[4].Command = strings.Repeat("界", 300)
	// Bind just the resident source: lifecycle reconsideration is unrelated.
	var jobs ExecJobs = src
	r.exec.src.Store(&jobs)
	// Snapshot remains entirely resident even when the permission file is invalid.
	if err := os.WriteFile(filepath.Join(c.dir, "permission.json"), []byte("invalid JSON"), 0600); err != nil {
		t.Fatal(err)
	}
	permissionSelections.Delete(c.dir)
	t.Cleanup(func() { permissionSelections.Delete(c.dir) })
	for _, tc := range []struct {
		name string
		slot *permissionSelection
		def  *Profile
		want PermissionLevel
	}{
		{"explicit", &permissionSelection{loaded: true, explicit: true, level: PermissionFull}, &Profile{Tools: []string{"Read"}}, PermissionFull},
		{"legacy", nil, &Profile{Tools: []string{"Read", "Write"}}, PermissionWorkdirWrite},
		{"read-only", &permissionSelection{}, &Profile{Tools: []string{"Read"}}, PermissionReadOnly},
		{"selection error", &permissionSelection{loaded: true, explicit: true, level: PermissionFull, err: errors.New("bad selection")}, &Profile{Tools: []string{"Read"}}, PermissionReadOnly},
		{"implicit", &permissionSelection{loaded: true, level: PermissionFull}, nil, ""},
		{"unknown", nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			permissionSelections.Delete(c.dir)
			if tc.slot != nil {
				permissionSelections.Store(c.dir, tc.slot)
			}
			c.do(func() { c.mu.Lock(); c.rec.ResolvedDefinition = tc.def; c.mu.Unlock() })
			snap, ok := c.superviseSnapshot(start.UnixMilli())
			if !ok || snap.authority != tc.want {
				t.Fatalf("snapshot=%+v, valid=%v", snap, ok)
			}
			if snap.telemetry.ContextTokens != tokens || snap.telemetry.ToolBatches != 1 || snap.telemetry.ToolCallsDone != 1 {
				t.Fatalf("telemetry=%+v", snap.telemetry)
			}
			if src.owner != worker.ID || len(snap.execJobs) != supervisorExecJobsMax || snap.execJobs[0].id != "job0" || snap.execJobs[1].command != "go test ./..." {
				t.Fatalf("exec snapshot=%+v owner=%q", snap.execJobs, src.owner)
			}
			prompt := r.supervisorPrompt(context.Background(), snap)
			for _, want := range []string{"## Running background exec jobs", "- job0 (3s): build all", "- job1 (unknown): go test ./...", "- job2 (0s): build all",
				strings.Repeat("界", supervisorArgsCap) + "…"} {
				if !strings.Contains(prompt, want) {
					t.Fatalf("missing %q: %s", want, prompt)
				}
			}
			if strings.Contains(prompt, "terminal") || strings.Contains(prompt, "- job10") {
				t.Fatal(prompt)
			}
			if tc.slot == nil {
				if _, exists := permissionSelections.Load(c.dir); exists {
					t.Fatal("snapshot inserted permission slot")
				}
			}
		})
	}

	if _, ok := c.superviseSnapshot(start.Add(time.Second).UnixMilli()); ok {
		t.Fatal("stale turn snapshot accepted")
	}
}

func TestSupervisorPromptLatestMailBeyondTailAndFullArgsPreview(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	release := wslive.PinRing(dir)
	t.Cleanup(func() { _ = release(); wslive.DropRing(dir) })
	if _, err := wslive.ReadRing(dir); err != nil {
		t.Fatal(err)
	}
	entries := []wslive.RingEntry{{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "parent", Title: "earlier instruction"}}
	for range supervisorRingTail + 1 {
		entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply, Text: "progress"})
	}
	if err := wslive.AppendRing(dir, entries); err != nil {
		t.Fatal(err)
	}
	preview := strings.Repeat("界", 200)
	r := &Runner{opts: Options{Now: time.Now}, supervisorDiff: func(context.Context, string) string { return "" }}
	snap := supervisorSnapshot{ringDir: dir, authority: PermissionReadOnly,
		rec: Record{TurnStartedAt: time.Now().Add(-time.Hour).UnixMilli()},
		gap: &wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{{CallArgs: []wslive.ToolCallArgs{{Name: "read", ArgsPreview: preview}}}}}}
	prompt := r.supervisorPrompt(context.Background(), snap)
	timeline, gap, mail := strings.Index(prompt, "## Turn timeline"), strings.Index(prompt, "## Running tool calls"), strings.Index(prompt, "## Latest mail")
	if timeline < 0 || gap <= timeline || mail <= gap || !strings.Contains(prompt, "recv parent: earlier instruction") ||
		!strings.Contains(prompt, preview+" [running") || strings.Contains(prompt, "…") || utf8.RuneCountInString(preview) != 200 {
		t.Fatal(prompt)
	}
}

func supervisorGit(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"--no-optional-locks", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestSupervisorDefaultUntrackedAndCommits(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	supervisorGit(t, dir, nil, "init")
	for i := range 25 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%02d", i)), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	untracked := defaultSupervisorUntracked(context.Background(), dir)
	if !strings.HasPrefix(untracked, "25 untracked:\n") || !strings.Contains(untracked, "... (5 more)") ||
		strings.Contains(untracked, "file-20") || strings.Count(untracked, "\nfile-") != supervisorUntrackedMax {
		t.Fatal(untracked)
	}
	// Captured output is independently bounded even for long file names.
	for i := range 60 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d-%s", i, strings.Repeat("x", 90))), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := defaultSupervisorUntracked(context.Background(), dir); !strings.Contains(got, "(untracked list truncated)") {
		t.Fatal(got)
	}
	supervisorGit(t, dir, nil, "add", ".")
	commit := func(subject, date string) {
		t.Helper()
		supervisorGit(t, dir, []string{"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date},
			"-c", "user.name=Test", "-c", "user.email=test@example.test", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", subject)
	}
	commit("before-turn", "2026-01-01T10:00:00Z")
	commit("during-turn", "2026-01-01T12:00:00Z")
	cutoff := time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC).Unix()
	got := defaultSupervisorCommits(context.Background(), dir, cutoff)
	if !strings.Contains(got, "during-turn") || strings.Contains(got, "before-turn") {
		t.Fatal(got)
	}
	if got := defaultSupervisorCommits(context.Background(), dir, cutoff+2*3600); got != "" {
		t.Fatal(got)
	}
	for _, probe := range []func(context.Context, string) string{defaultSupervisorDiff, defaultSupervisorUntracked} {
		if got := probe(context.Background(), ""); got != "" {
			t.Fatal(got)
		}
	}
}

func TestSupervisorResidentSnapshotAndPromptZeroFileIO(t *testing.T) {
	now := time.Unix(100000, 0)
	dir := t.TempDir()
	// An invalid sidecar makes an accidental disk read distinguishable.
	if err := os.WriteFile(filepath.Join(dir, "permission.json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, metadata := range []bool{false, true} {
		t.Run(fmt.Sprintf("metadata=%v", metadata), func(t *testing.T) {
			r := &Runner{opts: Options{Now: func() time.Time { return now }}}
			r.supervisorDiff = func(context.Context, string) string { return "" }
			r.supervisorUntracked = func(context.Context, string) string { return "" }
			r.supervisorCommits = func(context.Context, string, int64) string { return "" }
			if metadata {
				r.meta = new(wsmeta.Store)
			}
			permissionSelections.Delete(dir)
			t.Cleanup(func() { permissionSelections.Delete(dir) })
			c := &conv{r: r, dir: dir, turn: true,
				rec:  Record{ReplyID: "resident", Parent: &extLead, TurnStartedAt: now.Add(-time.Hour).UnixMilli()},
				live: &liveWriter{st: wslive.NewState("resident")},
				reqs: make(chan func()), done: make(chan struct{})}
			go func() {
				defer close(c.done)
				for fn := range c.reqs {
					fn()
				}
			}()
			defer func() { close(c.reqs); <-c.done }()
			tokens := int64(80)
			_, _ = c.live.st.Apply(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 100}}, now.UnixMilli())
			src := &supervisorExecList{fakeExecJobs: newFakeExecJobs(), views: []execjob.HostedView{
				{HostedJobRow: execjob.HostedJobRow{ID: "resident-job", State: execjob.HostedRunning, Argv: []string{"build"}, StartedAt: now.UnixMilli()}},
			}}
			var jobs ExecJobs = src
			r.exec.src.Store(&jobs)
			for _, loaded := range []bool{false, true} {
				if loaded {
					slot := &permissionSelection{loaded: true, explicit: true, level: PermissionReadOnly}
					if metadata {
						r.perms.Store("resident", slot)
					} else {
						permissionSelections.Store(dir, slot)
					}
				} else if !metadata {
					permissionSelections.Store(dir, &permissionSelection{})
				}
				before := wsstate.FileIOCounters()["file_io_total"]
				for range 100 {
					snap, ok := c.superviseSnapshot(c.rec.TurnStartedAt)
					wantAuthority := PermissionLevel("")
					if loaded {
						wantAuthority = PermissionReadOnly
					}
					if !ok || snap.authority != wantAuthority || snap.telemetry.ContextTokens != 80 || len(snap.execJobs) != 1 {
						t.Fatalf("resident snapshot=%+v valid=%v", snap, ok)
					}
					if prompt := r.supervisorPrompt(context.Background(), snap); !strings.Contains(prompt, "resident-job") {
						t.Fatal(prompt)
					}
				}
				if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
					t.Fatalf("100 resident snapshots/prompts: %d file operations", delta)
				}
				if !loaded && metadata {
					if _, exists := r.perms.Load("resident"); exists {
						t.Fatal("metadata miss inserted slot")
					}
				}
				t.Logf("100 resident snapshots/prompts: 0 wrapper file operations (loaded=%v)", loaded)
			}
		})
	}
}

// Exercise the reducer projection through the production snapshot and prompt,
// then hand its completed entry to the pinned timeline without ending the turn.
func TestSupervisorRunningToolsHandOffToCompletedTimeline(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprintf("failed=%v", failed), func(t *testing.T) {
			env := newSupervisorEnv(t, supEnabled, nil)
			worker, _, start := env.worker(t, extLead, "tool-handoff")
			c, r := env.h.runner.conv(worker.ID), env.h.runner
			// env.worker returns once TurnStartedAt is persisted, before kickInput
			// finishes c.applyLive(live) on the conv loop; drain the loop before
			// pinning/reading the ring so ring dir creation cannot race.
			if !c.do(func() {}) {
				t.Fatal("worker conversation loop exited")
			}
			dir := wslive.RingDir(c.live.dir)
			release := wslive.PinRing(dir)
			t.Cleanup(func() { _ = release(); wslive.DropRing(dir) })
			if _, err := wslive.ReadRing(dir); err != nil {
				t.Fatal(err)
			}
			apply := func(done bool) {
				t.Helper()
				call := map[string]any{"id": "supervised-call", "name": "Read", "argsPreview": "handoff.go", "startedAt": start.UnixMilli()}
				batch := map[string]any{"epoch": "supervisor", "seq": 1, "toolNames": []string{"Read"}, "callCount": 1, "startedAt": start.UnixMilli()}
				if done {
					call["endedAt"], call["failed"] = start.Add(time.Second).UnixMilli(), failed
					batch["endedAt"] = start.Add(time.Second).UnixMilli()
					if failed {
						batch["failed"] = 1
					}
				} else {
					batch["running"] = map[string]any{"toolName": "Read", "argsPreview": "handoff.go", "startedAt": start.UnixMilli()}
				}
				batch["calls"] = []any{call}
				raw, err := json.Marshal(batch)
				if err != nil {
					t.Fatal(err)
				}
				var res wslive.Result
				c.do(func() {
					c.inputMu.Lock()
					defer c.inputMu.Unlock()
					c.mu.Lock()
					defer c.mu.Unlock()
					res, err = c.live.st.Apply(wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{raw}}, start.Add(time.Second).UnixMilli())
				})
				if err != nil {
					t.Fatal(err)
				}
				if done {
					if len(res.Ring) != 1 || res.Ring[0].Kind != wslive.RingTools {
						t.Fatalf("completion ring=%+v", res.Ring)
					}
				} else if len(res.Ring) != 0 {
					t.Fatalf("running ring=%+v", res.Ring)
				}
				if err := wslive.AppendRing(dir, res.Ring); err != nil {
					t.Fatal(err)
				}
			}
			prompt := func() string {
				t.Helper()
				snap, ok := c.superviseSnapshot(start.UnixMilli())
				if !ok {
					t.Fatal("active turn snapshot rejected")
				}
				return r.supervisorPrompt(context.Background(), snap)
			}
			apply(false)
			running := prompt()
			if !strings.Contains(running, "## Running tool calls\nRead handoff.go [running]") ||
				strings.Contains(running, "[ok") || strings.Contains(running, "[failed") || strings.Contains(running, "batch ") {
				t.Fatalf("in-flight prompt: %s", running)
			}
			apply(true)
			completed := prompt()
			status := "ok"
			if failed {
				status = "failed"
			}
			if strings.Contains(completed, "## Running tool calls") || !strings.Contains(completed, "## Turn timeline") ||
				!strings.Contains(completed, "Read handoff.go ["+status+", batch 1s]") || strings.Count(completed, "Read handoff.go") != 1 {
				t.Fatalf("completed prompt: %s", completed)
			}
		})
	}
}
