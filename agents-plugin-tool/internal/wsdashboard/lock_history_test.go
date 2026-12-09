package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func lockHistoryFixture(t *testing.T) (*Daemon, *wslockview.Projector, *wslockhistory.Store, string) {
	t.Helper()
	root := t.TempDir()
	p, err := wslockview.New(root)
	if err != nil {
		t.Fatal(err)
	}
	d := &Daemon{endpoint: Endpoint{Token: "secret"}}
	d.localLockLanes.profilePath = func() (string, error) {
		return filepath.Join(root, "sys_lock_profile.json"), nil
	}
	d.SetLockService(wakeLockService{p})
	h, err := wslockhistory.Open(filepath.Join(root, wslockhistory.StoreName), wslockhistory.WithOnChange(d.LockHistoryChanged))
	if err != nil {
		t.Fatal(err)
	}
	d.SetLockHistory(h)
	t.Cleanup(func() { _ = h.Close(); _ = p.Close() })
	return d, p, h, root
}
func releaseLockWake(t *testing.T, d *Daemon, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockWakePath, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12"
	req.Header.Set("Authorization", "Bearer "+d.endpoint.Token)
	w := httptest.NewRecorder()
	d.Handler().ServeHTTP(w, req)
	return w
}
func TestLockHistoryWakeCompatibilityAndRevision(t *testing.T) {
	d, p, h, _ := lockHistoryFixture(t)
	id := uuid.NewString()
	before, watch := p.Watch()
	// Older controller fields, an unknown addition, and no browser cookie/Origin.
	w := releaseLockWake(t, d, fmtLockWake(id, "released", ",\"exit_code\":7,\"future\":true"))
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	wstestutil.WaitSignal(t, "history wake invalidated locks without GET", watch)
	if p.Revision() <= before.Revision || len(h.Snapshot().Entries) != 1 || h.Snapshot().Entries[0].Outcome != "fail" {
		t.Fatal(h.Snapshot())
	}
	rev, ops := p.Revision(), h.Ops()
	w = releaseLockWake(t, d, fmtLockWake(id, "released", ",\"exit_code\":7,\"future\":true"))
	if w.Code != 204 || p.Revision() != rev || h.Ops() != ops {
		t.Fatal("duplicate wake changed state", w.Code, p.Revision(), h.Ops())
	}
	d.RecordLockFinished(execjob.LockFinish{Domain: id, Lane: "heavy", ExecID: "exec_one", Owner: "lead", Outcome: "fenced", FinishedAt: time.Now()})
	entries := h.Snapshot().Entries
	if len(entries) != 1 || entries[0].Outcome != "fenced" || entries[0].ExecID != "exec_one" {
		t.Fatal(entries)
	}
}
func fmtLockWake(id, event, extra string) string {
	return `{"domain":"` + id + `","lane":"heavy","event":"` + event + `"` + extra + `}`
}
func TestLockTimelineHostsSlotsClearAndReadBudget(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	_, _ = publishDashboardHolder(t, root, "heavy")
	d.SetLockProfiles([]string{"builder", "idle-builder"})
	remote := uuid.NewString()
	p.Track(remote, execjob.LockMeta{ExecID: "exec_remote", Owner: "lead", Lane: "remote-lane", Profile: "builder", Command: "remote build", Cwd: "tree", StartedAt: 100, TimeoutSec: 60, Sync: []string{"src"}, Fetch: []string{"logs"}})
	if err := p.Wake(wslockview.WakeMeta{Domain: remote, Lane: "remote-lane", Profile: "builder", Event: "queued", Remote: json.RawMessage(`{"state":"queued","position":2}`)}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	code := 0
	if _, _, err := h.Record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "builder", Lane: "archive-lane", Outcome: "pass", ExitCode: &code, StartedAt: now - 1000, FinishedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.Record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "history-only", Outcome: "pass", FinishedAt: now}); err != nil {
		t.Fatal(err)
	}
	get := func() locksView {
		t.Helper()
		w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
		var v locksView
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return v
	}
	v := get()
	if len(v.Hosts) != 3 || v.Summary.Active != 1 || v.Summary.RemoteActive != 0 || v.Summary.Queued != 1 || len(v.History) != 2 || v.Queued[0].Cancelable {
		t.Fatal(v)
	}
	if v.Hosts[0].ID != "local" || v.Hosts[1].ID != "builder" || v.Hosts[1].Status != "connected" || v.Hosts[2].Status != "idle" {
		t.Fatal(v.Hosts)
	}
	if len(v.Hosts[0].Slots) != 2 || v.Hosts[0].Slots[0].Key != "default" || v.Hosts[0].Slots[1].Key != "heavy" || len(v.Hosts[1].Slots) != 2 || v.Hosts[1].Slots[0].Key != "archive-lane" {
		t.Fatal(v.Hosts)
	}
	_, _ = p.State()
	rootBefore, laneBefore := p.CountFileIO()
	ops := h.Ops()
	rev := p.Revision()
	for i := 0; i < 10; i++ {
		_ = get()
	}
	rootAfter, laneAfter := p.CountFileIO()
	if h.Ops() != ops || p.Revision() != rev || laneBefore.Opens != laneAfter.Opens || laneBefore.Reads != laneAfter.Reads || rootAfter-rootBefore != 10 || laneAfter.Listings-laneBefore.Listings != 10 {
		t.Fatal("read budget", ops, h.Ops(), rootBefore, rootAfter, laneBefore, laneAfter)
	}
	t.Logf("10 cached GETs: history ops=0, root listings=%d, lane listings=%d, opens=0, reads=0; liveness stats=%d (wrapper counts, no scanner-latency claim)", rootAfter-rootBefore, laneAfter.Listings-laneBefore.Listings, laneAfter.Stats-laneBefore.Stats)
	// All guards apply to history clear too.
	if w := lockRequest(d, http.MethodPost, "/api/locks/history/clear", "{}", "127.0.0.1:12", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, body := range []string{"null", "[]", `{"unexpected":true}`, "{} {}"} {
		if w := lockRequest(d, http.MethodPost, "/api/locks/history/clear", body, "127.0.0.1:12", "http://127.0.0.1"); w.Code != 400 {
			t.Fatal(body, w.Code)
		}
	}
	before, watch := p.Watch()
	ops = h.Ops()
	w := lockRequest(d, http.MethodPost, "/api/locks/history/clear", "{}", "127.0.0.1:12", "http://127.0.0.1")
	if w.Code != 204 || h.Ops() != ops+1 {
		t.Fatal(w.Code, h.Ops(), ops)
	}
	wstestutil.WaitSignal(t, "clear revision", watch)
	v = get()
	if v.Revision <= before.Revision || len(v.Active) != 1 || len(v.Queued) != 1 || len(v.History) != 0 {
		t.Fatal(v)
	}
	rev = p.Revision()
	w = lockRequest(d, http.MethodPost, "/api/locks/history/clear", "", "127.0.0.1:12", "http://127.0.0.1")
	if w.Code != 204 || h.Ops() != ops+1 || p.Revision() != rev {
		t.Fatal("empty clear committed", w.Code)
	}
}
func TestLockProfilesGlobalReloadHostsInRAM(t *testing.T) {
	d, p, _, _ := lockHistoryFixture(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	d.config = &ConfigBackend{Options: opts}
	if !IsDaemonGlobalConfigKey(wslockremote.ProfilesConfigKey) {
		t.Fatal("profile changes are not reloaded")
	}
	write := func(raw string) {
		t.Helper()
		if err := resolver.Set(wslockremote.ProfilesConfigKey, raw, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		d.reloadAgentGlobalConfig()
	}
	write(`{"builder":{"host":"build-host","remote_root":"/srv/build"}}`)
	s, err := p.State()
	v := d.locksView(s, err)
	if len(v.Hosts) != 2 || v.Hosts[1].ID != "builder" || v.Hosts[1].Status != "idle" {
		t.Fatal(v.Hosts)
	}
	rev := p.Revision()
	d.reloadAgentGlobalConfig()
	if p.Revision() != rev {
		t.Fatal("unchanged profiles advanced revision")
	}
	write("{}")
	s, err = p.State()
	if v = d.locksView(s, err); len(v.Hosts) != 1 || p.Revision() <= rev {
		t.Fatal(v.Hosts, p.Revision())
	}
}
func TestLockTimelineRemoteActiveAndSessionAddress(t *testing.T) {
	d, p, _, _ := lockHistoryFixture(t)
	d.index = NewIndex(IndexOptions{})
	d.index.sessions["child"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "child", Project: "/repo/workspace", Branch: "topic", ParentReplyID: "parent"}, Label: "build"}}
	d.index.opts.ClosedAt = func(string) string { t.Fatal("timeline evaluated lifecycle"); return "" }
	id := uuid.NewString()
	p.Track(id, execjob.LockMeta{ExecID: "exec_one", Owner: "child", Lane: "heavy", Profile: "builder", ETA: "2m"})
	if err := p.Wake(wslockview.WakeMeta{Domain: id, Lane: "heavy", Profile: "builder", Event: "running", Remote: json.RawMessage(`{"state":"running","holder":{"pid":42}}`)}); err != nil {
		t.Fatal(err)
	}
	state, err := p.State()
	v := d.locksView(state, err)
	if v.Summary.Active != 1 || v.Summary.RemoteActive != 1 || v.Active[0].SessionAddress != "workspace/topic/build(subagent)" || v.Active[0].PID != 42 || v.Active[0].ETA != "2m" {
		t.Fatal(v)
	}
}
func TestLockStandaloneDelayedReleaseKeepsFenceHistory(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	holder, _ := publishDashboardHolder(t, root, "heavy")
	id := holder.Identity().Domain
	original := localLockFence
	t.Cleanup(func() { localLockFence = original })
	localLockFence = func(ctx context.Context, projector *wslockview.Projector, lane, domain string) error {
		if domain != id || !p.Fencing(id) {
			t.Fatal("missing mark")
		}
		return original(ctx, projector, lane, domain)
	}
	w := lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1")
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	// Reaping removes projection attribution before this delayed controller wake.
	p.Untrack(id)
	if p.LockOutcome(id) != "" {
		t.Fatal("departed mark retained")
	}
	w = releaseLockWake(t, d, fmtLockWake(id, "released", ",\"exit_code\":137"))
	rows := h.Snapshot().Entries
	if w.Code != 204 || len(rows) != 1 || rows[0].Outcome != "fenced" {
		t.Fatal(w.Code, rows)
	}
}

func TestLockFenceAttributionPrecedesWakeAndRollsBackFailure(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	holder, _ := publishDashboardHolder(t, root, "heavy")
	id := holder.Identity().Domain
	p.Track(id, execjob.LockMeta{ExecID: "exec_fenced", Owner: "lead", Lane: "heavy"})
	original := localLockFence
	t.Cleanup(func() { localLockFence = original })
	localLockFence = func(_ context.Context, _ *wslockview.Projector, _ string, domain string) error {
		if !p.Fencing(domain) {
			t.Fatal("fence invoked before attribution")
		}
		w := releaseLockWake(t, d, fmtLockWake(domain, "released", ",\"exit_code\":137"))
		if w.Code != 204 {
			t.Fatal(w.Code, w.Body.String())
		}
		return nil
	}
	w := lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1")
	if w.Code != 204 || p.LockOutcome(id) != "fenced" {
		t.Fatal(w.Code, p.LockOutcome(id))
	}
	// A succeeded fence stays on display until its attempt leaves the projection.
	if !p.Fencing(id) {
		t.Fatal("succeeded fence left the fencing display")
	}
	code := 137
	d.RecordLockFinished(execjob.LockFinish{Domain: id, Lane: "heavy", ExecID: "exec_fenced", Owner: "lead", Outcome: p.LockOutcome(id), ExitCode: &code, FinishedAt: time.Now()})
	if rows := h.Snapshot().Entries; len(rows) != 1 || rows[0].Outcome != "fenced" {
		t.Fatal(rows)
	}
	// An access-denied attempt leaves no operator attribution.
	localLockFence = func(context.Context, *wslockview.Projector, string, string) error { return wslock.ErrAccessDenied }
	failed := uuid.NewString()
	w = lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(failed, ""), "127.0.0.1:12", "http://127.0.0.1")
	assertLockCode(t, w, 409, "uac_elevation_required")
	if p.LockOutcome(failed) != "" || p.Fencing(failed) {
		t.Fatal("failed fence retained attribution")
	}
}

// These terminal-row fixtures never launch holders or consult session authority.
// Embedded interfaces make any unexpected dependency call fail the test.
type fenceRowHolders struct{ execjob.HostedHolders }
type fenceRowSessions struct{ execjob.HostedSessions }
type fenceRowService struct {
	wakeLockService
	hosted *execjob.Hosted
}

func (s *fenceRowService) CommitLockFence(domain string) (*execjob.LockFinish, error) {
	return s.hosted.CommitLockFence(domain)
}

// Completion is synchronous inside the OS callback: no scheduler timing decides
// whether the release and direct Hosted completion see provisional attribution.
func TestLockFenceCompletionDuringAction(t *testing.T) {
	for _, success := range []bool{false, true} {
		t.Run(map[bool]string{false: "denied", true: "success"}[success], func(t *testing.T) {
			d, p, h, root := lockHistoryFixture(t)
			holder, _ := publishDashboardHolder(t, root, "heavy")
			id := holder.Identity().Domain
			p.Track(id, execjob.LockMeta{ExecID: "exec_pending", Owner: "lead", Lane: "heavy"})
			service := &fenceRowService{wakeLockService: wakeLockService{p}}
			d.SetLockService(service)
			hostedPath := filepath.Join(t.TempDir(), "hosted.db")
			store, err := execjob.OpenHostedStore(hostedPath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			original := localLockFence
			t.Cleanup(func() { localLockFence = original })
			localLockFence = func(context.Context, *wslockview.Projector, string, string) error {
				if !p.Fencing(id) || p.LockOutcome(id) != "" {
					t.Fatal("provisional outcome exposed")
				}
				state, err := p.State()
				view := d.locksView(state, err)
				if !view.Summary.HasFencing || len(view.Active) != 1 || view.Active[0].State != "fencing" {
					t.Fatal(view)
				}
				w := releaseLockWake(t, d, fmtLockWake(id, "released", `,"exit_code":0`))
				if w.Code != 204 {
					t.Fatal(w.Code, w.Body.String())
				}
				code := 0
				// Direct LockFinish plus a persisted Hosted row models settlement here;
				// execjob's companion test drives the actual holder exit path.
				row := execjob.HostedJobRow{ID: "exec_pending", Owner: "lead", Tool: "exec.locked", State: execjob.HostedExited, LockDomain: id, LockLane: "heavy", LockOutcome: "pass", ExitCode: &code, EndedAt: time.Now().UnixMilli()}
				if err := store.Put(row); err != nil {
					t.Fatal(err)
				}
				hosted, err := execjob.NewHosted(execjob.HostedOptions{Store: store, Holders: fenceRowHolders{}, Sessions: fenceRowSessions{}, Locks: p})
				if err != nil {
					t.Fatal(err)
				}
				service.hosted = hosted
				t.Cleanup(func() { _ = hosted.Close() })
				d.RecordLockFinished(execjob.LockFinish{Domain: id, Lane: "heavy", ExecID: "exec_pending", Outcome: "pass", ExitCode: &code, FinishedAt: time.Now()})
				if rows := h.Snapshot().Entries; len(rows) != 1 || rows[0].Outcome != "pass" {
					t.Fatal(rows)
				}
				if !success {
					return wslock.ErrAccessDenied
				}
				return nil
			}
			w := lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1")
			want := "fenced"
			if !success {
				want = "pass"
				assertLockCode(t, w, 409, "uac_elevation_required")
			} else if w.Code != 204 {
				t.Fatal(w.Code, w.Body.String())
			}
			rows := h.Snapshot().Entries
			if len(rows) != 1 || rows[0].Outcome != want {
				t.Fatal(rows)
			}
			got, err := service.hosted.Get("lead", "exec_pending")
			if err != nil || got.LockOutcome != want {
				t.Fatal(got, err)
			}
			stored, err := store.Load()
			if err != nil || len(stored) != 1 || stored[0].LockOutcome != want {
				t.Fatal(stored, err)
			}
			if err := service.hosted.Close(); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = execjob.OpenHostedStore(hostedPath)
			if err != nil {
				t.Fatal(err)
			}
			recoveredHosted, err := execjob.NewHosted(execjob.HostedOptions{Store: store, Holders: fenceRowHolders{}, Sessions: fenceRowSessions{}})
			if err != nil {
				t.Fatal(err)
			}
			defer recoveredHosted.Close()
			got, err = recoveredHosted.Get("lead", "exec_pending")
			if err != nil || got.LockOutcome != want {
				t.Fatal(got, err)
			}
			// Recovery reads the persisted outcome, rather than a surviving projector.
			path := filepath.Join(root, wslockhistory.StoreName)
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			recovered, err := wslockhistory.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer recovered.Close()
			if got := recovered.Snapshot().Entries; len(got) != 1 || got[0].Outcome != want {
				t.Fatal(got)
			}
		})
	}
}

func TestLockHistoryFinishPropagatesWave2aAndKeepsRAMBudget(t *testing.T) {
	d, p, h, _ := lockHistoryFixture(t)
	id := uuid.NewString()
	code := 0
	now := time.Now()
	d.RecordLockFinished(execjob.LockFinish{
		Domain: id, Lane: "multi", ExecID: "exec_w2", Owner: "lead", Outcome: wslock.OutcomePass, ExitCode: &code,
		Command: "go test ./...", StartedAt: now.Add(-5 * time.Second), FinishedAt: now,
		Exclusive: true, Priority: wslock.PriorityUser, JobBreakaway: true,
	})
	rows := h.Snapshot().Entries
	if len(rows) != 1 || !rows[0].Exclusive || rows[0].Priority != wslock.PriorityUser || !rows[0].JobBreakaway {
		t.Fatalf("rows = %+v", rows)
	}
	_, _ = p.State()
	_, laneBefore := p.CountFileIO()
	opsBefore := h.Ops()
	for i := 0; i < 10; i++ {
		w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
		var v locksView
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("GET /api/locks = %d %s", w.Code, w.Body.String())
		}
		if len(v.History) != 1 || !v.History[0].Exclusive || v.History[0].Priority != wslock.PriorityUser || !v.History[0].JobBreakaway {
			t.Fatalf("history view = %+v", v.History)
		}
	}
	_, laneAfter := p.CountFileIO()
	if h.Ops() != opsBefore || laneAfter.Opens != laneBefore.Opens || laneAfter.Reads != laneBefore.Reads {
		t.Fatalf("read budget broken: ops %d->%d io %+v->%+v", opsBefore, h.Ops(), laneBefore, laneAfter)
	}
}

func TestLockExternalReleasedHistory(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	holder := dashboardLockDomain(t)
	l, err := wslock.New(filepath.Join(root, "heavy"), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	lease, err := l.Acquire(context.Background(), holder)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	defer holder.Fence(context.Background())
	id := holder.Identity().Domain
	if _, err := p.State(); err != nil {
		t.Fatal(err)
	}
	// Empty the helper domain before normal protocol release; the projector
	// still holds its last live snapshot and observes only the disappearance.
	if err := holder.Fence(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := lease.Release(); err != nil {
		t.Fatal(err)
	}
	w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	var v locksView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	rows := h.Snapshot().Entries
	if len(rows) != 1 || rows[0].AttemptID != id || rows[0].Outcome != wslock.OutcomeReleased || !rows[0].External || rows[0].PID != holder.Identity().PID || rows[0].Owner != "unknown external" {
		t.Fatal(rows)
	}
	if len(v.History) != 1 || !v.History[0].External || v.History[0].PID != rows[0].PID {
		t.Fatal(v.History)
	}
	d.RecordLockFinished(execjob.LockFinish{Domain: id, Lane: "heavy", Outcome: wslock.OutcomeFenced})
	d.drainExternalGone(p)
	if rows = h.Snapshot().Entries; len(rows) != 1 || rows[0].Outcome != wslock.OutcomeFenced {
		t.Fatal(rows)
	}
}
