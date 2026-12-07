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
	d.SetLockService(wakeLockService{p})
	h, err := wslockhistory.Open(filepath.Join(t.TempDir(), wslockhistory.StoreName), wslockhistory.WithOnChange(d.LockHistoryChanged))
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
	if len(v.Hosts) != 3 || v.Summary.Active != 1 || v.Summary.RemoteActive != 0 || v.Summary.Queued != 1 || len(v.History) != 2 || !v.Queued[0].Cancelable {
		t.Fatal(v)
	}
	if v.Hosts[0].ID != "local" || v.Hosts[1].ID != "builder" || v.Hosts[1].Status != "connected" || v.Hosts[2].Status != "idle" {
		t.Fatal(v.Hosts)
	}
	if len(v.Hosts[0].Slots) != 2 || len(v.Hosts[1].Slots) != 2 || v.Hosts[1].Slots[0].Key != "archive-lane" {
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
		if domain != id || p.LockOutcome(id) != "fenced" {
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
		if p.LockOutcome(domain) != "fenced" {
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
	if p.LockOutcome(failed) != "" {
		t.Fatal("failed fence retained attribution")
	}
}
