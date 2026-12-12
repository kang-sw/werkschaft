package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// The service fixture controls authority and publication interleavings; it is
// deliberately separate from Hosted's journal, exercised by the scale fixture.
type changesService struct {
	*execTreeFake
	gen   uint64
	read  func(execjob.HUDScope, string) (execjob.HUDDelta, error)
	calls int
}

func (s *changesService) Open(id string) (uint64, error) {
	_, err := s.execJobsFake.Open(id)
	return s.gen, err
}
func (s *changesService) OpenTreeGeneration(id string) (uint64, error) { return s.Open(id) }
func (s *changesService) HUDChanges(scope execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
	s.calls++
	return s.read(scope, cursor)
}

func changesFixture(t *testing.T) (*composerFixture, *changesService) {
	t.Helper()
	f, base := startHUDFixture(t)
	s := &changesService{execTreeFake: &execTreeFake{execJobsFake: base, trees: map[string][]ExecTreeNode{
		"livesession": {{ID: "livesession", Label: "root"}, {ID: "child", Label: "child", Depth: 1, Path: []string{"child"}}},
	}}, gen: 4}
	s.read = func(scope execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
		return execjob.HUDDelta{Cursor: "current", Reset: cursor != "current"}, nil
	}
	f.d.SetExecJobs(s)
	return f, s
}

func changesDecode(t *testing.T, r *httptest.ResponseRecorder) execChangesView {
	t.Helper()
	var out execChangesView
	if r.Code != 200 {
		t.Fatalf("changes status=%d body=%s", r.Code, r.Body)
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Cursor == "" || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing cursor/cache guard: %+v", out)
	}
	return out
}

func TestExecHUDChangesLiveAuthorizationAndLegacyParity(t *testing.T) {
	f, s := changesFixture(t)
	for _, suffix := range []string{"", "bg/"} {
		path := "/s/livesession/exec/" + suffix + "changes?cursor=current"
		if r := hudGet(f, path); r.Code != 304 || r.Body.Len() != 0 {
			t.Fatalf("current=%d %s", r.Code, r.Body)
		}
		for _, c := range []struct {
			name, method, path, origin, remote string
			headers                            map[string]string
			code                               int
		}{
			{"nonlocal", "GET", path, "", "192.0.2.1:9", nil, 401},
			{"foreign-origin", "GET", path, "http://evil.test", "127.0.0.1:9", nil, 405},
			{"cross-site", "GET", path, "", "127.0.0.1:9", map[string]string{"Sec-Fetch-Site": "cross-site"}, 405},
			{"post", "POST", path, "http://127.0.0.1", "127.0.0.1:9", nil, 404},
			{"unhosted", "GET", "/s/boardsession/exec/" + suffix + "changes?cursor=current", "", "127.0.0.1:9", nil, 404},
			{"unknown", "GET", "/s/unknown/exec/" + suffix + "changes?cursor=current", "", "127.0.0.1:9", nil, 404},
			{"invalid-id", "GET", "/s/bad!id/exec/" + suffix + "changes?cursor=current", "", "127.0.0.1:9", nil, 404},
		} {
			t.Run(suffix+c.name, func(t *testing.T) {
				before := s.calls
				r := composerHTTP(f.d, c.method, c.path, "", c.origin, c.remote, c.headers)
				if r.Code != c.code || s.calls != before {
					t.Fatalf("status=%d want=%d service reads=%d", r.Code, c.code, s.calls-before)
				}
				// Old clients receive the same refusal through their full endpoint.
				legacy := strings.Replace(c.path, "changes?cursor=current", "jobs", 1)
				if r := composerHTTP(f.d, c.method, legacy, "", c.origin, c.remote, c.headers); r.Code != c.code {
					t.Fatalf("legacy status=%d want=%d", r.Code, c.code)
				}
			})
		}
		s.open = errors.New("closed")
		if r := hudGet(f, path); r.Code != 404 {
			t.Fatalf("closed cached read=%d", r.Code)
		}
		s.open = nil
	}
	// Optional capability absence is the old-server sentinel; legacy shape
	// remains available without cursor keys or an incremental extension.
	f.d.SetExecJobs(s.execTreeFake)
	for _, suffix := range []string{"", "bg/"} {
		if r := hudGet(f, "/s/livesession/exec/"+suffix+"changes"); r.Code != 404 {
			t.Fatalf("unsupported=%d", r.Code)
		}
		r := hudGet(f, "/s/livesession/exec/"+suffix+"jobs")
		var raw map[string]json.RawMessage
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &raw) != nil || raw["jobs"] == nil || raw["cursor"] != nil || raw["reset"] != nil {
			t.Fatalf("legacy shape=%d %s", r.Code, r.Body)
		}
	}
}

func TestExecHUDChangesPublicationRevalidation(t *testing.T) {
	for _, tree := range []bool{false, true} {
		for _, mode := range []string{"close", "reopen", "presentation", "continuous-generation", "continuous-error", "service-swap"} {
			t.Run(fmt.Sprintf("tree=%v/%s", tree, mode), func(t *testing.T) {
				f, s := changesFixture(t)
				var scopes []execjob.HUDScope
				s.read = func(scope execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
					scopes = append(scopes, scope)
					switch mode {
					case "close":
						s.open = errors.New("closed during snapshot")
					case "reopen":
						if s.calls == 1 {
							s.gen++
						}
					case "presentation":
						if s.calls == 1 {
							s.trees["livesession"][1].Label = "renamed"
						}
					case "continuous-generation":
						s.gen++
					case "continuous-error":
						return execjob.HUDDelta{}, errors.New("snapshot overtaken")
					case "service-swap":
						f.d.SetExecJobs(s.execTreeFake)
					}
					return execjob.HUDDelta{Cursor: fmt.Sprint(scope.OpenGen), Reset: true}, nil
				}
				suffix := ""
				if tree {
					suffix = "bg/"
				}
				r := hudGet(f, "/s/livesession/exec/"+suffix+"changes?cursor=old")
				want := 200
				switch mode {
				case "close":
					want = 404
				case "continuous-generation", "continuous-error", "service-swap":
					want = 503
				}
				if r.Code != want {
					t.Fatalf("status=%d want=%d body=%s", r.Code, want, r.Body)
				}
				if mode == "reopen" && (len(scopes) != 2 || scopes[0].OpenGen == scopes[1].OpenGen) {
					t.Fatalf("no generation retry: %+v", scopes)
				}
				if mode == "presentation" && tree && (len(scopes) != 2 || scopes[0].Presentation == scopes[1].Presentation) {
					t.Fatal("no presentation retry")
				}
				if strings.HasPrefix(mode, "continuous") && s.calls != execHUDReadAttempts {
					t.Fatalf("unbounded retries=%d", s.calls)
				}
			})
		}
	}
}

func TestExecHUDChangesQueryAndExactByteBoundary(t *testing.T) {
	f, s := changesFixture(t)
	for _, query := range []string{"cursor=%zz", "cursor=current&cursor=current", "cursor=current;bad=x"} {
		s.read = func(_ execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
			if cursor != "" {
				t.Fatalf("malformed/repeated query forwarded %q", cursor)
			}
			return execjob.HUDDelta{Cursor: "fresh", Reset: true}, nil
		}
		if out := changesDecode(t, hudGet(f, "/s/livesession/exec/changes?"+query)); !out.Reset {
			t.Fatal("query did not reset")
		}
	}
	for _, extra := range []int{0, 1} {
		t.Run(fmt.Sprint(extra), func(t *testing.T) {
			delta := execjob.HUDDelta{Cursor: "next", Upserts: []execjob.HostedSummary{{ID: "exec_boundary", Owner: "livesession", State: execjob.HostedRunning}}, SelfRunning: 1}
			raw, err := json.Marshal(execChangesViewOf(delta, nil, false, true))
			if err != nil {
				t.Fatal(err)
			}
			delta.Upserts[0].Command = strings.Repeat("x", execHUDDeltaBytes-len(raw)+extra)
			raw, _ = json.Marshal(execChangesViewOf(delta, nil, false, true))
			if len(raw) != execHUDDeltaBytes+extra {
				t.Fatalf("fixture=%d", len(raw))
			}
			var cursors []string
			s.read = func(_ execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
				cursors = append(cursors, cursor)
				d := delta
				if cursor == "" {
					d.Reset = true
				}
				return d, nil
			}
			r := hudGet(f, "/s/livesession/exec/changes?cursor=before")
			out := changesDecode(t, r)
			if out.Reset != (extra == 1) || len(cursors) != 1+extra || (extra == 1 && cursors[1] != "") {
				t.Fatalf("reset=%v cursors=%v", out.Reset, cursors)
			}
			if extra == 0 && r.Body.Len() != execHUDDeltaBytes {
				t.Fatalf("exact cap body=%d", r.Body.Len())
			}
			delta.Reset = extra == 1
			want, err := json.Marshal(execChangesViewOf(delta, nil, false, true))
			if err != nil || string(want) != r.Body.String() {
				t.Fatalf("encoded response changed: len=%d want=%d err=%v", r.Body.Len(), len(want), err)
			}
		})
	}
}

func TestExecHUDChangesCountsRemovalsAndUnchangedRows(t *testing.T) {
	f, s := changesFixture(t)
	rootRun := execjob.HostedSummary{ID: "exec_root_run", Owner: "livesession", State: execjob.HostedRunning, Origin: execjob.OriginAgent}
	rootDone := execjob.HostedSummary{ID: "exec_root_done", Owner: "livesession", State: execjob.HostedExited, Origin: execjob.OriginAgent}
	childRun := execjob.HostedSummary{ID: "exec_child_run", Owner: "child", State: execjob.HostedRunning, Origin: execjob.OriginAgent}
	userRun := execjob.HostedSummary{ID: "exec_user_run", Owner: "livesession", State: execjob.HostedRunning, Origin: execjob.OriginUser}
	s.jobs = map[string][]execjob.HostedSummary{"livesession": {rootRun, rootDone, userRun}, "child": {childRun}, "unrelated": {{ID: "exec_secret", State: execjob.HostedRunning}}}
	stage := 0
	s.read = func(scope execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
		if scope.Root != "livesession" || !scope.AgentTree || !scope.Owners["child"] || scope.Owners["unrelated"] {
			t.Fatalf("wrong route scope: %+v", scope)
		}
		if stage == 0 {
			return execjob.HUDDelta{Cursor: "initial", Reset: true, Upserts: []execjob.HostedSummary{rootRun, rootDone, childRun}, SelfRunning: 1, DescendantRunning: 1, TotalFinished: 1}, nil
		}
		if cursor == "updated" {
			return execjob.HUDDelta{Cursor: cursor, TotalFinished: 2}, nil
		}
		return execjob.HUDDelta{Cursor: "updated", Upserts: []execjob.HostedSummary{rootRun}, Removed: []string{childRun.ID}, TotalFinished: 2}, nil
	}
	initial := changesDecode(t, hudGet(f, "/s/livesession/exec/bg/changes"))
	if initial.SelfRunning != 1 || initial.DescendantRunning != 1 || initial.TotalRunning != 2 || initial.TotalFinished != 1 {
		t.Fatalf("initial counts=%+v", initial)
	}
	model := map[string]execJobView{}
	for _, row := range initial.Upserts {
		model[row.ID] = row
	}
	if row := model[childRun.ID]; row.OwnerID != "child" || row.OwnerLabel != "child" || row.OwnerDepth == nil || *row.OwnerDepth != 1 || !reflect.DeepEqual(row.OwnerPath, []string{"child"}) {
		t.Fatalf("child presentation=%+v", row)
	}
	stage = 1
	rootRun.State = execjob.HostedStopped
	s.jobs["livesession"] = []execjob.HostedSummary{rootRun, rootDone, userRun}
	delete(s.jobs, "child")
	update := changesDecode(t, hudGet(f, "/s/livesession/exec/bg/changes?cursor="+initial.Cursor))
	if update.Reset || update.SelfRunning != 0 || update.DescendantRunning != 0 || update.TotalRunning != 0 || update.TotalFinished != 2 || !reflect.DeepEqual(update.Removed, []string{childRun.ID}) || len(update.Upserts) != 1 {
		t.Fatalf("update=%+v", update)
	}
	for _, id := range update.Removed {
		delete(model, id)
	}
	for _, row := range update.Upserts {
		model[row.ID] = row
	}
	var legacy struct{ Jobs []execJobView }
	res := hudGet(f, "/s/livesession/exec/bg/jobs")
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &legacy) != nil || len(legacy.Jobs) != len(model) {
		t.Fatalf("legacy=%d %s", res.Code, res.Body)
	}
	for _, row := range legacy.Jobs {
		if !reflect.DeepEqual(model[row.ID], row) {
			t.Fatalf("delta/full differ at %s", row.ID)
		}
	}
	if _, ok := model[rootDone.ID]; !ok {
		t.Fatal("unchanged row lost on delta")
	}
	if r := hudGet(f, "/s/livesession/exec/bg/changes?cursor=updated"); r.Code != 304 || r.Body.Len() != 0 {
		t.Fatalf("unchanged response=%d %s", r.Code, r.Body)
	}
}

func TestExecHUDChangesPresentationScopeIsLocalAndCollisionFree(t *testing.T) {
	f, s := changesFixture(t)
	s.trees["unrelated"] = []ExecTreeNode{{ID: "unrelated", Label: "other"}}
	root, _, err := execChangesScope(s, "livesession", true)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := execChangesScope(s, "unrelated", true)
	if err != nil {
		t.Fatal(err)
	}
	s.trees["livesession"][1].Label = "ancestor-renamed"
	s.trees["livesession"][1].Path = []string{"ancestor-renamed"}
	renamed, _, _ := execChangesScope(s, "livesession", true)
	otherAfter, _, _ := execChangesScope(s, "unrelated", true)
	if root.Presentation == renamed.Presentation || other.Presentation != otherAfter.Presentation {
		t.Fatal("label-only presentation did not isolate affected root")
	}
	// The same generation and ambiguous joined path text must still produce
	// distinct scope identities. JSON frames every path component separately.
	s.trees["livesession"][1].Path = []string{"a/b", "c"}
	first, _, _ := execChangesScope(s, "livesession", true)
	s.trees["livesession"][1].Path = []string{"a", "b/c"}
	second, _, _ := execChangesScope(s, "livesession", true)
	if first.OpenGen != second.OpenGen || first.Presentation == second.Presentation {
		t.Fatal("path scope collision")
	}
	s.trees["livesession"] = append(s.trees["livesession"], ExecTreeNode{ID: "grand", Label: "grand", Depth: 2, Path: []string{"ancestor-renamed", "grand"}})
	edge, _, _ := execChangesScope(s, "livesession", true)
	if edge.Presentation == second.Presentation || !edge.Owners["grand"] {
		t.Fatal("topology omitted from scope")
	}
	// A real Hosted cursor carries that projection through the authorized route.
	h, err := execjob.NewHosted(execjob.HostedOptions{Store: &changesRows{}, Holders: changesHolders{}, Sessions: changesSessions{}, ExitDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	f.d.SetExecJobs(&hostedChangesService{changesService: s, h: h})
	initial := changesDecode(t, hudGet(f, "/s/livesession/exec/bg/changes"))
	s.trees["unrelated"][0].Label = "unrelated-only"
	if r := hudGet(f, "/s/livesession/exec/bg/changes?cursor="+url.QueryEscape(initial.Cursor)); r.Code != 304 {
		t.Fatalf("unrelated root invalidated cursor: %d", r.Code)
	}
	s.trees["livesession"][1].Label = "label-only"
	updated := changesDecode(t, hudGet(f, "/s/livesession/exec/bg/changes?cursor="+url.QueryEscape(initial.Cursor)))
	if !updated.Reset || updated.Cursor == initial.Cursor {
		t.Fatal("presentation change accepted prior cursor")
	}
	for _, bad := range []string{"malformed", initial.Cursor + "x", "cursor=future"} {
		if out := changesDecode(t, hudGet(f, "/s/livesession/exec/bg/changes?cursor="+url.QueryEscape(bad))); !out.Reset {
			t.Fatalf("bad cursor %q did not reset", bad)
		}
	}
}

type changesLockSync struct {
	LockService
	sync func()
}

func (s changesLockSync) SyncHUDLocks() { s.sync() }

func TestExecHUDChangesLockReconciliationPrecedesPublication(t *testing.T) {
	f, _ := changesFixture(t)
	before := f.d.execRev.Load()
	reconciled := false
	f.d.execLockJobsChanged(changesLockSync{sync: func() {
		if f.d.execRev.Load() != before {
			t.Fatal("published exec revision before lock reconciliation")
		}
		reconciled = true
	}})
	if !reconciled || f.d.execRev.Load() != before+1 {
		t.Fatal("lock reconciliation/wake was lost")
	}
}

// Restored rows use production Hosted indexes/cursors and production encoding;
// holders/sessions are unused because no census, launch or stop is requested.
type changesRows struct {
	execjob.HostedStore
	rows []execjob.HostedJobRow
}

func (s *changesRows) Load() ([]execjob.HostedJobRow, error) { return s.rows, nil }
func (*changesRows) Close() error                            { return nil }

type changesHolders struct{ execjob.HostedHolders }
type changesSessions struct{ execjob.HostedSessions }
type hostedChangesService struct {
	*changesService
	h *execjob.Hosted
}

func (s *hostedChangesService) HUDChanges(scope execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
	return s.h.HUDChanges(scope, cursor)
}
func (s *hostedChangesService) Jobs(owner string) []execjob.HostedSummary { return s.h.Jobs(owner) }
func (s *hostedChangesService) AgentJobsForOwners(owners map[string]bool) []execjob.HostedSummary {
	return s.h.JobsForOwners(owners, execjob.OriginAgent)
}

func TestExecHUDChangesHosted4096And8AuthorizedRoutes(t *testing.T) {
	f, s := changesFixture(t)
	useSecretClock(f.d) // Keep warm guard measurements inside one revalidation window.
	rows := make([]execjob.HostedJobRow, 0, 4104)
	for i := 0; i < 4104; i++ {
		owner := "livesession"
		if i%2 == 1 {
			owner = "child"
		}
		row := execjob.HostedJobRow{ID: fmt.Sprintf("exec_scale_%04d", i), Owner: owner, Gen: 4, Tool: "exec.shell", Command: "go test ./internal/example", Cwd: "src", State: execjob.HostedExited, StartedAt: 1, EndedAt: 2, RealRoot: "/fixture"}
		if i >= 4096 {
			row.State = execjob.HostedRunning
			row.EndedAt = 0
			row.HolderID = fmt.Sprintf("holder-%d", i)
		}
		rows = append(rows, row)
	}
	h, err := execjob.NewHosted(execjob.HostedOptions{Store: &changesRows{rows: rows}, Holders: changesHolders{}, Sessions: changesSessions{}, ExitDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	f.d.SetExecJobs(&hostedChangesService{changesService: s, h: h})
	f.d.index.Settle() // Join cold registration/index reads before counting.
	const rounds = 9
	measure := func(name, path string, want int, before func()) *httptest.ResponseRecorder {
		t.Helper()
		hudGet(f, path) // warm authorization/cache
		var ds []time.Duration
		var response *httptest.ResponseRecorder
		startOps := fileOps()
		for i := 0; i < rounds; i++ {
			if before != nil {
				before()
			}
			start := time.Now()
			response = hudGet(f, path)
			ds = append(ds, time.Since(start))
			if response.Code != want {
				t.Fatalf("%s=%d %s", name, response.Code, response.Body)
			}
		}
		ops := fileOps() - startOps
		t.Logf("Hosted 4096 terminal + 8 active %s: bytes=%d p50=%v file_ops=%d/%d requests", name, response.Body.Len(), median(ds), ops, rounds)
		if ops != 0 {
			t.Fatalf("%s added %d file operations above warm guard", name, ops)
		}
		return response
	}
	measure("guard", "/s/livesession/exec/nope", 404, nil)
	for _, suffix := range []string{"", "bg/"} {
		path := "/s/livesession/exec/" + suffix
		legacy := measure(suffix+"legacy", path+"jobs", 200, nil)
		var full struct{ Jobs []execJobView }
		if err := json.Unmarshal(legacy.Body.Bytes(), &full); err != nil {
			t.Fatal(err)
		}
		reset := changesDecode(t, measure(suffix+"reset", path+"changes", 200, nil))
		if !reset.Reset || len(reset.Upserts) != len(full.Jobs) {
			t.Fatalf("reset/full rows=%d/%d", len(reset.Upserts), len(full.Jobs))
		}
		byID := map[string]execJobView{}
		for _, row := range full.Jobs {
			byID[row.ID] = row
		}
		for _, row := range reset.Upserts {
			if !reflect.DeepEqual(row, byID[row.ID]) {
				t.Fatalf("legacy/reset differ at %s", row.ID)
			}
		}
		wantRows, wantFinished, wantDesc := 2052, 2048, 0
		if suffix != "" {
			wantRows, wantFinished, wantDesc = 4104, 4096, 4
		}
		if len(reset.Upserts) != wantRows || reset.SelfRunning != 4 || reset.DescendantRunning != wantDesc || reset.TotalRunning != 4+wantDesc || reset.TotalFinished != wantFinished {
			t.Fatalf("reset counts rows=%d aggregate=%+v", len(reset.Upserts), reset)
		}
		cursor := reset.Cursor
		// Each output event changes exactly one active row, without a global wake.
		var last *httptest.ResponseRecorder
		var written int64
		for _, row := range reset.Upserts {
			if row.ID == "exec_scale_4096" {
				written = row.Written
			}
		}
		var elapsed []time.Duration
		startOps := fileOps()
		for i := 0; i < rounds; i++ {
			h.HolderEvent("holder-4096", wsholder.Event{Event: "output", Stream: "stdout", Data: []byte("x")})
			start := time.Now()
			last = hudGet(f, path+"changes?cursor="+url.QueryEscape(cursor))
			elapsed = append(elapsed, time.Since(start))
			out := changesDecode(t, last)
			if out.Reset || len(out.Upserts) != 1 || out.Upserts[0].ID != "exec_scale_4096" || out.Upserts[0].Written != written+int64(i)+1 || len(out.Removed) != 0 || out.TotalFinished != wantFinished || out.SelfRunning != 4 || out.DescendantRunning != wantDesc || out.TotalRunning != 4+wantDesc {
				t.Fatalf("delta=%+v", out)
			}
			cursor = out.Cursor
			if last.Body.Len() >= execHUDDeltaBytes {
				t.Fatal("single row delta exceeded bound")
			}
		}
		ops := fileOps() - startOps
		t.Logf("Hosted 4096 terminal + 8 active %sdelta (fresh event + previous answer cursor each round): bytes=%d p50=%v file_ops=%d/%d requests", suffix, last.Body.Len(), median(elapsed), ops, rounds)
		if ops != 0 {
			t.Fatalf("churn added %d file operations above warm guard", ops)
		}
		measure(suffix+"304", path+"changes?cursor="+url.QueryEscape(cursor), 304, nil)
		// Expire the 8192-entry journal through production output sequencing.
		flushScope := execjob.HUDScope{Root: "livesession", OpenGen: 4}
		flush, err := h.HUDChanges(flushScope, "")
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 8200; i++ {
			h.HolderEvent("holder-4096", wsholder.Event{Event: "output", Data: []byte("x")})
			flush, err = h.HUDChanges(flushScope, flush.Cursor)
			if err != nil {
				t.Fatal(err)
			}
		}
		out := changesDecode(t, hudGet(f, path+"changes?cursor="+url.QueryEscape(cursor)))
		if !out.Reset || len(out.Upserts) != wantRows || out.TotalFinished != wantFinished || out.SelfRunning != 4 || out.DescendantRunning != wantDesc {
			t.Fatalf("overflow reset rows=%d counts=%d/%d/%d", len(out.Upserts), out.SelfRunning, out.DescendantRunning, out.TotalFinished)
		}
	}
}

type changesScaleService struct {
	*changesService
	rows []execjob.HostedSummary
}

func (s *changesScaleService) AgentJobsForOwners(owners map[string]bool) []execjob.HostedSummary {
	if !owners["livesession"] {
		return nil
	}
	// Fixed fixture order avoids execTreeFake's quadratic demonstration sorter
	// contaminating the route encoding measurement. All rows belong to the root.
	out := make([]execjob.HostedSummary, 0, len(s.rows))
	out = append(out, s.rows[4096:]...)
	return append(out, s.rows[:4096]...)
}

func TestExecHUDChangesServiceFake4096And8RouteEncodingCost(t *testing.T) {
	f, s := changesFixture(t)
	useSecretClock(f.d) // Keep warm guard measurements inside one revalidation window.
	// This fixture measures guard + route encoding only. Hosted indexing and
	// journal costs are included in TestExecHUDChangesHosted4096And8AuthorizedRoutes.
	rows := make([]execjob.HostedSummary, 0, 4104)
	for i := 0; i < 4104; i++ {
		row := execjob.HostedSummary{ID: fmt.Sprintf("exec_fake_%04d", i), Owner: "livesession", State: execjob.HostedExited, Origin: execjob.OriginAgent, StartedAt: 1, EndedAt: 2, Command: "build"}
		if i >= 4096 {
			row.State = execjob.HostedRunning
			row.EndedAt = 0
		}
		rows = append(rows, row)
	}
	s.jobs = map[string][]execjob.HostedSummary{"livesession": rows}
	f.d.SetExecJobs(&changesScaleService{changesService: s, rows: rows})
	var revision int
	s.read = func(_ execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
		next := fmt.Sprint(revision)
		d := execjob.HUDDelta{Cursor: next, Reset: cursor == "", SelfRunning: 8, TotalFinished: 4096}
		if d.Reset {
			d.Upserts = rows
		} else if cursor != next {
			d.Upserts = rows[4096:4097]
		}
		return d, nil
	}
	f.d.index.Settle()
	const rounds = 9
	for _, suffix := range []string{"", "bg/"} {
		path := "/s/livesession/exec/" + suffix
		cursor := ""
		for _, kind := range []string{"guard", "legacy", "reset", "delta", "304"} {
			request := func() *httptest.ResponseRecorder {
				switch kind {
				case "guard":
					return hudGet(f, path+"nope")
				case "legacy":
					return hudGet(f, path+"jobs")
				case "reset":
					return hudGet(f, path+"changes")
				default:
					return hudGet(f, path+"changes?cursor="+url.QueryEscape(cursor))
				}
			}
			if kind == "delta" {
				cursor = fmt.Sprint(revision)
			}
			request() // warm authorization and encoding before counting
			var elapsed []time.Duration
			var last *httptest.ResponseRecorder
			before := fileOps()
			for i := 0; i < rounds; i++ {
				if kind == "delta" {
					revision++
					rows[4096].Written++
				}
				start := time.Now()
				last = request()
				elapsed = append(elapsed, time.Since(start))
				want := 200
				if kind == "guard" {
					want = 404
				}
				if kind == "304" {
					want = 304
				}
				if last.Code != want {
					t.Fatalf("%s%s=%d %s", suffix, kind, last.Code, last.Body)
				}
				if kind == "reset" || kind == "delta" {
					out := changesDecode(t, last)
					if out.SelfRunning != 8 || out.DescendantRunning != 0 || out.TotalRunning != 8 || out.TotalFinished != 4096 {
						t.Fatalf("fake counts=%d/%d/%d/%d", out.SelfRunning, out.DescendantRunning, out.TotalRunning, out.TotalFinished)
					}
					if kind == "reset" && (!out.Reset || len(out.Upserts) != 4104) {
						t.Fatal("fake history truncated")
					}
					if kind == "delta" {
						if out.Reset || len(out.Upserts) != 1 || out.Upserts[0].Written != rows[4096].Written {
							t.Fatal("fake delta lost change")
						}
						cursor = out.Cursor
					}
				}
			}
			ops := fileOps() - before
			t.Logf("service fake 4096 terminal + 8 active %s%s (route encoding only): bytes=%d p50=%v file_ops=%d/%d requests", suffix, kind, last.Body.Len(), median(elapsed), ops, rounds)
			if ops != 0 {
				t.Fatalf("service fake %s%s added %d file operations above guard", suffix, kind, ops)
			}
		}
	}
}

func TestExecHUDChangesReplacementLifetimeSurvivesHTTP(t *testing.T) {
	for _, suffix := range []string{"", "bg/"} {
		t.Run("owner/"+suffix, func(t *testing.T) {
			f, s := changesFixture(t)
			replacement := execjob.HostedSummary{ID: "exec_reused", Owner: "livesession", Origin: execjob.OriginAgent, State: execjob.HostedRunning, Command: "replacement", StartedAt: 20}
			s.read = func(scope execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
				if scope.Root != "livesession" || scope.AgentTree != (suffix != "") {
					t.Fatalf("wrong replacement scope: %+v", scope)
				}
				switch cursor {
				case "before":
					return execjob.HUDDelta{Cursor: "replacement", Removed: []string{replacement.ID}, Upserts: []execjob.HostedSummary{replacement}, SelfRunning: 1}, nil
				case "replacement":
					return execjob.HUDDelta{Cursor: cursor, SelfRunning: 1}, nil
				default:
					t.Fatalf("unexpected cursor %q", cursor)
					return execjob.HUDDelta{}, nil
				}
			}
			path := "/s/livesession/exec/" + suffix + "changes?cursor="
			out := changesDecode(t, hudGet(f, path+"before"))
			if out.Reset || out.Cursor != "replacement" || !reflect.DeepEqual(out.Removed, []string{replacement.ID}) || len(out.Upserts) != 1 {
				t.Fatalf("replacement lifetime lost in HTTP conversion: %+v", out)
			}
			row := out.Upserts[0]
			if row.ID != replacement.ID || row.State != execjob.HostedRunning || row.Command != replacement.Command || row.StartedAt != replacement.StartedAt {
				t.Fatalf("replacement state=%+v", row)
			}
			if out.SelfRunning != 1 || out.DescendantRunning != 0 || out.TotalRunning != 1 || out.TotalFinished != 0 {
				t.Fatalf("replacement counts=%+v", out)
			}
			if r := hudGet(f, path+url.QueryEscape(out.Cursor)); r.Code != 304 || r.Body.Len() != 0 {
				t.Fatalf("unchanged replacement=%d %s", r.Code, r.Body)
			}
		})
	}
}
