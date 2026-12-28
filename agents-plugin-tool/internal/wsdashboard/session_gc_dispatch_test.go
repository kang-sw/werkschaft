package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func sessionGCDispatchDaemon(t *testing.T) *Daemon {
	t.Helper()
	return &Daemon{dir: t.TempDir(), endpoint: Endpoint{Token: "dispatch-test"}, onSessionGC: func(context.Context, time.Time, time.Duration, SessionGCCheck) error { return nil }}
}

func sessionGCDispatchRequest(d *Daemon) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+MetaPrunePath, strings.NewReader(`{}`))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Authorization", "Bearer "+d.endpoint.Token)
	return r
}

// sessionGCDispatchIO returns the counted I/O since before at call sites in the
// named wsdashboard files. Process-wide totals also move for goroutines left by
// earlier tests.
func sessionGCDispatchIO(before map[string]int64, files ...string) map[string]int64 {
	changed := map[string]int64{}
	for site, n := range wsstate.FileIOCounters() {
		for _, file := range files {
			if strings.HasPrefix(site, "file_io_site:wsdashboard/"+file+":") && n != before[site] {
				changed[site] = n - before[site]
			}
		}
	}
	return changed
}

func TestSessionGCDispatchOwnedHint(t *testing.T) {
	d := sessionGCDispatchDaemon(t)
	now := time.Now()
	before := wsstate.FileIOCounters()
	for _, tc := range []struct {
		daemon  *Daemon
		dir     string
		handled bool
	}{
		{d, filepath.Join(d.dir, "."), true},
		{d, filepath.Join(d.dir, "other"), false},
		{nil, d.dir, false},
	} {
		if n, handled := tc.daemon.PruneRegistrationsFor(tc.dir, now, RegistryRetention); n != 0 || handled != tc.handled {
			t.Fatalf("hint = (%d, %v), want (0, %v)", n, handled, tc.handled)
		}
	}
	if changed := sessionGCDispatchIO(before, "meta_routes.go"); len(changed) != 0 {
		t.Fatalf("hint touched files: %v", changed)
	}
}

func TestSessionGCDispatchChildSkippedBeforeRegistrationRead(t *testing.T) {
	d := sessionGCDispatchDaemon(t)
	old := stampFor(time.Now().Add(-2 * RegistryRetention))
	d.agents = &fakeConvAgentHost{records: map[string]AgentRecordSnapshot{"child": {ClosedAt: old, Parent: &AgentRecordParent{Kind: "session", ReplyID: "parent"}}}}
	writeTestReg(t, d.dir, Registration{ReplyID: "child", Agent: true, EndedAt: old})
	before := wsstate.FileIOCounters()
	if n := d.pruneRegistrationsInMeta(time.Now(), RegistryRetention); n != 0 {
		t.Fatalf("pruned child: %d", n)
	}
	// Only the outer directory listing is needed. A registration read that
	// misses the cache counts a stat or a file read in registry.go.
	changed := sessionGCDispatchIO(before, "meta_routes.go", "registry.go")
	var total, readDirs int64
	for site, n := range changed {
		total += n
		if strings.HasSuffix(site, ":read_dir") {
			readDirs += n
		}
	}
	if total != 1 || readDirs != 1 {
		t.Fatalf("child pass I/O: %v", changed)
	}
	if _, err := os.Stat(SessionDir(d.dir, "child")); err != nil {
		t.Fatalf("child removed: %v", err)
	}
}

func TestSessionGCDispatchRetentionEntrypoints(t *testing.T) {
	for _, route := range []string{"hourly", "endpoint"} {
		t.Run(route, func(t *testing.T) {
			d := sessionGCDispatchDaemon(t)
			now := time.Now()
			old := stampFor(now.Add(-2 * RegistryRetention))
			recent := stampFor(now)
			d.agents = &fakeConvAgentHost{records: map[string]AgentRecordSnapshot{
				"child": {ClosedAt: old, Parent: &AgentRecordParent{Kind: "session", ReplyID: "parent"}}, "retiredlead": {Lead: true, ClosedAt: old}, "activelead": {Lead: true},
			}}
			for _, reg := range []Registration{
				{ReplyID: "child", Agent: true, EndedAt: old},
				{ReplyID: "retiredlead", Agent: true, EndedAt: old},
				{ReplyID: "activelead", Agent: true, EndedAt: old},
				{ReplyID: "expiredcli", EndedAt: old}, {ReplyID: "recentcli", EndedAt: recent},
			} {
				writeTestReg(t, d.dir, reg)
			}
			n := 0
			if route == "hourly" {
				n = d.pruneSessionsTick(now)
			} else {
				res := httptest.NewRecorder()
				d.handleMetaPrune(res, sessionGCDispatchRequest(d))
				if res.Code != http.StatusOK {
					t.Fatalf("status %d: %s", res.Code, res.Body.String())
				}
				var body metaPruneResponse
				if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				n = body.Pruned
			}
			if n != 2 {
				t.Fatalf("pruned %d, want 2", n)
			}
			for id, removed := range map[string]bool{"child": false, "retiredlead": true, "activelead": false, "expiredcli": true, "recentcli": false} {
				_, err := os.Stat(SessionDir(d.dir, id))
				if removed {
					if !os.IsNotExist(err) {
						t.Errorf("%s should be removed: %v", id, err)
					}
				} else if err != nil {
					t.Errorf("%s should remain: %v", id, err)
				}
			}
		})
	}
}

func TestSessionGCDispatchCloseMetaDrains(t *testing.T) {
	d := sessionGCDispatchDaemon(t)
	if !d.enterMeta() {
		t.Fatal("initial admission failed")
	}
	var release sync.Once
	done := make(chan struct{})
	t.Cleanup(func() { release.Do(d.leaveMeta); wstestutil.WaitSignal(t, "metadata drain cleanup", done) })
	go func() { d.closeMeta(); close(done) }()
	wstestutil.Wait(t, "metadata admission closed", func() (bool, string) {
		d.metaMu.RLock()
		defer d.metaMu.RUnlock()
		return d.metaClosed, "waiting for closeMeta gate"
	})
	// Gate publication proves closeMeta reached its wait with our admission held.
	select {
	case <-done:
		t.Fatal("closeMeta did not drain admitted work")
	default:
	}
	before := wsstate.FileIOCounters()
	if n := d.pruneSessionsTick(time.Now()); n != 0 {
		t.Fatalf("draining tick pruned %d", n)
	}
	res := httptest.NewRecorder()
	d.handleMetaPrune(res, sessionGCDispatchRequest(d))
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("draining endpoint status %d", res.Code)
	}
	if changed := sessionGCDispatchIO(before, "meta_routes.go"); len(changed) != 0 {
		t.Fatalf("draining dispatch touched files: %v", changed)
	}
	release.Do(d.leaveMeta)
	wstestutil.WaitSignal(t, "metadata drained", done)
	if d.enterMeta() {
		d.leaveMeta()
		t.Fatal("admission reopened after drain")
	}
}
