package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscron"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestOpenCronRefusesANewerStoreAndLogsIt: a schedule database stamped by a
// newer schema is left untouched and the daemon runs without the tool, with
// the reason logged, never a crash.
func TestOpenCronRefusesANewerStoreAndLogsIt(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, wscron.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version=99`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	var logw bytes.Buffer
	runner := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir()})
	if sched := openCron(dir, runner, &logw); sched != nil {
		t.Fatal("a newer store opened")
	}
	if !strings.Contains(logw.String(), "cron unavailable") || !strings.Contains(logw.String(), "newer schema") {
		t.Fatalf("log = %q", logw.String())
	}
}

// TestCronHostForgetsASessionOnlyWhenTheRunnerDoes: the index-forget hook
// deletes a conversation's schedules once the runner no longer knows it.
func TestCronHostForgetsASessionOnlyWhenTheRunnerDoes(t *testing.T) {
	holders := wsholder.New(wsholder.Options{Dir: filepath.Join(t.TempDir(), wsholder.DirName)})
	t.Cleanup(holders.Close)
	runner := newAgentRunner(t.TempDir(), io.Discard, nil, nil, nil, wsagent.ManagerHost{Manager: holders}, nil, nil, nil)
	host := &cronHost{}
	host.sessionForgotten(runner, "before-open") // no scheduler yet: nothing to do
	dir := t.TempDir()
	store, err := wscron.OpenStore(filepath.Join(dir, wscron.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	sessions := &fixedLeads{leads: map[string]bool{"gone": true}}
	sched, err := wscron.New(wscron.Options{Store: store, Sessions: sessions})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sched.Close() })
	host.sched.Store(sched)
	if _, _, err := sched.Add("gone", "tick", "@daily", "p", ""); err != nil {
		t.Fatal(err)
	}
	// The runner knows no conversation "gone", so the hook removes it.
	host.sessionForgotten(runner, "gone")
	wstestutil.Wait(t, "schedules removed for forgotten conversation", func() (bool, string) {
		jobs := sched.List("gone")
		return len(jobs) == 0, fmt.Sprintf("%d schedules remaining", len(jobs))
	})
	host.close(io.Discard)
	host.close(io.Discard) // idempotent
}

type fixedLeads struct{ leads map[string]bool }

func (s *fixedLeads) IsLead(id string) (bool, error) { return s.leads[id], nil }
func (s *fixedLeads) Exists(id string) bool          { return s.leads[id] }
func (s *fixedLeads) HeldSchedules(string) []string  { return nil }
func (s *fixedLeads) Deliver(string, wsinbox.Cron, string) (wscron.Delivery, error) {
	return wscron.Delivered, nil
}

// cronBindRecorder is the dashboard daemon's cron surface recording the
// binding and every change it is told of, in order.
type cronBindRecorder struct {
	mu     sync.Mutex
	events []string
	svc    wsdashboard.CronService
	onBind func(wsdashboard.CronService)
}

func (r *cronBindRecorder) SetCron(svc wsdashboard.CronService) {
	r.mu.Lock()
	r.events = append(r.events, "bind")
	r.svc = svc
	r.mu.Unlock()
	if r.onBind != nil {
		r.onBind(svc)
	}
}

func (r *cronBindRecorder) CronChanged(owner string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, "change:"+owner)
}

// TestBindCronDashboardObservesBeforeBinding: the production wiring registers
// the daemon's change observer before binding the service, so a change made
// as the binding lands (here, from inside it) still reaches the daemon, and
// the bound service lists and deletes through the scheduler.
func TestBindCronDashboardObservesBeforeBinding(t *testing.T) {
	store, err := wscron.OpenStore(filepath.Join(t.TempDir(), wscron.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	sched, err := wscron.New(wscron.Options{Store: store, Sessions: &fixedLeads{leads: map[string]bool{"lead": true}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sched.SetOnChange(nil)
		_ = sched.Close()
	})
	var id string
	rec := &cronBindRecorder{onBind: func(svc wsdashboard.CronService) {
		var err error
		if id, _, err = sched.Add("lead", "daily", "@daily", "prompt", ""); err != nil {
			t.Error(err)
		}
	}}
	bindCronDashboard(rec, sched)
	rec.mu.Lock()
	events, svc := append([]string(nil), rec.events...), rec.svc
	rec.mu.Unlock()
	if want := []string{"bind", "change:lead"}; !slices.Equal(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	jobs, err := svc.List("lead")
	if err != nil || len(jobs) != 1 || jobs[0].ID != id {
		t.Fatalf("bound service list = %+v, %v (want %s)", jobs, err, id)
	}
	summarySvc, ok := svc.(wsdashboard.CronSummaryService)
	if !ok {
		t.Fatalf("bound service %T does not implement wsdashboard.CronSummaryService", svc)
	}
	if got := summarySvc.Summaries(); len(got) != 1 || got["lead"] != (wscron.OwnerSummary{Recurring: 1}) {
		t.Fatalf("bound service summaries = %+v, want lead={Recurring:1}", got)
	}
	if err := svc.Delete("lead", id); err != nil {
		t.Fatal(err)
	}
	if got := summarySvc.Summaries(); len(got) != 0 {
		t.Fatalf("bound service summaries after delete = %+v, want empty", got)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if want := []string{"bind", "change:lead", "change:lead"}; !slices.Equal(rec.events, want) {
		t.Fatalf("after the delete: %v, want %v", rec.events, want)
	}
}
