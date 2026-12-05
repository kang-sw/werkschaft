package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func reportTestHost(t *testing.T) (*Daemon, *atomic.Int64, []string) {
	t.Helper()
	dir := t.TempDir()
	var commits atomic.Int64
	meta, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1, Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	d := &Daemon{dir: dir, meta: meta}
	projects := newInsightsProjects()
	roots := []string{t.TempDir(), t.TempDir()}
	var buckets []wsinsights.Bucket
	for i, root := range roots {
		projects.aliases[root] = root
		buckets = append(buckets, wsinsights.Bucket{Key: wsinsights.Key{BucketStart: wsinsights.FloorHour(time.Now().UnixMilli()), Workspace: root, Harness: "codex", Role: "lead"}, Counters: wsinsights.Counters{Sessions: int64(i + 1), ToolCalls: 10}})
	}
	d.insights = &insightsHost{aggregate: wsinsights.New(wsinsights.State{Buckets: buckets}), projects: projects}
	d.openInsightsReports()
	if d.insightsReports == nil {
		t.Fatal("host did not open")
	}
	t.Cleanup(func() { d.closeInsightsReports(); meta.Close() })
	return d, &commits, roots
}
func waitReportJob(t *testing.T, d *Daemon, id string) insightsReportJob {
	t.Helper()
	var job insightsReportJob
	wstestutil.Wait(t, "report job completion", func() (bool, string) {
		h := d.insightsReports
		h.mu.RLock()
		job = h.jobs[id]
		h.mu.RUnlock()
		return job.Status == "done" || job.Status == "failed", fmt.Sprint(job)
	})
	return job
}
func reportRequest(t *testing.T, d *Daemon, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	w := httptest.NewRecorder()
	switch {
	case req.URL.Path == "/api/insights/jobs":
		d.handleInsightsJobs(w, req)
	case strings.HasPrefix(req.URL.Path, "/api/insights/jobs/"):
		d.handleInsightsJob(w, req)
	case req.URL.Path == "/api/insights/reports":
		d.handleInsightsReports(w, req)
	default:
		d.handleInsightsReport(w, req)
	}
	return w
}
func TestInsightsReportJobsStorageRestartDeleteAndCounts(t *testing.T) {
	d, commits, roots := reportTestHost(t)
	var mu sync.Mutex
	ops := map[string]int{}
	hook := func(op string) { mu.Lock(); ops[op]++; mu.Unlock() }
	insightsReportFileHook.Store(&hook)
	defer insightsReportFileHook.Store(nil)
	before := commits.Load()
	start := reportRequest(t, d, "POST", "/api/insights/jobs", `{"range":"7d","workspace":"","preset":"personal_full","llm":false}`)
	if start.Code != 202 {
		t.Fatalf("start: %d %s", start.Code, start.Body.String())
	}
	var response map[string]string
	_ = json.Unmarshal(start.Body.Bytes(), &response)
	job := waitReportJob(t, d, response["job_id"])
	if job.Status != "done" || job.ReportID == "" {
		t.Fatalf("job=%+v", job)
	}
	if commits.Load()-before != 1 {
		t.Fatalf("generation commits=%d", commits.Load()-before)
	}
	mu.Lock()
	got := fmt.Sprint(ops)
	create, write, close := ops["file-create"], ops["file-write"], ops["file-close"]
	mu.Unlock()
	if create != 1 || write != 1 || close != 1 {
		t.Fatalf("generation operations=%s", got)
	}
	status := reportRequest(t, d, "GET", "/api/insights/jobs/"+job.JobID, "")
	if status.Code != 200 || !strings.Contains(status.Body.String(), job.ReportID) {
		t.Fatal("job status")
	}
	mu.Lock()
	clear(ops)
	mu.Unlock()
	for i := 0; i < 10; i++ {
		if w := reportRequest(t, d, "GET", "/api/insights/reports", ""); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	mu.Lock()
	n := len(ops)
	mu.Unlock()
	if n != 0 {
		t.Fatal("gallery touched files")
	}
	frame := reportRequest(t, d, "GET", "/api/insights/reports/"+job.ReportID+"/frame", "")
	if frame.Code != 200 || frame.Header().Get("Content-Security-Policy") == "" || !strings.Contains(frame.Body.String(), ">3</strong>") {
		t.Fatalf("frame %d", frame.Code)
	}
	mu.Lock()
	n = ops["file-read"]
	mu.Unlock()
	if n != 1 {
		t.Fatalf("open reads=%d", n)
	}
	t.Log("gallery (10 lists): 0 files; opening: 1 ReadFile; generation: 1 create + 1 write + 1 close, 1 index WAL commit")
	full := reportRequest(t, d, "GET", "/api/insights/reports/"+job.ReportID+"/download?variant=full", "")
	if full.Code != 200 || !strings.Contains(full.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatal("full download")
	}
	shared := reportRequest(t, d, "GET", "/api/insights/reports/"+job.ReportID+"/download?variant=shareable", "")
	if shared.Code != 200 {
		t.Fatalf("shared %d %s", shared.Code, shared.Body.String())
	}
	for _, root := range roots {
		if strings.Contains(shared.Body.String(), root) {
			t.Fatal("shared workspace root")
		}
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 0 {
			t.Fatalf("workspace changed: %v %v", entries, err)
		}
	}
	id, err := d.startInsightsReport(insightsReportRequest{Range: "30d", Workspace: roots[0], Preset: "shareable"}, "ko", "light")
	if err != nil {
		t.Fatal(err)
	}
	if j := waitReportJob(t, d, id); j.Status != "done" {
		t.Fatalf("single job=%+v", j)
	}
	rows := d.insightsReports.list()
	if len(rows) != 2 {
		t.Fatal("gallery must list both scopes")
	}
	labels := map[string]bool{}
	for _, r := range rows {
		labels[r.ScopeLabel] = true
	}
	if !labels["All workspaces · 2"] || !labels[filepath.Base(roots[0])] {
		t.Fatalf("labels=%v", labels)
	}
	d.closeInsightsReports()
	d.insightsReports = nil
	d.openInsightsReports()
	if rows = d.insightsReports.list(); len(rows) != 2 || rows[0].CSP == "" {
		t.Fatalf("reloaded=%+v", rows)
	}
	if len(d.insightsReports.jobs) != 0 {
		t.Fatal("jobs persisted")
	}
	deleted := reportRequest(t, d, "DELETE", "/api/insights/reports/"+job.ReportID, "")
	if deleted.Code != 204 {
		t.Fatalf("delete=%d", deleted.Code)
	}
	if _, err = os.Stat(filepath.Join(d.insightsReports.dir, job.ReportID+".html")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("report file retained")
	}
	persisted, err := d.meta.LoadInsightsReports(context.Background())
	if err != nil || len(persisted) != 1 {
		t.Fatalf("rows=%v err=%v", persisted, err)
	}
}
func TestInsightsReportInvalidJobsAndNoRunnerWiring(t *testing.T) {
	d, _, _ := reportTestHost(t)
	for _, body := range []string{`{"llm":true}`, `{"unknown":1}`, `{"range":"bad"}`, `{"preset":"bad"}`, `{"workspace":"/unknown"}`, `{"sections":["wat"]}`, `{} {}`} {
		response := reportRequest(t, d, "POST", "/api/insights/jobs", body)
		if response.Code != 400 {
			t.Fatalf("%s -> %d", body, response.Code)
		}
		if strings.Contains(body, `"llm"`) && !strings.Contains(response.Body.String(), "llm_unavailable") {
			t.Fatal("LLM error unclear")
		}
	}
	if len(d.insightsReports.list()) != 0 {
		t.Fatal("invalid job saved report")
	}
	raw, err := os.ReadFile("insights_reports.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"CompanionEphemeral", "EphemeralRunner", "ephemeralPool", "CallEphemeral"} {
		if bytes.Contains(raw, []byte(call)) {
			t.Fatalf("static pipeline wired %s", call)
		}
	}
}
func TestInsightsReportRoutesRequireDashboardAccess(t *testing.T) {
	f := startPageFixture(t)
	for _, path := range []string{"/api/insights/jobs", "/api/insights/jobs/abc", "/api/insights/reports", "/api/insights/reports/" + strings.Repeat("a", 32) + "/frame"} {
		req := authRequest("GET", path, "")
		req.Header.Set("Sec-Fetch-Mode", "cors")
		response := authServe(f.d, req)
		if response.Code != 401 {
			t.Fatalf("%s: unguarded status=%d", path, response.Code)
		}
	}
}
func TestInsightsReportRedactsCredentialsBeforeStorage(t *testing.T) {
	doc := reportTestDocument()
	doc.Snapshot.Tools = []InsightsTool{{Name: "sk-ant-secretcredential123"}}
	cleaned := redactInsightsReportSnapshot(doc.Snapshot)
	if cleaned.Tools[0].Name != "***" || doc.Snapshot.Tools[0].Name != "sk-ant-secretcredential123" {
		t.Fatal("redaction lost freeze isolation")
	}
}

func TestInsightsReportFreezesBeforeQueuedWorkAndJoinsAtShutdown(t *testing.T) {
	d, _, roots := reportTestHost(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	d.insightsReports.beforeRender = func() { close(entered); <-release }
	id, err := d.startInsightsReport(insightsReportRequest{}, "en", "dark")
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "job reached render boundary", entered)
	// Change the aggregate while the job cannot yet render.
	d.insights.aggregate.Ingest(wsinsights.Session{ID: "later", Workspace: roots[0], Role: "lead"}, []wslive.RingRecord{{Name: "later", At: time.Now(), RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "later"}}})
	closed := make(chan struct{})
	go func() { d.closeInsightsReports(); close(closed) }()
	unblock()
	wstestutil.WaitSignal(t, "shutdown joined the accepted report", closed)
	j := waitReportJob(t, d, id)
	if j.Status != "done" {
		t.Fatalf("job=%+v", j)
	}
	frame := reportRequest(t, d, "GET", "/api/insights/reports/"+j.ReportID+"/frame", "")
	if !strings.Contains(frame.Body.String(), ">3</strong>") {
		t.Fatal("report read the changed aggregate after enqueue")
	}
	if _, err = d.startInsightsReport(insightsReportRequest{}, "en", "dark"); err == nil {
		t.Fatal("closing host accepted another job")
	}
}
func TestInsightsReportRecoversStagedDeletes(t *testing.T) {
	d, _, _ := reportTestHost(t)
	id, err := d.startInsightsReport(insightsReportRequest{}, "en", "dark")
	if err != nil {
		t.Fatal(err)
	}
	if j := waitReportJob(t, d, id); j.Status != "done" {
		t.Fatal(j)
	}
	file := filepath.Join(d.insightsReports.dir, id+".html")
	if err = os.Rename(file, file+".deleting"); err != nil {
		t.Fatal(err)
	}
	d.closeInsightsReports()
	d.insightsReports = nil
	d.openInsightsReports()
	if _, err = os.Stat(file); err != nil {
		t.Fatal("uncommitted delete did not recover", err)
	}
	if err = os.Rename(file, file+".deleting"); err != nil {
		t.Fatal(err)
	}
	if err = d.meta.DeleteInsightsReport(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	d.closeInsightsReports()
	d.insightsReports = nil
	d.openInsightsReports()
	if _, err = os.Stat(file + ".deleting"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("committed delete left staged file")
	}
}
