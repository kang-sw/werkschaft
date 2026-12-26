//go:build browser

package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This is deliberately a service fake, not a Hosted journal test. Chromium uses
// the assembled page, real routes, stream wakes and shipped model/adapters.
type changesBrowserJob struct {
	hudBrowserJob
	Owner          string `json:"owner"`
	Written        int64  `json:"written"`
	LastOutputAt   int64  `json:"last_output_at"`
	Text           string `json:"text"`
	LockState      string `json:"lock_state"`
	LockProfile    string `json:"lock_profile"`
	LockEnqueuedAt int64  `json:"enqueued_at"`
}

func (j changesBrowserJob) summary() execjob.HostedSummary {
	return execjob.HostedSummary{ID: j.ID, Owner: j.Owner, Tool: j.Tool, Command: j.Command, Cwd: j.Cwd,
		State: j.State, Origin: j.Origin, Async: j.Async, ExitCode: j.ExitCode, Signal: j.Signal,
		StartedAt: j.StartedAt, EndedAt: j.EndedAt, Written: j.Written, LastOutputAt: j.LastOutputAt,
		StoppedByUser: j.StoppedByUser, StopNotice: j.StopNotice, LockState: j.LockState,
		LockProfile: j.LockProfile, LockEnqueuedAt: j.LockEnqueuedAt}
}

type changesBrowserEvent struct {
	revision int
	upserts  []changesBrowserJob
	removed  []changesBrowserJob
}

type changesBrowserHeldSnapshot struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	State string `json:"state"`
	From  int64  `json:"from"`
	Next  int64  `json:"next"`
	Text  string `json:"text"`
}

// Each gate owns its capture and completion channels. Neither channel may
// resolve for an uncaptured gate, even though the held count starts at zero.
type changesBrowserBarrier struct {
	gate, entered, settled chan struct{}
	captured, completed    bool
	negativeHeld           bool
	negativeSettled        bool
	active                 int
	snapshot               changesBrowserHeldSnapshot
}

// armLocked runs deterministic negative controls before the gate can capture
// work. The same channels are awaited by the HTTP barriers, not Boolean polls.
func (s *changesBrowserSvc) armLocked(kind string) error {
	if s.gates[kind] != nil {
		return nil
	}
	b := &changesBrowserBarrier{gate: make(chan struct{}), entered: make(chan struct{}), settled: make(chan struct{})}
	select {
	case <-b.entered:
		return fmt.Errorf("%s: uncaptured held barrier released", kind)
	default:
		b.negativeHeld = true
	}
	select {
	case <-b.settled:
		return fmt.Errorf("%s: uncaptured settled barrier released", kind)
	default:
		b.negativeSettled = true
	}
	s.gates[kind], s.barriers[kind], s.taken[kind] = b.gate, b, false
	return nil
}

type changesBrowserSvc struct {
	mu       sync.Mutex
	jobs     map[string]changesBrowserJob
	events   []changesBrowserEvent
	revision int
	gen      uint64
	counts   map[string]int
	held     map[string]int
	barriers map[string]*changesBrowserBarrier
	gates    map[string]chan struct{}
	taken    map[string]bool // output gates hold only the next snapshot, so replacement reads can finish first
	from     map[string][]int64
	quit     chan struct{}
}

var (
	_ ExecJobsService    = (*changesBrowserSvc)(nil)
	_ ExecTreeService    = (*changesBrowserSvc)(nil)
	_ ExecChangesService = (*changesBrowserSvc)(nil)
	_ ExecTreeGeneration = (*changesBrowserSvc)(nil)
)

func (s *changesBrowserSvc) Open(string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen, nil
}
func (s *changesBrowserSvc) OpenTree(string) error                        { return nil }
func (s *changesBrowserSvc) OpenTreeGeneration(id string) (uint64, error) { return s.Open(id) }
func (s *changesBrowserSvc) Subtree(root string) []ExecTreeNode {
	if root != "livesession" {
		return []ExecTreeNode{{ID: root, Label: root}}
	}
	return []ExecTreeNode{{ID: "livesession", Label: "root-lead"},
		{ID: "childa1", Label: "worker-alpha", Depth: 1, Path: []string{"worker-alpha"}},
		{ID: "granda2", Label: "verify-e2e", Depth: 2, Path: []string{"worker-alpha", "verify-e2e"}}}
}

// Gates hold snapshots, rather than relying on elapsed time to manufacture a
// race. Cleanup closes quit before the fixture server waits for handlers.
func (s *changesBrowserSvc) wait(kind string, gate chan struct{}, snapshot ...changesBrowserHeldSnapshot) {
	if gate == nil {
		return
	}
	s.mu.Lock()
	b := s.barriers[kind]
	if b == nil || b.gate != gate {
		s.mu.Unlock()
		panic("fixture gate has no matching barrier")
	}
	s.held[kind]++
	b.active++
	if len(snapshot) != 0 {
		b.snapshot = snapshot[0]
	}
	if !b.captured {
		b.captured = true
		close(b.entered)
	}
	s.mu.Unlock()
	select {
	case <-gate:
	case <-s.quit:
	}
	s.mu.Lock()
	s.held[kind]--
	b.active--
	if b.active == 0 && !b.completed {
		b.completed = true
		close(b.settled)
	}
	s.mu.Unlock()
}

func (s *changesBrowserSvc) Jobs(owner string) []execjob.HostedSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts["legacyOwner"]++
	var jobs []execjob.HostedSummary
	for _, j := range s.jobs {
		if j.Owner == owner {
			jobs = append(jobs, j.summary())
		}
	}
	return jobs
}
func (s *changesBrowserSvc) AgentJobsForOwners(owners map[string]bool) []execjob.HostedSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts["legacyTree"]++
	var jobs []execjob.HostedSummary
	for _, j := range s.jobs {
		if owners[j.Owner] && j.Origin == "agent" {
			jobs = append(jobs, j.summary())
		}
	}
	return jobs
}

func (s *changesBrowserSvc) HUDChanges(scope execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
	s.mu.Lock()
	kind := "owner"
	if scope.AgentTree {
		kind = "tree"
	}
	s.counts[kind]++
	prefix := fmt.Sprintf("%s:%d:%x:", kind, scope.OpenGen, scope.Presentation)
	at, err := strconv.Atoi(strings.TrimPrefix(cursor, prefix))
	reset := !strings.HasPrefix(cursor, prefix) || err != nil || at > s.revision
	d := execjob.HUDDelta{Cursor: prefix + strconv.Itoa(s.revision), Reset: reset}
	inScope := func(j changesBrowserJob) bool {
		if scope.AgentTree {
			return scope.Owners[j.Owner] && j.Origin == "agent"
		}
		return j.Owner == scope.Root
	}
	for _, j := range s.jobs {
		if !inScope(j) {
			continue
		}
		if j.State == "running" {
			if j.Owner == scope.Root {
				d.SelfRunning++
			} else {
				d.DescendantRunning++
			}
		} else {
			d.TotalFinished++
		}
		if reset {
			d.Upserts = append(d.Upserts, j.summary())
		}
	}
	if !reset {
		changed := map[string]changesBrowserJob{}
		for _, e := range s.events {
			if e.revision <= at {
				continue
			}
			for _, j := range e.removed {
				if inScope(j) {
					d.Removed = append(d.Removed, j.ID)
					delete(changed, j.ID)
				}
			}
			for _, j := range e.upserts {
				if inScope(j) {
					changed[j.ID] = j
				}
			}
		}
		for _, j := range changed {
			d.Upserts = append(d.Upserts, j.summary())
		}
	}
	gate := s.gates[kind]
	s.mu.Unlock()
	s.wait(kind, gate)
	return d, nil
}

func (s *changesBrowserSvc) read(owners map[string]bool, id string, from int64, limit int, kind string) (execjob.HostedOutput, error) {
	s.mu.Lock()
	s.counts[kind+"Output"]++
	j, ok := s.jobs[id]
	if !ok || !owners[j.Owner] {
		s.mu.Unlock()
		return execjob.HostedOutput{}, execjob.ErrExecNotFound
	}
	s.from[kind+":"+id] = append(s.from[kind+":"+id], from)
	o := execjob.HostedOutput{Job: j.summary(), Written: j.Written, Evicted: j.Evicted, Gap: from < j.Evicted}
	start := max(j.Evicted, min(from, j.Written))
	o.From, o.Next = start, start
	// Text begins at Evicted, exactly as a retained output ring would.
	lo := max(int64(0), start-j.Evicted)
	if lo < int64(len(j.Text)) {
		data := []byte(j.Text)[lo:min(int64(len(j.Text)), lo+int64(limit))]
		o.Segments = []execjob.Segment{{Stream: execjob.StreamStdout, Data: append([]byte(nil), data...)}}
		o.Next += int64(len(data))
	}
	gate := s.gates[kind+"Output"]
	if s.taken[kind+"Output"] {
		gate = nil
	} else if gate != nil {
		s.taken[kind+"Output"] = true
	}
	s.mu.Unlock()
	snapshot := changesBrowserHeldSnapshot{Kind: kind + "Output", ID: id, State: o.Job.State, From: o.From, Next: o.Next}
	for _, segment := range o.Segments {
		snapshot.Text += string(segment.Data)
	}
	s.wait(kind+"Output", gate, snapshot)
	return o, nil
}
func (s *changesBrowserSvc) ReadOutput(owner, id string, from int64, limit int) (execjob.HostedOutput, error) {
	return s.read(map[string]bool{owner: true}, id, from, limit, "owner")
}
func (s *changesBrowserSvc) ReadAgentOutput(owners map[string]bool, id string, from int64, limit int) (execjob.HostedOutput, error) {
	return s.read(owners, id, from, limit, "tree")
}
func (s *changesBrowserSvc) stop(owners map[string]bool, id, kind string) (execjob.HostedSummary, error) {
	s.mu.Lock()
	s.counts[kind+"Stop"]++
	gate := s.gates[kind+"StopBefore"]
	s.mu.Unlock()
	s.wait(kind+"StopBefore", gate)
	s.mu.Lock()
	j, ok := s.jobs[id]
	if !ok || !owners[j.Owner] {
		s.mu.Unlock()
		return execjob.HostedSummary{}, execjob.ErrExecNotFound
	}
	j.State, j.StoppedByUser, j.StopNotice, j.EndedAt = "stopped", true, "sent", time.Now().UnixMilli()
	s.jobs[id] = j
	s.publish([]changesBrowserJob{j}, nil)
	out, after := j.summary(), s.gates[kind+"StopAfter"]
	s.mu.Unlock()
	s.wait(kind+"StopAfter", after)
	return out, nil
}
func (s *changesBrowserSvc) StopByUser(owner, id string) (execjob.HostedSummary, error) {
	return s.stop(map[string]bool{owner: true}, id, "owner")
}
func (s *changesBrowserSvc) StopAgentByUser(owners map[string]bool, id string) (execjob.HostedSummary, error) {
	return s.stop(owners, id, "tree")
}
func (s *changesBrowserSvc) publish(jobs []changesBrowserJob, removed []changesBrowserJob) {
	s.revision++
	s.events = append(s.events, changesBrowserEvent{s.revision, jobs, removed})
}

func TestExecHUDChangesScaleBrowser(t *testing.T)    { runExecHUDChangesBrowser(t, "scale") }
func TestExecHUDChangesOrderingBrowser(t *testing.T) { runExecHUDChangesBrowser(t, "ordering") }
func TestExecHUDChangesBadgesBrowser(t *testing.T)   { runExecHUDChangesBrowser(t, "badges") }

func runExecHUDChangesBrowser(t *testing.T, scenario string) {
	t.Helper()
	if testing.Short() {
		t.Skip("Chromium acceptance requires subprocess and assembled dashboard")
	}
	wstestutil.RequirePlaywright(t)
	const script = "testdata/exec-hud-changes.browser.cjs"
	const model = "assets/generated/exec-hud-model-classic.mjs"
	scriptBytes, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	modelBytes, err := os.ReadFile(model)
	if err != nil {
		t.Fatal(err)
	}
	scriptSHA, modelSHA := sha256.Sum256(scriptBytes), sha256.Sum256(modelBytes)
	t.Logf("pinned script=%s sha256=%x model=%s sha256=%x scenario=%s", script, scriptSHA, model, modelSHA, scenario)

	f := startComposerFixture(t)
	if scenario == "ordering" {
		register(t, f.dir, "livepeer", f.project, time.Now())
		reg, err := ReadRegistration(f.dir, "livepeer")
		if err != nil {
			t.Fatal(err)
		}
		reg.Hosted = true
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
		f.src.setPage("livepeer", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "peer board")})
		writeSnapshot(t, f.dir, "livepeer", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 300000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}}})
		f.d.Index().Refresh()
	}
	svc := &changesBrowserSvc{jobs: map[string]changesBrowserJob{}, gen: 4, counts: map[string]int{}, held: map[string]int{}, barriers: map[string]*changesBrowserBarrier{},
		gates: map[string]chan struct{}{}, taken: map[string]bool{}, from: map[string][]int64{}, quit: make(chan struct{})}
	f.d.SetExecJobs(svc)
	// Feed real HUD agents and #bgbadge through the fixture's snapshot cache.
	snapshot := func() {
		now := time.Now().UnixMilli()
		agent := func(id, parent, reply, label string) wslive.Agent {
			a := wslive.Agent{ID: id, ParentID: parent, ReplyID: reply, Label: label, Harness: "claude",
				Status: wslive.StatusRunning, Alive: true, StartedAt: now - 90000, ActiveMs: 90000}
			a.Phase, a.TurnStartedAt = wslive.PhaseTool, now-90000
			return a
		}
		f.d.snapshots.SetLive(f.dir, "livesession", wslive.Snapshot{SchemaVersion: 1, ReplyID: "livesession", Adapter: "pi",
			UpdatedAt: now, HeartbeatMs: 300000, Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}},
			Agents: []wslive.Agent{agent("a1", "", "childa1", "worker-alpha"), agent("a2", "a1", "granda2", "verify-e2e")},
			Host:   &wslive.Host{BgExecCount: 8, BgExecSelf: 8}})
		f.d.broker.wake(liveDep("livesession"))
	}
	snapshot()
	ctl := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = json.NewEncoder(w).Encode(v)
	}
	ctl.HandleFunc("/mutate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Reset      bool
			Generation bool
			Hold       []string // atomically arm snapshot gates with the output update
			Upserts    []changesBrowserJob
			Removed    []string
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		svc.mu.Lock()
		for _, kind := range in.Hold {
			if err := svc.armLocked(kind); err != nil {
				svc.mu.Unlock()
				http.Error(w, err.Error(), 500)
				return
			}
		}
		if in.Reset {
			svc.jobs = map[string]changesBrowserJob{}
			svc.events = nil
			svc.gen++
		}
		if in.Generation {
			svc.gen++
		}
		var tombstones []changesBrowserJob
		for _, id := range in.Removed {
			if j, ok := svc.jobs[id]; ok {
				tombstones = append(tombstones, j)
			}
			delete(svc.jobs, id)
		}
		for _, j := range in.Upserts {
			svc.jobs[j.ID] = j
		}
		svc.publish(in.Upserts, tombstones)
		rev := svc.revision
		svc.mu.Unlock()
		f.d.ExecJobsChanged()
		reply(w, rev)
	})
	ctl.HandleFunc("/bump", func(w http.ResponseWriter, r *http.Request) { f.d.ExecJobsChanged(); reply(w, true) })
	ctl.HandleFunc("/gate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Kind string
			Hold bool
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		svc.mu.Lock()
		if in.Hold {
			if err := svc.armLocked(in.Kind); err != nil {
				svc.mu.Unlock()
				http.Error(w, err.Error(), 500)
				return
			}
		}
		if !in.Hold && svc.gates[in.Kind] != nil {
			close(svc.gates[in.Kind])
			delete(svc.gates, in.Kind)
		}
		svc.mu.Unlock()
		reply(w, true)
	})
	// A waiter subscribes to the exact gate's channel under the mutex. Capture,
	// completion and barrier selection therefore cannot miss each other's edge.
	ctl.HandleFunc("/barrier", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Kind, State string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		svc.mu.Lock()
		b := svc.barriers[in.Kind]
		if b == nil || (in.State != "held" && in.State != "settled") {
			svc.mu.Unlock()
			http.Error(w, "unarmed or invalid barrier", 400)
			return
		}
		event := b.entered
		if in.State == "settled" {
			event = b.settled
		}
		svc.mu.Unlock()
		// This deadline bounds the event wait and is canceled with either the
		// control request or fixture shutdown; it never establishes ordering.
		waitCtx, stop := context.WithTimeout(r.Context(), 15*time.Second)
		defer stop()
		select {
		case <-event:
		case <-waitCtx.Done():
			http.Error(w, "barrier "+in.Kind+" "+in.State+": "+waitCtx.Err().Error(), 408)
			return
		case <-svc.quit:
			http.Error(w, "fixture ended", 410)
			return
		}
		svc.mu.Lock()
		defer svc.mu.Unlock()
		if !b.captured || (in.State == "held" && b.active == 0) || (in.State == "settled" && !b.completed) {
			http.Error(w, "barrier no longer matches requested state", 409)
			return
		}
		reply(w, map[string]any{"kind": in.Kind, "state": in.State, "captured": b.captured, "active": b.active,
			"negative_held": b.negativeHeld, "negative_settled": b.negativeSettled, "snapshot": b.snapshot})
	})
	ctl.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		reply(w, map[string]any{"counts": svc.counts, "held": svc.held, "from": svc.from, "rows": len(svc.jobs)})
	})
	ctlSrv := httptest.NewServer(ctl)
	defer ctlSrv.Close()
	defer close(svc.quit)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", script, f.base, ctlSrv.URL, scenario)
	cmd.WaitDelay = 5 * time.Second
	out, runErr := cmd.CombinedOutput()
	t.Logf("%s", out)
	// Both script and cardinality markers are mandatory: no environment script
	// substitution or a legacy 200-row default can silently satisfy this test.
	marker := "POSITIVE exec-hud-changes/v1 " + scenario
	if !strings.Contains(string(out), marker) {
		t.Errorf("missing exact script marker %q", marker)
	}
	if scenario == "scale" {
		if !strings.Contains(string(out), "SCALE_CARDINALITY retained=4096 active=8 tabs=4104 rows=4104") {
			t.Error("missing exact 4104-row browser cardinality proof")
		}
		if strings.Count(string(out), "\"label\":\"exact-4104-flip-") != 3 ||
			strings.Count(string(out), "\"label\":\"4104-written-only-") != 10 {
			t.Error("script did not measure exactly 3 flips and 10 written-only updates")
		}
		var summary struct {
			Script                     string
			Rows, Flips, WrittenRounds int
			TabIdentities, TabRemovals []int
		}
		found := false
		for _, line := range strings.Split(string(out), "\n") {
			if !strings.HasPrefix(line, "SCALE_SUMMARY ") {
				continue
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "SCALE_SUMMARY ")), &summary); err != nil {
				t.Fatal(err)
			}
			found = true
		}
		if !found || summary.Script != "exec-hud-changes/v1" || summary.Rows != 4104 || summary.Flips != 3 || summary.WrittenRounds != 10 ||
			fmt.Sprint(summary.TabIdentities) != "[4104 4104 4104]" || fmt.Sprint(summary.TabRemovals) != "[0 0 0]" {
			t.Errorf("incorrect script summary: %+v", summary)
		}
	}
	svc.mu.Lock()
	rows, owner, tree := len(svc.jobs), svc.counts["owner"], svc.counts["tree"]
	legacy := svc.counts["legacyOwner"] + svc.counts["legacyTree"]
	ownerRows, treeRows := 0, 0
	treeOwners := map[string]bool{"livesession": true, "childa1": true, "granda2": true}
	for _, j := range svc.jobs {
		if j.Owner == "livesession" && j.Origin == "user" {
			ownerRows++
		}
		if treeOwners[j.Owner] && j.Origin == "agent" {
			treeRows++
		}
	}
	svc.mu.Unlock()
	if owner == 0 || tree == 0 || legacy != 0 {
		t.Errorf("route counts owner=%d tree=%d legacy=%d", owner, tree, legacy)
	}
	if scenario == "scale" && (rows != 8208 || ownerRows != 4104 || treeRows != 4104) {
		t.Errorf("service cardinality=%d owner=%d tree=%d, want 8208/4104/4104", rows, ownerRows, treeRows)
	}
	for path, want := range map[string][32]byte{script: scriptSHA, model: modelSHA} {
		raw, err := os.ReadFile(path)
		if err != nil || sha256.Sum256(raw) != want {
			t.Errorf("pinned file changed during run: %s (%v)", path, err)
		}
	}
	if runErr != nil {
		t.Fatalf("Chromium incremental %s: %v", scenario, runErr)
	}
}
