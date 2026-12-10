package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockHistoryLazyConcurrentConsumers(t *testing.T) {
	for _, consumer := range []string{"get", "record", "capacity", "mixed"} {
		t.Run(consumer, func(t *testing.T) {
			d, _, h, _ := lockHistoryFixture(t)
			d.SetLockHistory(nil)
			entered, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			var opens atomic.Int32
			d.SetLockHistoryOpener(func() (*wslockhistory.Store, error) {
				opens.Add(1)
				close(entered)
				<-release
				return h, nil
			})
			if opens.Load() != 0 {
				t.Fatal("registration opened history")
			}
			w := lockRequest(d, http.MethodGet, "/api/locks?history=0", "", "127.0.0.1:12", "")
			if w.Code != 200 || opens.Load() != 0 {
				t.Fatalf("pill opened history: %d", w.Code)
			}

			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := 0; i < 18; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					kind := consumer
					if kind == "mixed" {
						kind = []string{"get", "record", "capacity"}[i%3]
					}
					switch kind {
					case "get":
						if w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", ""); w.Code != 200 {
							t.Errorf("GET: %d %s", w.Code, w.Body)
						}
					case "record":
						if err := d.recordLockHistory(wslockhistory.Entry{AttemptID: uuid.NewString(), Lane: "default", Outcome: "pass"}); err != nil {
							t.Error(err)
						}
					case "capacity":
						_ = d.lockHistoryLaneCapacities()
					}
				}(i)
			}
			close(start)
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "all consumers joined", done) })
			wstestutil.WaitSignal(t, "lazy opener entered", entered)
			unblock()
			wstestutil.WaitSignal(t, "concurrent consumers finished", done)
			if opens.Load() != 1 || d.lockHistoryStore() != h {
				t.Fatalf("opens=%d", opens.Load())
			}
			if err := d.CloseLockHistory(); err != nil {
				t.Fatal(err)
			}
			if d.lockHistoryStore() != nil {
				t.Fatal("closed store available")
			}
			if _, _, err := h.Record(wslockhistory.Entry{AttemptID: uuid.NewString(), Lane: "default"}); !errors.Is(err, wslockhistory.ErrStoreClosed) {
				t.Fatal(err)
			}
		})
	}
}

func TestLockHistoryLazyFailureAndClose(t *testing.T) {
	for _, closeFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "failure_once", true: "close_before_open"}[closeFirst], func(t *testing.T) {
			var logs bytes.Buffer
			d := &Daemon{log: &logs}
			opens := 0
			open := func() (*wslockhistory.Store, error) { opens++; return nil, errors.New("fixture unavailable") }
			d.SetLockHistoryOpener(open)
			if closeFirst {
				if err := d.CloseLockHistory(); err != nil {
					t.Fatal(err)
				}
				d.SetLockHistoryOpener(open)
			}
			for i := 0; i < 5; i++ {
				if d.lockHistoryStore() != nil {
					t.Fatal("unexpected store")
				}
			}
			if closeFirst {
				if opens != 0 || logs.Len() != 0 {
					t.Fatal(opens, logs.String())
				}
			} else if opens != 1 || strings.Count(logs.String(), "dashboard: execution history unavailable: fixture unavailable") != 1 {
				t.Fatal(opens, logs.String())
			}
		})
	}
}

func TestLockHistoryLazyStartupPruneNotification(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	now := time.Now()
	if _, _, err := h.Record(wslockhistory.Entry{AttemptID: uuid.NewString(), Lane: "default", Outcome: "pass", FinishedAt: now.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	d.SetLockHistory(nil)
	d.SetLockHistoryOpener(func() (*wslockhistory.Store, error) {
		return wslockhistory.Open(filepath.Join(root, wslockhistory.StoreName),
			wslockhistory.WithClock(func() time.Time { return now.Add(wslockhistory.Retention + time.Hour) }),
			wslockhistory.WithOnChange(d.LockHistoryChanged))
	})
	t.Cleanup(func() { _ = d.CloseLockHistory() })
	before := p.Revision()
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Holds lockHistoryMu across Open and its prune notification, then Record's
		// own notification; neither may synchronously re-enter a history consumer.
		if err := d.recordLockHistory(wslockhistory.Entry{AttemptID: uuid.NewString(), Lane: "default", Outcome: "pass"}); err != nil {
			t.Error(err)
		}
	}()
	wstestutil.WaitSignal(t, "prune and record callbacks returned", done)
	if p.Revision() != before+2 || len(d.lockHistoryStore().Snapshot().Entries) != 1 {
		t.Fatal("missing prune/record notifications", before, p.Revision())
	}
}

func TestLocksWithoutHistoryPreservesCurrentView(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	_, _ = publishDashboardHolder(t, root, "heavy")
	for _, e := range []wslockhistory.Entry{
		{AttemptID: uuid.NewString(), Lane: "removed", Outcome: "pass"},
		{AttemptID: uuid.NewString(), HostID: "deleted", Lane: "archive", Outcome: "pass"},
	} {
		if _, _, err := h.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	var full locksView
	w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &full) != nil {
		t.Fatal(w.Code, w.Body)
	}
	for _, value := range []string{"0", "1", "00", "false", ""} {
		w = lockRequest(d, http.MethodGet, "/api/locks?history="+value, "", "127.0.0.1:12", "")
		var v locksView
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal(w.Code, w.Body)
		}
		if v.Revision != full.Revision || v.Revision != p.Revision() || v.Summary != full.Summary ||
			!reflect.DeepEqual(v.Active, full.Active) || !reflect.DeepEqual(v.Queued, full.Queued) {
			t.Fatal("current state diverged", value)
		}
		if value == "0" {
			if v.History == nil || len(v.History) != 0 || len(v.Hosts) != 1 ||
				!reflect.DeepEqual(slotKeys(v.Hosts[0].Slots), []string{"default", "heavy"}) {
				t.Fatal(v)
			}
		} else if !reflect.DeepEqual(v, full) {
			t.Fatal("nonzero history option changed view", value)
		}
	}
}

func TestLocksWithoutHistoryPersistsColdCompletions(t *testing.T) {
	for _, alreadyOpen := range []bool{false, true} {
		t.Run(map[bool]string{false: "unopened", true: "opened"}[alreadyOpen], func(t *testing.T) {
			d, p, h, root := lockHistoryFixture(t)
			var opens atomic.Int32
			if !alreadyOpen {
				d.SetLockHistory(nil)
				d.SetLockHistoryOpener(func() (*wslockhistory.Store, error) { opens.Add(1); return h, nil })
			}
			l, err := wslock.New(filepath.Join(root, "heavy"), wslock.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			for i := 0; i < 270; i++ {
				holder := dashboardLockDomain(t)

				lease, err := l.Acquire(context.Background(), holder)
				if err != nil {
					t.Fatal(err)
				}
				id := holder.Identity().Domain
				if _, err := p.State(); err != nil {
					t.Fatal(err)
				}
				if err := holder.Fence(context.Background()); err != nil {
					t.Fatal(err)
				}
				if err := lease.Release(); err != nil {
					t.Fatal(err)
				}
				w := lockRequest(d, http.MethodGet, "/api/locks?history=0", "", "127.0.0.1:12", "")
				wantOpens := int32(1)
				if alreadyOpen {
					wantOpens = 0
				}
				if w.Code != 200 || opens.Load() != wantOpens {
					t.Fatal("completion did not open history", w.Code, opens.Load())
				}
				rows := h.Snapshot().Entries
				if len(rows) != i+1 || !containsLockAttempt(rows, id) || len(p.DrainExternalGone()) != 0 {
					t.Fatal("pill failed to persist completion", rows)
				}
			}

			if err := d.CloseLockHistory(); err != nil {
				t.Fatal(err)
			}
			reopened, err := wslockhistory.Open(filepath.Join(root, wslockhistory.StoreName))
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if n := len(reopened.Snapshot().Entries); n != 270 {
				t.Fatalf("persisted external=%d want 270", n)
			}

		})
	}
}

func TestRemovedLockHistoryClearMuxAndAction(t *testing.T) {
	f := startPageFixture(t)
	local := viewer{peer: "127.0.0.1:50000", host: "127.0.0.1", localCookie: true}
	for _, path := range []string{"/api/locks/history/clear", "/api/locks/unknown"} {
		// Real mux falls through to handleIndex; direct dispatch also rejects paths
		// before attempting to decode the now-removed lock action.
		if w := serve(f.d, local, http.MethodPost, path, "{}"); w.Code != 404 {
			t.Fatal(w.Code, w.Body)
		}
		if w := lockRequest(f.d, http.MethodPost, path, "{}", "127.0.0.1:12", "http://127.0.0.1"); w.Code != 404 {
			t.Fatal(w.Code, w.Body)
		}
	}
}

// More completions than the projector queue capacity must survive without ever
// requesting the full history view.
func TestLockHistoryLazyFinishedSurvivesRestart(t *testing.T) {
	d, _, h, root := lockHistoryFixture(t)
	d.SetLockHistory(nil)
	opens := 0
	d.SetLockHistoryOpener(func() (*wslockhistory.Store, error) { opens++; return h, nil })
	for i := 0; i < 300; i++ {
		d.RecordLockFinished(execjob.LockFinish{Domain: uuid.NewString(), Lane: "default", Outcome: "pass"})
		w := lockRequest(d, http.MethodGet, "/api/locks?history=0", "", "127.0.0.1:12", "")
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	if opens != 1 {
		t.Fatalf("opens=%d", opens)
	}
	if err := d.CloseLockHistory(); err != nil {
		t.Fatal(err)
	}
	reopened, err := wslockhistory.Open(filepath.Join(root, wslockhistory.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if n := len(reopened.Snapshot().Entries); n != 300 {
		t.Fatalf("persisted=%d want 300", n)
	}
}

func containsLockAttempt(rows []wslockhistory.Entry, id string) bool {
	for _, row := range rows {
		if row.AttemptID == id {
			return true
		}
	}
	return false
}
