package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type alertCommandService struct {
	*composerFake
	root string
}

func (s *alertCommandService) Root(reply string) (string, uint64, error) {
	gen, err := s.Open(reply)
	s.mu.Lock()
	root := s.root
	s.mu.Unlock()
	return root, gen, err
}

func alertCommandFixture(t *testing.T) (*composerFixture, *wsalerthistory.Store, *alertCommandService) {
	t.Helper()
	f := startComposerFixture(t)
	h := bindTestAlertHistory(t, f.d)
	s := &alertCommandService{f.svc, t.TempDir()}
	f.d.SetComposerExec(s)
	return f, h, s
}
func dispatchCommand(t *testing.T, d *Daemon, id, line string) wsalerthistory.Entry {
	t.Helper()
	_, err := d.DispatchUserAlert(context.Background(), UserAlert{AlertID: id, ReplyID: "livesession", Message: "Inspect", Command: &wsalerthistory.Command{Label: "Run", Line: line}})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range d.alertHistory.Load().Snapshot().Entries {
		if e.AlertID == id {
			return e
		}
	}
	t.Fatal("history missing")
	return wsalerthistory.Entry{}
}
func commandEntry(h *wsalerthistory.Store, id string) wsalerthistory.Entry {
	for _, e := range h.Snapshot().Entries {
		if e.AlertID == id {
			return e
		}
	}
	return wsalerthistory.Entry{}
}

func TestAlertCommandConcurrentRunCompletionAndSSE(t *testing.T) {
	f, h, s := alertCommandFixture(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	s.launch = func(req ComposerLaunch) (ComposerJob, error) {
		close(entered)
		<-release
		z := 0
		return ComposerJob{ExecID: "one-job", State: "exited", ExitCode: &z}, nil
	}
	e := dispatchCommand(t, f.d, "atomic", "echo hi")
	if e.OpenGen != 4 || e.WorktreeRoot != s.root || e.Command.Cwd != s.root {
		t.Fatalf("authority %+v", e)
	}
	rev, _ := f.d.alertHistoryHub.current()
	seq, _, _, unsub := f.d.LocalAlertSink().subscribe()
	defer unsub()
	const n = 12
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- historyRequest(f.d, "POST", "/api/alerts/atomic/run", "").Code }()
	}
	wg.Wait()
	close(codes)
	accepted, conflicts := 0, 0
	for code := range codes {
		if code == 202 {
			accepted++
		} else if code == 409 {
			conflicts++
		} else {
			t.Errorf("status %d", code)
		}
	}
	if accepted != 1 || conflicts != n-1 {
		t.Fatal(accepted, conflicts)
	}
	wstestutil.WaitSignal(t, "single Launch entered", entered)
	unblock()
	wstestutil.Wait(t, "completion and receipt", func() (bool, string) {
		e := commandEntry(h, "atomic")
		return e.Command.Status == "succeeded" && len(s.handList()) == 1, e.Command.Status
	})
	if s.launchCount() != 1 {
		t.Fatal(s.launchCount())
	}
	after, events, _ := f.d.LocalAlertSink().since(seq)
	if after <= seq || len(events) < 2 {
		t.Fatal("missing update events", events)
	}
	var lastRevision uint64
	for _, ev := range events {
		if ev.event != "user-alert-update" {
			t.Fatal(ev.event)
		}
		var update struct {
			Command wsalerthistory.Command `json:"command"`
		}
		if err := json.Unmarshal(ev.payload, &update); err != nil {
			t.Fatal(err)
		}
		if update.Command.Revision <= lastRevision {
			t.Fatalf("unordered command revisions: %+v", update.Command)
		}
		lastRevision = update.Command.Revision
	}
	if r, _ := f.d.alertHistoryHub.current(); r < rev+2 {
		t.Fatal("missing history revision", r, rev)
	}
	// A delayed publisher must not regress the live-ring replay either.
	f.d.publishAlertCommand(e)
	if got := f.d.LocalAlertSink().Pending()[0].Command; got.Status != "succeeded" || got.Revision != lastRevision {
		t.Fatalf("replay regressed: %+v", got)
	}
	before := h.Ops()
	for i := 0; i < 5; i++ {
		res := historyRequest(f.d, "GET", "/api/alerts/history", "")
		if res.Code != 200 {
			t.Fatal(res.Code)
		}
	}
	if h.Ops() != before {
		t.Fatal("GET wrote to store")
	}
}

func TestAlertCommandRefusalRollbackAndFence(t *testing.T) {
	f, h, s := alertCommandFixture(t)
	s.launch = func(ComposerLaunch) (ComposerJob, error) {
		return ComposerJob{}, errors.New("transient admission refusal")
	}
	dispatchCommand(t, f.d, "retry", "true")
	if res := historyRequest(f.d, "POST", "/api/alerts/retry/run", ""); res.Code != 202 {
		t.Fatal(res.Code, res.Body)
	}
	wstestutil.Wait(t, "refusal rolled back", func() (bool, string) {
		e := commandEntry(h, "retry")
		return e.Command.Status == "pending" && s.launchCount() == 1, e.Command.Status
	})
	s.mu.Lock()
	s.launch = nil
	s.mu.Unlock()
	if res := historyRequest(f.d, "POST", "/api/alerts/retry/run", ""); res.Code != 202 {
		t.Fatal(res.Code, res.Body)
	}
	wstestutil.Wait(t, "retry succeeded", func() (bool, string) { v := commandEntry(h, "retry").Command.Status; return v == "succeeded", v })
	for _, change := range []string{"gen", "root", "closed"} {
		t.Run(change, func(t *testing.T) {
			id := "stale-" + change
			dispatchCommand(t, f.d, id, "true")
			oldRoot := s.root
			s.mu.Lock()
			switch change {
			case "gen":
				s.open = map[string]composerOpen{"livesession": {gen: 5}}
			case "closed":
				s.open = map[string]composerOpen{"livesession": {err: errors.New("closed")}}
			case "root":
				s.root = t.TempDir()
			}
			s.mu.Unlock()
			{
				res := historyRequest(f.d, "POST", "/api/alerts/"+id+"/run", "")
				if res.Code != 410 {
					t.Fatal(res.Code, res.Body)
				}
				if commandEntry(h, id).Command.Status != "expired" {
					t.Fatal("not expired")
				}
			}
			s.mu.Lock()
			s.open = nil
			s.root = oldRoot
			s.mu.Unlock()
		})
	}
	dir := filepath.Join(s.root, "child")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	_, err := f.d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "cwd-gone", ReplyID: "livesession", Message: "Inspect", Command: &wsalerthistory.Command{Label: "Run", Line: "true", Cwd: "child"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if res := historyRequest(f.d, "POST", "/api/alerts/cwd-gone/run", ""); res.Code != 410 {
		t.Fatal(res.Code, res.Body)
	}
}

func TestAlertCommandAsyncAndPrunedSettlement(t *testing.T) {
	for _, pruned := range []bool{false, true} {
		t.Run(map[bool]string{false: "completion", true: "lost"}[pruned], func(t *testing.T) {
			f, h, s := alertCommandFixture(t)
			s.launch = func(ComposerLaunch) (ComposerJob, error) {
				return ComposerJob{ExecID: "async-job", State: "running", Async: true}, nil
			}
			s.jobs = map[string]ComposerJob{"async-job": {ExecID: "async-job", State: "running", Async: true}}
			dispatchCommand(t, f.d, "async", "slow")
			if res := historyRequest(f.d, "POST", "/api/alerts/async/run", ""); res.Code != 202 {
				t.Fatal(res.Code)
			}
			wstestutil.Wait(t, "converted exec id", func() (bool, string) {
				c := commandEntry(h, "async").Command
				return c.Status == "running" && c.ExecID == "async-job", c.Status + "/" + c.ExecID
			})
			s.mu.Lock()
			if pruned {
				delete(s.jobs, "async-job")
			} else {
				z := 0
				s.jobs["async-job"] = ComposerJob{ExecID: "async-job", State: "exited", ExitCode: &z, Async: true}
			}
			s.mu.Unlock()
			want := "succeeded"
			if pruned {
				want = "lost"
			}
			wstestutil.Wait(t, "async settlement", func() (bool, string) { v := commandEntry(h, "async").Command.Status; return v == want, v })
			if len(s.handList()) != 0 {
				t.Fatal("async completion added a second receipt")
			}
		})
	}
}

func TestAlertCommandDispatchAndAccess(t *testing.T) {
	f, h, s := alertCommandFixture(t)
	_, err := f.d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "livesession", Command: &wsalerthistory.Command{Label: "Bad", Line: "true", Cwd: "../"}})
	if err == nil || len(h.Snapshot().Entries) != 0 {
		t.Fatal("escaped cwd admitted")
	}
	// Metadata supplied over the machine endpoint cannot set execution state.
	raw := `{"alert_id":"internal","reply_id":"livesession","open_gen":999,"worktree_root":"/escape","command":{"label":"Run","line":"true","status":"succeeded","exec_id":"forged"}}`
	r := httptest.NewRequest("POST", "http://127.0.0.1/internal/user-alert", strings.NewReader(raw))
	r.RemoteAddr = "127.0.0.1:1234"
	f.d.endpoint.Token = "internal-secret"
	r.Header.Set("Authorization", "Bearer internal-secret")
	w := httptest.NewRecorder()
	f.d.handleInternalUserAlert(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	e := commandEntry(h, "internal")
	if e.OpenGen != 4 || e.WorktreeRoot != s.root || e.Command.Status != "pending" || e.Command.ExecID != "" {
		t.Fatalf("forged %+v %+v", e, e.Command)
	}
	for _, tc := range []struct {
		remote, origin string
		cookie         bool
		want           int
	}{
		{"127.0.0.1:1", "http://127.0.0.1", false, 401}, {"10.0.0.1:1", "http://127.0.0.1", true, 404}, {"127.0.0.1:1", "http://evil.example", true, 403},
	} {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/alerts/internal/run", nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("Origin", tc.origin)
		if tc.cookie {
			r.AddCookie(authCookie(t, f.d))
		}
		w := httptest.NewRecorder()
		f.d.handleAlertRun(w, r, "internal")
		if w.Code != tc.want {
			t.Fatalf("%+v: %d", tc, w.Code)
		}
	}
	before := h.Ops()
	w = historyRequest(f.d, "GET", "/api/alerts/history", "")
	var body map[string]any
	if err = json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if h.Ops() != before {
		t.Fatal("history touched storage")
	}
}
