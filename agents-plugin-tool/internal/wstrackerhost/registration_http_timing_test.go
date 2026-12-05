//go:build timing

package wstrackerhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestRegistrationHTTPSilentServerPastFormerCeiling exercises Git's real dumb
// HTTP transport. The server stays completely silent longer than the former
// 180-second registration deadline, then serves an actual packed repository.
// A known signing key permits same-key reconciliation over this fetch-only
// server, while preserving normal history/signature verification and registry
// persistence in Host.StartRegistration.
func TestRegistrationHTTPSilentServerPastFormerCeiling(t *testing.T) {
	const silence = 181 * time.Second
	w := newWorld(t)
	h := w.machine("http-timing")
	req := jobRequest(w.remote)
	req.ID = "seed"
	if _, err := h.Register(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"repack", "-ad"}, {"update-server-info"}} {
		out, err := exec.Command("git", append([]string{"-C", w.remote}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("prepare packed HTTP remote: %v: %s", err, out)
		}
	}

	fixture, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{})
	served := make(chan struct{})
	var first sync.Once
	var packs atomic.Int64
	files := http.FileServer(http.Dir(w.remote))
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		first.Do(func() {
			close(entered)
			// This real silent interval exceeds the retired cumulative ceiling and
			// remains below http.lowSpeedTime=600. No response headers are sent early.
			timer := time.NewTimer(silence)
			defer timer.Stop()
			select {
			case <-timer.C:
				close(served)
			case <-fixture.Done():
			case <-r.Context().Done():
			}
		})
		select {
		case <-fixture.Done():
			return
		default:
		}
		if strings.HasSuffix(r.URL.Path, ".pack") {
			packs.Add(1)
		}
		files.ServeHTTP(out, r)
	}))
	// Release any blocked fixture handler, stop/join the job, then close HTTP
	// before world cleanup removes the remote. The world's later Close is safe.
	t.Cleanup(func() { cancel(); h.Close(); server.Close() })

	req = jobRequest(server.URL)
	accepted, err := h.StartRegistration(req)
	if err != nil {
		t.Fatal(err)
	}
	job, err := h.registrationJob(accepted.ID)
	if err != nil {
		t.Fatal(err)
	}
	completed := make(chan struct{})
	go func() { h.jobsWG.Wait(); close(completed) }()
	wstestutil.WaitSignal(t, "Git reached silent HTTP server", entered)
	budget := time.NewTimer(time.Until(wstestutil.Deadline(t, silence+60*time.Second)))
	defer budget.Stop()
	select {
	case <-completed:
	case <-budget.C:
		t.Fatal("registration did not finish after the silent server resumed")
	}
	job.mu.Lock()
	final := job.copyLocked()
	job.mu.Unlock()
	if final.State != "succeeded" {
		t.Fatalf("registration after silent HTTP server: %+v", final)
	}
	select {
	case <-served:
	default:
		t.Fatal("registration completed before the silent server resumed")
	}
	if packs.Load() == 0 {
		t.Fatal("registration fetched no pack over HTTP")
	}
	var fetchTime time.Duration
	for _, metric := range final.Metrics {
		if metric.Stage == "fetch" {
			fetchTime += metric.Duration
		}
	}
	if fetchTime < silence {
		t.Fatalf("fetch stage %s, want at least %s", fetchTime, silence)
	}
	if _, err := h.Entry(req.ID); err != nil {
		t.Fatal(err)
	}
	if got := view(t, h, req.ID).Members; len(got) != 1 || got["ada"].Profile.Given != "Ada" {
		t.Fatalf("verified same-key membership after HTTP fetch: %+v", got)
	}
	t.Logf("HTTP silence=%s fetch=%s pack requests=%d terminal=%s", silence, fetchTime, packs.Load(), final.State)
}
