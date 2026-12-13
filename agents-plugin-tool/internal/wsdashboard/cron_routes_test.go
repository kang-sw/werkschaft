package wsdashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscron"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// cronTestPrompt is a schedule prompt no stream event may ever carry.
const cronTestPrompt = "SECRET-cron-prompt-body"

// cronTestSessions is every conversation as a live lead whose Deliver only
// suppresses: a fired one-shot schedule is then removed, a recurring one
// counts a drop.
type cronTestSessions struct{}

func (cronTestSessions) IsLead(string) (bool, error) { return true, nil }
func (cronTestSessions) Exists(string) bool          { return true }
func (cronTestSessions) Deliver(string, wsinbox.Cron, string) (wscron.Delivery, error) {
	return wscron.Suppressed, nil
}
func (cronTestSessions) HeldSchedules(string) []string { return nil }

// cronTestService is the command layer's adapter over a real scheduler.
type cronTestService struct{ s *wscron.Scheduler }

func (c cronTestService) List(replyID string) ([]wscron.DashboardInfo, error) {
	return c.s.ListDashboard(replyID), nil
}

func (c cronTestService) Delete(replyID, id string) error { return c.s.Delete(replyID, id) }

// cronTestStart is the frozen time every cron fixture starts at, so the
// computed fire times never depend on the wall clock.
var cronTestStart = time.Date(2026, 3, 4, 10, 30, 0, 0, time.UTC)

// cronTestClock is a manual scheduler clock: Advance moves the time and runs
// each timer then due, in order, on the caller's goroutine.
type cronTestClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*cronTestTimer
}

type cronTestTimer struct {
	c    *cronTestClock
	at   time.Time
	f    func()
	done bool
}

func (t *cronTestTimer) Stop() bool {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	was := !t.done
	t.done = true
	return was
}

func (c *cronTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *cronTestClock) AfterFunc(d time.Duration, f func()) wscron.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &cronTestTimer{c: c, at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return t
}

func (c *cronTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	target := c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var due *cronTestTimer
		for _, t := range c.timers {
			if !t.done && !t.at.After(target) && (due == nil || t.at.Before(due.at)) {
				due = t
			}
		}
		if due == nil {
			c.now = target
			c.mu.Unlock()
			return
		}
		due.done = true
		if due.at.After(c.now) {
			c.now = due.at
		}
		c.mu.Unlock()
		due.f()
	}
}

type cronFixture struct {
	*composerFixture
	sched *wscron.Scheduler
	clock *cronTestClock
}

// openCronScheduler starts a scheduler over the store at path, loading what
// it holds, as the daemon's start does.
func openCronScheduler(t *testing.T, path string, clock *cronTestClock) *wscron.Scheduler {
	t.Helper()
	store, err := wscron.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	sched, err := wscron.New(wscron.Options{Store: store, Sessions: cronTestSessions{}, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	return sched
}

// startCronFixture binds a real scheduler to the daemon as the command layer
// does: the change observer, then the dashboard service.
func startCronFixture(t *testing.T, options ...func(*DaemonOptions)) *cronFixture {
	t.Helper()
	return bindCronFixture(t, startComposerFixture(t, options...), filepath.Join(t.TempDir(), wscron.StoreName), &cronTestClock{now: cronTestStart})
}

func bindCronFixture(t *testing.T, f *composerFixture, path string, clock *cronTestClock) *cronFixture {
	t.Helper()
	sched := openCronScheduler(t, path, clock)
	t.Cleanup(func() {
		sched.SetOnChange(nil)
		_ = sched.Close()
	})
	sched.SetOnChange(f.d.CronChanged)
	f.d.SetCron(cronTestService{s: sched})
	return &cronFixture{composerFixture: f, sched: sched, clock: clock}
}

func (f *cronFixture) add(t *testing.T, owner, name, expr string) string {
	t.Helper()
	id, _, err := f.sched.Add(owner, name, expr, cronTestPrompt, "")
	if err != nil {
		t.Fatalf("add %s: %v", name, err)
	}
	return id
}

func (f *cronFixture) list(t *testing.T) cronList {
	t.Helper()
	res := composerGet(f.d, "/s/livesession/cron")
	if res.Code != http.StatusOK {
		t.Fatalf("cron list: %d %s", res.Code, res.Body)
	}
	if cc := res.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	var l cronList
	if err := json.Unmarshal(res.Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func cronDelete(d *Daemon, replyID, id string) *httptest.ResponseRecorder {
	return composerHTTP(d, http.MethodPost, "/s/"+replyID+"/cron/"+id+"/delete", "", "http://127.0.0.1", "127.0.0.1:1234", nil)
}

func TestCronRoutesListContract(t *testing.T) {
	f := startCronFixture(t)
	if l := f.list(t); l.Rev == "" || l.Rev == "0" || l.Rev != f.d.cronRev("livesession") || len(l.Jobs) != 0 {
		t.Fatalf("empty list: %+v, daemon %q", l, f.d.cronRev("livesession"))
	}
	hourly := f.add(t, "livesession", "hourly", "@hourly")
	yearly := f.add(t, "livesession", "yearly", "0 0 1 1 *")
	daily := f.add(t, "livesession", "daily", "@daily")
	once, _, err := f.sched.AddAt("livesession", "wake", "wake prompt", f.clock.Now().Add(400*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	f.add(t, "boardsession", "theirs", "@hourly")

	res := composerGet(f.d, "/s/livesession/cron")
	var raw struct {
		Rev  string           `json:"rev"`
		Jobs []map[string]any `json:"jobs"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	want := []string{"created_at", "dropped", "expr", "id", "last_at", "name", "next_at", "once", "pending", "prompt", "tz", "at"}
	sort.Strings(want)
	for _, job := range raw.Jobs {
		var keys []string
		for k := range job {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if !slices.Equal(keys, want) {
			t.Fatalf("job keys = %v, want %v", keys, want)
		}
	}
	l := f.list(t)
	if l.Rev == "" || l.Rev == "0" || l.Rev != f.d.cronRev("livesession") {
		t.Fatalf("rev = %q, daemon %q", l.Rev, f.d.cronRev("livesession"))
	}
	var ids []string
	var prev time.Time
	for i, j := range l.Jobs {
		ids = append(ids, j.ID)
		next, err := time.Parse(time.RFC3339, j.NextAt)
		if err != nil {
			t.Fatalf("next_at %q: %v", j.NextAt, err)
		}
		if i > 0 && (next.Before(prev) || next.Equal(prev) && j.ID < l.Jobs[i-1].ID) {
			t.Fatalf("not soonest-first then id: %+v", l.Jobs)
		}
		prev = next
	}
	all := []string{hourly, yearly, daily, once}
	slices.Sort(all)
	slices.Sort(ids)
	if !slices.Equal(ids, all) {
		t.Fatalf("ids = %v, want this lead's %v only", ids, all)
	}
	for _, j := range l.Jobs {
		switch j.ID {
		case hourly:
			if j.Name != "hourly" || j.Expr != "@hourly" || j.TZ != "UTC" || j.Once || j.At != "" || j.Prompt != cronTestPrompt || j.CreatedAt == "" || j.LastAt != "" || j.Pending || j.Dropped != 0 {
				t.Fatalf("recurring job = %+v", j)
			}
		case once:
			if j.Name != "wake" || !j.Once || j.Expr != "" || j.At == "" || j.NextAt != j.At || j.Prompt != "wake prompt" {
				t.Fatalf("one-shot job = %+v", j)
			}
		}
	}
	// Only the list itself is a route.
	if res := composerGet(f.d, "/s/livesession/cron/"+hourly); res.Code != http.StatusNotFound {
		t.Fatalf("GET cron/<id>: %d", res.Code)
	}
}

func TestCronRoutesDeleteBumpsTheRevision(t *testing.T) {
	f := startCronFixture(t)
	a := f.add(t, "livesession", "a", "@hourly")
	b := f.add(t, "livesession", "b", "@daily")
	before := f.list(t).Rev

	res := cronDelete(f.d, "livesession", a)
	var del cronDeleted
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &del) != nil || !del.OK || del.Rev == before || del.Rev == "0" {
		t.Fatalf("delete: %d %s (was %s)", res.Code, res.Body, before)
	}
	if l := f.list(t); l.Rev != del.Rev || len(l.Jobs) != 1 || l.Jobs[0].ID != b {
		t.Fatalf("after delete: %+v (delete rev %s)", l, del.Rev)
	}
	if res := cronDelete(f.d, "livesession", a); res.Code != http.StatusNotFound {
		t.Fatalf("second delete: %d %s", res.Code, res.Body)
	}
	// Another lead's schedule is unknown here and stays.
	theirs := f.add(t, "boardsession", "theirs", "@hourly")
	if res := cronDelete(f.d, "livesession", theirs); res.Code != http.StatusNotFound {
		t.Fatalf("another lead's schedule: %d", res.Code)
	}
	if n := len(f.sched.ListDashboard("boardsession")); n != 1 {
		t.Fatalf("another lead's schedule was deleted: %d left", n)
	}
	// A name is never a key here, an unknown action is no route.
	if res := cronDelete(f.d, "livesession", "b"); res.Code != http.StatusNotFound {
		t.Fatalf("delete by name: %d", res.Code)
	}
	if res := composerHTTP(f.d, http.MethodPost, "/s/livesession/cron/"+b+"/run", "", "http://127.0.0.1", "127.0.0.1:1", nil); res.Code != http.StatusNotFound {
		t.Fatalf("unknown action: %d", res.Code)
	}
	if res := composerHTTP(f.d, http.MethodPost, "/s/livesession/cron", "", "http://127.0.0.1", "127.0.0.1:1", nil); res.Code != http.StatusNotFound {
		t.Fatalf("POST to the list: %d", res.Code)
	}
	if n := len(f.sched.ListDashboard("livesession")); n != 1 {
		t.Fatalf("a refused request deleted a schedule: %d left", n)
	}
	// The last one gone is a change too: a new revision, never a repeat.
	res = cronDelete(f.d, "livesession", b)
	var last cronDeleted
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &last) != nil || last.Rev == "0" || last.Rev == del.Rev || last.Rev == before {
		t.Fatalf("last delete: %d %s (earlier %s, %s)", res.Code, res.Body, before, del.Rev)
	}
	if l := f.list(t); l.Rev != last.Rev || len(l.Jobs) != 0 {
		t.Fatalf("emptied list: %+v, want rev %s", l, last.Rev)
	}
}

func TestCronRoutesAuthority(t *testing.T) {
	f := startCronFixture(t)
	id := f.add(t, "livesession", "a", "@hourly")
	del := "/s/livesession/cron/" + id + "/delete"
	for _, tc := range []struct {
		name, method, path, origin, remote string
		header                             map[string]string
		code                               int
	}{
		{"LAN list", http.MethodGet, "/s/livesession/cron", "", "192.0.2.1:9", nil, 401},
		{"LAN delete", http.MethodPost, del, "http://127.0.0.1", "192.0.2.1:9", nil, 401},
		{"delete without origin", http.MethodPost, del, "", "127.0.0.1:1", nil, 403},
		{"cross-origin delete", http.MethodPost, del, "http://evil.test", "127.0.0.1:1", nil, 403},
		{"cross-site list", http.MethodGet, "/s/livesession/cron", "", "127.0.0.1:1", map[string]string{"Sec-Fetch-Site": "cross-site"}, 405},
		{"cross-origin list", http.MethodGet, "/s/livesession/cron", "http://evil.test", "127.0.0.1:1", nil, 405},
		{"PUT", http.MethodPut, del, "http://127.0.0.1", "127.0.0.1:1", nil, 405},
		{"non-hosted session", http.MethodGet, "/s/boardsession/cron", "", "127.0.0.1:1", nil, 404},
		{"malformed session", http.MethodGet, "/s/bad%20id/cron", "", "127.0.0.1:1", nil, 404},
	} {
		if res := composerHTTP(f.d, tc.method, tc.path, "", tc.origin, tc.remote, tc.header); res.Code != tc.code {
			t.Fatalf("%s: %d %s, want %d", tc.name, res.Code, res.Body, tc.code)
		}
	}
	// A closed lead serves nothing and deletes nothing.
	f.svc.mu.Lock()
	f.svc.open = map[string]composerOpen{"livesession": {err: errors.New("closed")}}
	f.svc.mu.Unlock()
	if res := composerGet(f.d, "/s/livesession/cron"); res.Code != http.StatusNotFound {
		t.Fatalf("closed lead list: %d", res.Code)
	}
	if res := cronDelete(f.d, "livesession", id); res.Code != http.StatusNotFound {
		t.Fatalf("closed lead delete: %d", res.Code)
	}
	f.svc.mu.Lock()
	f.svc.open = nil
	f.svc.mu.Unlock()
	if n := len(f.sched.ListDashboard("livesession")); n != 1 {
		t.Fatalf("a refused request deleted the schedule: %d left", n)
	}
	f.d.SetCron(nil)
	if res := composerGet(f.d, "/s/livesession/cron"); res.Code != http.StatusServiceUnavailable {
		t.Fatalf("unbound service: %d", res.Code)
	}
	if f.d.cronRev("livesession") != "" {
		t.Fatal("a revision without a service")
	}
	f.d.SetCron(cronTestService{s: f.sched})
	if f.d.cronRev("") != "" {
		t.Fatal("a revision for no session")
	}
}

// cronRevs returns the revisions of the cron events in got, failing on a
// payload that is not exactly {"rev": "<opaque>"}.
func cronRevs(t *testing.T, got []sseEvent) []string {
	t.Helper()
	var out []string
	for _, ev := range got {
		if strings.Contains(ev.data, cronTestPrompt) {
			t.Fatalf("a stream event carried a schedule prompt: %s %s", ev.name, ev.data)
		}
		if ev.name != "cron" {
			continue
		}
		var p map[string]string
		if err := json.Unmarshal([]byte(ev.data), &p); err != nil || len(p) != 1 || p["rev"] == "" {
			t.Fatalf("cron event %q: %v", ev.data, err)
		}
		out = append(out, p["rev"])
	}
	return out
}

// waitCronEvent reads events until a cron event arrives and returns every
// cron revision read on the way.
func waitCronEvent(t *testing.T, events <-chan sseEvent, what string) []string {
	t.Helper()
	var revs []string
	waitFor(t, what, func() bool {
		got, _ := collect(events)
		revs = append(revs, cronRevs(t, got)...)
		return len(revs) > 0
	})
	return revs
}

// TestCronEventOnTheLocalStream: a local session stream sends the lead's
// opaque cron revision on connect and after each change of that lead's
// schedules, never another lead's, and never a prompt.
func TestCronEventOnTheLocalStream(t *testing.T) {
	f := startCronFixture(t)
	register(t, f.dir, "peersession", f.project, time.Now())
	reg, err := ReadRegistration(f.dir, "peersession")
	if err != nil {
		t.Fatal(err)
	}
	reg.Hosted = true
	if err := WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	f.src.setPage("peersession", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "peersession")})
	f.d.Index().Refresh()
	waitFor(t, "the peer session", func() bool { s, ok := f.d.Index().Session("peersession"); return ok && s.Hosted })

	live := openSSE(t, f.base+"/s/livesession/events")
	peer := openSSE(t, f.base+"/s/peersession/events")
	if got := waitCronEvent(t, live, "the cron revision on connect"); !slices.Equal(got, []string{f.d.cronRev("livesession")}) || got[0] == "0" {
		t.Fatalf("on connect: %v", got)
	}
	waitCronEvent(t, peer, "the peer's cron revision on connect")

	// The peer's change moves only the peer's revision: the live stream, which
	// sends on a difference only, has nothing to send.
	liveRev := f.d.cronRev("livesession")
	f.add(t, "peersession", "theirs", "@hourly")
	if got := waitCronEvent(t, peer, "the peer's cron event"); len(got) != 1 || got[0] != f.d.cronRev("peersession") || got[0] == "0" {
		t.Fatalf("peer after its add: %v", got)
	}
	if f.d.cronRev("livesession") != liveRev {
		t.Fatal("another lead's change moved this lead's revision")
	}

	id := f.add(t, "livesession", "mine", "@hourly")
	added := waitCronEvent(t, live, "the cron event after an add")
	if len(added) != 1 || added[0] != f.d.cronRev("livesession") || added[0] == liveRev {
		t.Fatalf("after the add (and the peer's earlier one): %v", added)
	}
	res := cronDelete(f.d, "livesession", id)
	var del cronDeleted
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &del) != nil {
		t.Fatalf("delete: %d %s", res.Code, res.Body)
	}
	if got := waitCronEvent(t, live, "the cron event after a delete"); !slices.Equal(got, []string{del.Rev}) {
		t.Fatalf("after the delete: %v, want [%s]", got, del.Rev)
	}
	// The peer stream saw neither of this lead's changes.
	f.d.ExecJobsChanged()
	waitFor(t, "the peer stream's exec wake", func() bool {
		got, _ := collect(peer)
		if revs := cronRevs(t, got); len(revs) != 0 {
			t.Fatalf("this lead's changes reached the peer stream: %v", revs)
		}
		for _, ev := range got {
			if ev.name == "execjobs" {
				return true
			}
		}
		return false
	})
}

// TestCronEventNeverOnALANStream: a LAN viewer's session stream is sent no
// cron revision, on connect or after a change.
func TestCronEventNeverOnALANStream(t *testing.T) {
	f := startCronFixture(t, func(o *DaemonOptions) { o.LAN = true })
	token, err := f.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lan := openSSEWith(t, &http.Client{Transport: &http.Transport{Proxy: nil}}, f.base+"/s/livesession/events", func(r *http.Request) {
		r.Host = "192.0.2.20:43210"
		r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
	})
	// The stream evaluates the exec and cron revisions in the same pass:
	// once the execjobs event that follows the change arrives, a cron event
	// for that change would have been written with it.
	waitExec := func(what string) {
		t.Helper()
		waitFor(t, what, func() bool {
			got, _ := collect(lan)
			if revs := cronRevs(t, got); len(revs) != 0 {
				t.Fatalf("a LAN stream was sent cron revisions: %v", revs)
			}
			for _, ev := range got {
				if ev.name == "execjobs" {
					return true
				}
			}
			return false
		})
	}
	waitExec("the LAN stream's connect")
	f.add(t, "livesession", "mine", "@hourly")
	f.d.ExecJobsChanged()
	waitExec("the LAN stream's wake after a change")
}

// startBootLoadedCronFixture persists add's schedules through one scheduler,
// closes it, and binds a second one over the same store, as a daemon restart
// does: the bound scheduler holds schedules no change was ever observed for.
func startBootLoadedCronFixture(t *testing.T, add func(*wscron.Scheduler)) *cronFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), wscron.StoreName)
	clock := &cronTestClock{now: cronTestStart}
	before := openCronScheduler(t, path, clock)
	add(before)
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}
	return bindCronFixture(t, startComposerFixture(t), path, clock)
}

// connectBootLoaded opens the lead's stream and checks the boot-loaded
// schedule is listed under the non-zero revision the stream sent on connect.
func connectBootLoaded(t *testing.T, f *cronFixture) (<-chan sseEvent, string) {
	t.Helper()
	l := f.list(t)
	if len(l.Jobs) != 1 || l.Rev == "" || l.Rev == "0" {
		t.Fatalf("boot-loaded list: %+v", l)
	}
	live := openSSE(t, f.base+"/s/livesession/events")
	if got := waitCronEvent(t, live, "the boot revision on connect"); !slices.Equal(got, []string{l.Rev}) {
		t.Fatalf("on connect: %v, want [%s]", got, l.Rev)
	}
	return live, l.Rev
}

// TestCronBootLoadedLastScheduleDeleteWakesTheStream: a schedule loaded from
// the store at start has a non-zero revision before any change, and deleting
// it, the lead's last, sends the stream a new one.
func TestCronBootLoadedLastScheduleDeleteWakesTheStream(t *testing.T) {
	var id string
	f := startBootLoadedCronFixture(t, func(s *wscron.Scheduler) {
		var err error
		if id, _, err = s.Add("livesession", "hourly", "@hourly", cronTestPrompt, ""); err != nil {
			t.Fatal(err)
		}
	})
	live, boot := connectBootLoaded(t, f)
	res := cronDelete(f.d, "livesession", id)
	var del cronDeleted
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &del) != nil || del.Rev == boot || del.Rev == "0" {
		t.Fatalf("delete: %d %s (boot %s)", res.Code, res.Body, boot)
	}
	if got := waitCronEvent(t, live, "the cron event after the last delete"); !slices.Equal(got, []string{del.Rev}) {
		t.Fatalf("after the delete: %v, want [%s]", got, del.Rev)
	}
	if l := f.list(t); l.Rev != del.Rev || len(l.Jobs) != 0 {
		t.Fatalf("after the delete: %+v", l)
	}
}

// TestCronBootLoadedLastScheduleFireWakesTheStream: a boot-loaded one-shot
// schedule, the lead's last, removed by its fire sends the stream a new
// revision.
func TestCronBootLoadedLastScheduleFireWakesTheStream(t *testing.T) {
	f := startBootLoadedCronFixture(t, func(s *wscron.Scheduler) {
		if _, _, err := s.AddAt("livesession", "wake", cronTestPrompt, cronTestStart.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	})
	live, boot := connectBootLoaded(t, f)
	f.clock.Advance(time.Hour)
	got := waitCronEvent(t, live, "the cron event after the fire")
	if len(got) != 1 || got[0] == boot || got[0] == "0" || got[0] != f.d.cronRev("livesession") {
		t.Fatalf("after the fire: %v (boot %s, daemon %s)", got, boot, f.d.cronRev("livesession"))
	}
	if l := f.list(t); l.Rev != got[0] || len(l.Jobs) != 0 {
		t.Fatalf("after the fire: %+v", l)
	}
}

// TestCronRevisionsNeverRepeat: concurrent changes, emptying ones included,
// and a rebinding each take a revision no earlier one had.
func TestCronRevisionsNeverRepeat(t *testing.T) {
	f := startCronFixture(t)
	seen := map[string]bool{f.d.cronRev("livesession"): true}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.d.CronChanged("livesession")
			rev := f.d.cronRev("livesession")
			mu.Lock()
			seen[rev] = true
			mu.Unlock()
		}()
	}
	wg.Wait()
	last := f.d.cronRev("livesession")
	f.d.SetCron(cronTestService{s: f.sched})
	for _, rev := range []string{f.d.cronRev("livesession"), f.d.cronRev("peersession")} {
		if rev == "0" || rev == "" || seen[rev] {
			t.Fatalf("rebound revision %q repeats or is none (seen %v)", rev, seen)
		}
	}
	if f.d.cronRev("livesession") == last {
		t.Fatal("the rebinding kept the last revision")
	}
	if seen["0"] || seen[""] {
		t.Fatalf("a bound revision read none: %v", seen)
	}
}
