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
	"unicode/utf8"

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

// alertWakeService keeps the ordinary fake's passive Hand path available so
// tests detect accidental receipt echoes as well as missing wake admissions.
type alertWakeService struct {
	*alertCommandService
	wakeMu    sync.Mutex
	count     int
	resident  bool
	outcomes  []alertWakeOutcome
	calls     []composerHand
	accepted  int
	afterWake func(int)
}
type alertWakeOutcome struct {
	outcome ComposerWake
	err     error
}

func (s *alertWakeService) CompactionCount(string) (int, bool) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	return s.count, s.resident
}
func (s *alertWakeService) Wake(reply string, gen uint64, eventID, text string) (ComposerWake, error) {
	s.wakeMu.Lock()
	s.calls = append(s.calls, composerHand{reply, eventID, text, gen})
	n := len(s.calls)
	out := alertWakeOutcome{outcome: ComposerWakeAccepted}
	if n <= len(s.outcomes) {
		out = s.outcomes[n-1]
	}
	if out.err == nil && out.outcome == ComposerWakeAccepted {
		s.accepted++
	}
	hook := s.afterWake
	s.wakeMu.Unlock()
	if hook != nil {
		hook(n)
	}
	return out.outcome, out.err
}
func (s *alertWakeService) wakeList() ([]composerHand, int) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	return append([]composerHand(nil), s.calls...), s.accepted
}
func alertWakeFixture(t *testing.T) (*composerFixture, *wsalerthistory.Store, *alertWakeService) {
	t.Helper()
	f, h, base := alertCommandFixture(t)
	s := &alertWakeService{alertCommandService: base, count: 3, resident: true}
	f.d.SetComposerExec(s)
	return f, h, s
}
func waitAlertDelivery(t *testing.T, d *Daemon, id string) {
	t.Helper()
	wstestutil.Wait(t, "alert delivery settled", func() (bool, string) {
		sub := d.composerFind("livesession", "ua-"+id)
		if sub == nil {
			return false, "no sub"
		}
		sub.mu.Lock()
		defer sub.mu.Unlock()
		return sub.finalized && sub.handed && !sub.wakeOwed, sub.phase
	})
}
func runAlert(t *testing.T, d *Daemon, id string) {
	t.Helper()
	if res := historyRequest(d, "POST", "/api/alerts/"+id+"/run", ""); res.Code != 202 {
		t.Fatal(res.Code, res.Body)
	}
}
func assertAlertNudge(t *testing.T, text string, outside bool) {
	t.Helper()
	if !strings.HasPrefix(text, "[ws call_user]") {
		t.Fatal(text)
	}
	if strings.Contains(text, "Your original request") != outside {
		t.Fatal(text)
	}
	if outside && (!strings.Contains(text, "title: Check result") || !strings.Contains(text, "message: Inspect")) {
		t.Fatal(text)
	}
}

func TestAlertCommandCompletionWakeWindow(t *testing.T) {
	for _, mode := range []string{"same", "increment", "decrease", "epoch", "nonresident", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			f, h, s := alertWakeFixture(t)
			_, err := f.d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "window", ReplyID: "livesession", Title: "Check result", Message: "Inspect", Command: &wsalerthistory.Command{Label: "Run", Line: "echo hi"}})
			if err != nil {
				t.Fatal(err)
			}
			e := commandEntry(h, "window")
			id := e.AlertID
			s.wakeMu.Lock()
			switch mode {
			case "increment":
				s.count++
			case "decrease":
				s.count--
			case "nonresident":
				s.resident = false
			}
			s.wakeMu.Unlock()
			if mode == "epoch" || mode == "legacy" {
				e.AlertID = "stored-window"
				id = e.AlertID
				if mode == "epoch" {
					e.DispatchedDaemonEpoch = "foreign-daemon"
				} else {
					e.DispatchedCompactionCount = -1
				}
				if _, _, err := h.Record(e); err != nil {
					t.Fatal(err)
				}
			}
			// Admission must observe the durable completion, not a running history row.
			s.afterWake = func(int) {
				if commandEntry(h, id).Command.Status != "succeeded" {
					t.Error("wake preceded history completion")
				}
			}
			runAlert(t, f.d, id)
			waitAlertDelivery(t, f.d, id)
			calls, accepted := s.wakeList()
			if len(calls) != 1 || accepted != 1 || len(s.handList()) != 0 {
				t.Fatalf("calls=%+v accepted=%d hands=%+v", calls, accepted, s.handList())
			}
			got := calls[0]
			if got.reply != "livesession" || got.gen != e.OpenGen || got.execID != "exec:exec_a_b_c:alert-exit" {
				t.Fatal(got)
			}
			assertAlertNudge(t, got.text, mode != "same")
			if !strings.Contains(got.text, "exec_id exec_a_b_c exited with code 0") || !strings.Contains(got.text, "output:\nhi\n") {
				t.Fatal(got.text)
			}
		})
	}
}

func TestAlertCommandWakeRetry(t *testing.T) {
	for _, mode := range []string{"suppressed", "duplicate", "deferred-accepted", "deferred-suppressed", "error-accepted"} {
		t.Run(mode, func(t *testing.T) {
			f, _, s := alertWakeFixture(t)
			switch mode {
			case "suppressed":
				s.outcomes = []alertWakeOutcome{{outcome: ComposerWakeSuppressed}}
			case "duplicate":
				s.outcomes = []alertWakeOutcome{{outcome: ComposerWakeDuplicate}}
			case "deferred-accepted":
				s.outcomes = []alertWakeOutcome{{outcome: ComposerWakeDeferred}}
			case "deferred-suppressed":
				s.outcomes = []alertWakeOutcome{{outcome: ComposerWakeDeferred}, {outcome: ComposerWakeSuppressed}}
			case "error-accepted":
				s.outcomes = []alertWakeOutcome{{err: errors.New("temporary admission error")}}
			}
			s.afterWake = func(n int) {
				// Compaction between admission attempts must change the retried text.
				if n == 1 {
					s.wakeMu.Lock()
					s.count++
					s.wakeMu.Unlock()
				}
			}
			dispatchCommand(t, f.d, "retry-wake", "true")
			runAlert(t, f.d, "retry-wake")
			waitAlertDelivery(t, f.d, "retry-wake")
			calls, accepted := s.wakeList()
			want := 1
			if strings.Contains(mode, "-") {
				want = 2
			}
			wantAccepted := 0
			if strings.HasSuffix(mode, "accepted") {
				wantAccepted = 1
			}
			if len(calls) != want || accepted != wantAccepted || len(s.handList()) != 0 {
				t.Fatalf("calls=%+v accepted=%d hands=%+v", calls, accepted, s.handList())
			}
			for i, c := range calls {
				if c.execID != "exec:exec_a_b_c:alert-exit" || c.gen != 4 {
					t.Fatal(c)
				}
				if strings.Contains(c.text, "Your original request") != (i > 0) {
					t.Fatal(c.text)
				}
			}
		})
	}
}

func TestAlertCommandWakerRefusalAndExpiry(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{true: "expired", false: "refused"}[expired], func(t *testing.T) {
			f, h, s := alertWakeFixture(t)
			dispatchCommand(t, f.d, "no-wake", "true")
			if expired {
				s.mu.Lock()
				s.open = map[string]composerOpen{"livesession": {gen: 5}}
				s.mu.Unlock()
				if res := historyRequest(f.d, "POST", "/api/alerts/no-wake/run", ""); res.Code != 410 {
					t.Fatal(res.Code)
				}
			} else {
				s.launch = func(ComposerLaunch) (ComposerJob, error) { return ComposerJob{}, errors.New("refused") }
				runAlert(t, f.d, "no-wake")
				wstestutil.Wait(t, "refusal rollback", func() (bool, string) {
					c := commandEntry(h, "no-wake").Command
					return c.Status == "pending" && c.Error != "", c.Status
				})
			}
			if calls, _ := s.wakeList(); len(calls) != 0 || len(s.handList()) != 0 {
				t.Fatal(calls, s.handList())
			}
		})
	}
}

func TestAlertCommandConvertedPublicationAndNotice(t *testing.T) {
	f, h, s := alertWakeFixture(t)
	_, err := f.d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "converted", ReplyID: "livesession", Title: "Check result", Message: "Inspect", Command: &wsalerthistory.Command{Label: "Run", Line: "slow"}})
	if err != nil {
		t.Fatal(err)
	}
	// Hold Launch after conversion to prove publication does not depend on its
	// return or the submission lock held by subsequent composer bookkeeping.
	observed := make(chan bool, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	s.launch = func(req ComposerLaunch) (ComposerJob, error) {
		if req.OnConvert == nil {
			observed <- false
		} else {
			before := h.Ops()
			req.OnConvert("converted-exec")
			e, ok := h.CommandByExec("converted-exec")
			revision := e.Command.Revision
			req.OnConvert("converted-exec")
			e2, _ := h.CommandByExec("converted-exec")
			observed <- ok && e.AlertID == "converted" && before == h.Ops() && e2.Command.Revision == revision
		}
		<-release
		return ComposerJob{ExecID: "converted-exec", State: "running", Async: true}, nil
	}
	s.jobs["converted-exec"] = ComposerJob{ExecID: "converted-exec", State: "running", Async: true}
	runAlert(t, f.d, "converted")
	wstestutil.Wait(t, "mapping visible before Launch returns", func() (bool, string) {
		select {
		case ok := <-observed:
			if !ok {
				t.Fatal("mapping missing or conversion wrote SQLite")
			}
			return true, "published"
		default:
			return false, "waiting for conversion"
		}
	})
	inside := f.d.AlertExecNotice("livesession", "converted-exec", "[ws exec] finished")
	if !strings.HasPrefix(inside, "[ws call_user]") || strings.Contains(inside, "Your original request") || !strings.Contains(inside, "[ws exec] finished") {
		t.Fatal(inside)
	}
	s.wakeMu.Lock()
	s.count++
	s.wakeMu.Unlock()
	outside := f.d.AlertExecNotice("livesession", "converted-exec", "notice")
	if !strings.Contains(outside, "title: Check result") || !strings.Contains(outside, "message: Inspect") || !strings.Contains(outside, "Your original request") {
		t.Fatal(outside)
	}
	for _, tc := range []struct{ owner, exec string }{{"other", "converted-exec"}, {"livesession", "unknown"}} {
		if got := f.d.AlertExecNotice(tc.owner, tc.exec, "untouched"); got != "untouched" {
			t.Fatal(got)
		}
	}
	unblock()
	s.mu.Lock()
	zero := 0
	s.jobs["converted-exec"] = ComposerJob{ExecID: "converted-exec", State: "exited", Async: true, ExitCode: &zero}
	s.mu.Unlock()
	wstestutil.Wait(t, "converted completion settled", func() (bool, string) {
		sub := f.d.composerFind("livesession", "ua-converted")
		sub.mu.Lock()
		defer sub.mu.Unlock()
		return sub.finalized, sub.phase
	})
	if calls, _ := s.wakeList(); len(calls) != 0 || len(s.handList()) != 0 {
		t.Fatal(calls, s.handList())
	}
}

func TestAlertCommandStandingAndTypedStayPassive(t *testing.T) {
	f := startUserCommandFixture(t)
	s := &alertWakeService{alertCommandService: &alertCommandService{composerFake: f.svc, root: f.users.root}, resident: true}
	f.d.SetComposerExec(s)
	c := f.register(t, "standing", "true")
	if res := f.run(c.ID, c.Revision, "standing-wake-01", false); res.Code != 202 {
		t.Fatal(res.Code, res.Body)
	}
	if res := composerPost(f.d, "typed-wake-0001", "!true"); res.Code != 202 {
		t.Fatal(res.Code, res.Body)
	}
	wstestutil.Wait(t, "two passive receipts", func() (bool, string) { return len(s.handList()) == 2, "waiting for Hand" })
	if calls, _ := s.wakeList(); len(calls) != 0 {
		t.Fatal(calls)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, req := range s.launches {
		if req.OnConvert != nil {
			t.Fatal("non-alert conversion hook")
		}
	}
}

func TestAlertCommandNudgeBoundsAndLabel(t *testing.T) {
	e := wsalerthistory.Entry{AlertID: "bounded", Title: strings.Repeat("€", 200), Message: strings.Repeat("界", 1500), Command: &wsalerthistory.Command{}}
	text := alertCommandNudge(e, false, "receipt")
	if !utf8.ValidString(text) || strings.Contains(text, "label:") || !strings.Contains(text, "title: "+strings.Repeat("€", 170)+" …[cut at 510 of 600 bytes]\n") || !strings.Contains(text, "message: "+strings.Repeat("界", 1365)+" …[cut at 4095 of 4500 bytes]\n") || !strings.HasSuffix(text, "\n\nreceipt") {
		t.Fatal(text)
	}
	e.Command.Label = "Check"
	text = alertCommandNudge(e, true, "receipt")
	if !strings.Contains(text, "(label: Check)") || strings.Contains(text, "Your original request") {
		t.Fatal(text)
	}
	e.Command = nil
	e.Title = " "
	e.Message = "\n"
	if text = alertCommandNudge(e, false, "receipt"); strings.Contains(text, "Your original request") || strings.Contains(text, "label:") {
		t.Fatal(text)
	}
}

func TestAlertCommandSameWindowRules(t *testing.T) {
	f, _, s := alertWakeFixture(t)
	e := wsalerthistory.Entry{ReplyID: "livesession", DispatchedDaemonEpoch: f.d.composer.daemonEpoch(), DispatchedCompactionCount: 3}
	for _, tc := range []struct {
		name            string
		epoch           string
		stored, current int
		resident, want  bool
	}{
		{"same", e.DispatchedDaemonEpoch, 3, 3, true, true},
		{"zero", e.DispatchedDaemonEpoch, 0, 0, true, true},
		{"increment", e.DispatchedDaemonEpoch, 3, 4, true, false},
		{"decrease", e.DispatchedDaemonEpoch, 3, 2, true, false},
		{"negative", e.DispatchedDaemonEpoch, -1, 3, true, false},
		{"empty-epoch", "", 3, 3, true, false},
		{"foreign-epoch", "foreign", 3, 3, true, false},
		{"nonresident", e.DispatchedDaemonEpoch, 3, 3, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.wakeMu.Lock()
			s.count, s.resident = tc.current, tc.resident
			s.wakeMu.Unlock()
			row := e
			row.DispatchedDaemonEpoch, row.DispatchedCompactionCount = tc.epoch, tc.stored
			if got := f.d.alertSameWindow(row); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
	f.d.SetComposerExec(s.alertCommandService)
	if f.d.alertSameWindow(e) {
		t.Fatal("reader absent")
	}
	f.d.SetComposerExec(nil)
	if f.d.alertSameWindow(e) {
		t.Fatal("service absent")
	}
}

func TestAlertCommandPrepareWindowStamp(t *testing.T) {
	f, _, s := alertWakeFixture(t)
	for _, mode := range []string{"reader", "not-resident", "no-reader"} {
		t.Run(mode, func(t *testing.T) {
			s.wakeMu.Lock()
			s.resident = mode != "not-resident"
			s.wakeMu.Unlock()
			if mode == "no-reader" {
				f.d.SetComposerExec(s.alertCommandService)
			}
			var a UserAlert
			// json:"-" also excludes the exported Go field spellings, not just snake case.
			if err := json.Unmarshal([]byte(`{"reply_id":"livesession","dispatched_daemon_epoch":"forged","dispatched_compaction_count":999,"DispatchedDaemonEpoch":"forged","DispatchedCompactionCount":999,"command":{"label":"Run","line":"true"}}`), &a); err != nil {
				t.Fatal(err)
			}
			if a.DispatchedDaemonEpoch != "" || a.DispatchedCompactionCount != 0 {
				t.Fatalf("sender set private fields: %+v", a)
			}
			a.DispatchedDaemonEpoch, a.DispatchedCompactionCount = "forged", 999
			got, err := f.d.prepareAlertCommand(a)
			want := -1
			if mode == "reader" {
				want = 3
			}
			if err != nil || got.DispatchedDaemonEpoch != f.d.composer.daemonEpoch() || got.DispatchedCompactionCount != want {
				t.Fatal(got, err)
			}
			got.Command = nil
			plain, err := f.d.prepareAlertCommand(got)
			// Command-less alerts keep the zero window (history normalizes it to -1).
			if err != nil || plain.DispatchedDaemonEpoch != "" || plain.DispatchedCompactionCount != 0 {
				t.Fatal(plain, err)
			}
		})
	}
}
