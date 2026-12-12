//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestSessionHireCaptureBrowser renders the live hire UI (arrival, queue,
// modal, root toggle) in headless Chromium for a side-by-side check against
// the ticket mockups. It never touches a running daemon: a scratch fixture
// daemon is served in-process. Needs WS_PLAYWRIGHT_MODULE and
// WS_HIRE_CAPTURE_SHOTS (absolute); the captures are written there.
func TestSessionHireCaptureBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	module, shots := os.Getenv("WS_PLAYWRIGHT_MODULE"), os.Getenv("WS_HIRE_CAPTURE_SHOTS")
	if module == "" || !filepath.IsAbs(shots) {
		t.Skip("set WS_PLAYWRIGHT_MODULE and an absolute WS_HIRE_CAPTURE_SHOTS to run the hire capture")
	}
	creator := &hireFake{}
	f := startPageFixture(t, func(o *DaemonOptions) { creator.dir = o.Dir; o.Agents = creator })
	f.src.setPage("hiredsession", PageContent{HasBoard: true})
	for id, label := range map[string]string{"boardsession": "MAIN", "livesession": "EXEC5 - explorer"} {
		if err := f.d.setSessionLabel(id, label); err != nil {
			t.Fatal(err)
		}
		enableHiring(t, f.d, id)
	}
	// One approved hire: the nested child under EXEC5.
	p := requestHiring(t, f.d, "livesession")
	if res := hirePost(f.d, hireRoute+"/"+p.ID+"/approve", `{"harness":"werk","model":"gpt-6.1-sol","label":"css look pass"}`); res.Code != 200 {
		t.Fatalf("approve: %d %s", res.Code, res.Body)
	}
	mux := http.NewServeMux()
	// /__hire-seed appends proposals the capture script posts, so it can
	// stage the arrival after the page loaded.
	mux.HandleFunc("/__hire-seed", func(w http.ResponseWriter, r *http.Request) {
		var in []HireProposal
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		f.d.hireMu.Lock()
		defer f.d.hireMu.Unlock()
		cur, err := f.d.readHires()
		if err == nil {
			err = f.d.saveHires(append(cur, in...))
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
		}
	})
	mux.Handle("/", localhostTestHandler(t, f.d))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/session-hire-capture.browser.cjs", srv.URL, shots, f.project)
	cmd.Env = append(os.Environ(), "WS_PLAYWRIGHT_MODULE="+module)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("hire capture in Chromium: %v", err)
	}
}
