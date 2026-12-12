package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsclaudeimport"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const importTestSummary = `{"goal_and_context":"Continue the repair","current_work":"Inspect routes","decisions":[],"files_and_artifacts":[],"open_questions_or_next_steps":["Run tests"],"caveats":[]}`

type importRouteFake struct {
	prepare   func(json.RawMessage) (ClaudeImportLaunch, error)
	summarize func(context.Context, ClaudeImportLaunch, ClaudeImportSummaryRequest) (string, error)
	create    func(ClaudeImportLaunch, string) (string, error)
	summaries atomic.Int32
	creates   atomic.Int32
}

func (f *importRouteFake) PrepareLaunch(raw json.RawMessage) (ClaudeImportLaunch, error) {
	if f.prepare != nil {
		return f.prepare(raw)
	}
	var v struct {
		Root string `json:"root"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return ClaudeImportLaunch{}, err
	}
	return ClaudeImportLaunch{Root: v.Root, Harness: "codex", Model: "test-model"}, nil
}
func (f *importRouteFake) Summarize(ctx context.Context, l ClaudeImportLaunch, r ClaudeImportSummaryRequest) (string, error) {
	f.summaries.Add(1)
	if f.summarize != nil {
		return f.summarize(ctx, l, r)
	}
	return importTestSummary, nil
}
func (f *importRouteFake) CreateLead(l ClaudeImportLaunch, dir string) (string, error) {
	f.creates.Add(1)
	if f.create != nil {
		return f.create(l, dir)
	}
	return "importedtestsession", nil
}

type importRouteRefusal struct {
	code    int
	message string
}

func (e importRouteRefusal) Error() string   { return e.message }
func (e importRouteRefusal) HTTPStatus() int { return e.code }

type importRouteFixture struct {
	d                       *Daemon
	fake                    *importRouteFake
	home, workspace, source string
	raw                     []byte
}

func newImportRouteFixture(t *testing.T) *importRouteFixture {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{"XDG_CACHE_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(key, filepath.Join(home, key))
	}
	home = os.Getenv("HOME")
	workspace := filepath.Join(home, "workspace")
	project := regexp.MustCompile(`[^a-zA-Z0-9-]`).ReplaceAllString(workspace, "-")
	dir := filepath.Join(home, ".claude", "projects", project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte(fmt.Sprintf("{\"type\":\"user\",\"sessionId\":\"native-session-123\",\"cwd\":%q,\"message\":{\"role\":\"user\",\"content\":\"Fix the route\"}}\n{\"type\":\"assistant\",\"message\":{\"role\":\"assistant\",\"content\":\"Inspecting it\"}}\n", workspace))
	source := filepath.Join(dir, "native-session-123.jsonl")
	if err := os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	f := &importRouteFake{}
	d := &Daemon{dir: t.TempDir(), claudeImport: f, stop: make(chan struct{})}
	if err := d.initClaudeImport(); err != nil {
		t.Fatal(err)
	}
	// Stop and join every accepted job before temporary stores disappear.
	t.Cleanup(func() { close(d.stop); d.closeClaudeImport() })
	return &importRouteFixture{d: d, fake: f, home: home, workspace: workspace, source: source, raw: raw}
}
func importRouteCall(d *Daemon, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:3000"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Origin", "http://localhost:3000")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	d.handleClaudeImport(w, r)
	return w
}
func (f *importRouteFixture) body(source any) string {
	b, _ := json.Marshal(map[string]any{"source": source, "launch": map[string]any{"root": f.workspace, "harness": "codex", "model": "test-model", "permission_level": "workdir-write"}})
	return string(b)
}

type importRouteJob struct {
	ID       string                  `json:"job_id"`
	Status   string                  `json:"status"`
	Step     string                  `json:"step"`
	Progress int                     `json:"progress_pct"`
	Summary  *wsclaudeimport.Summary `json:"summary_preview"`
	Paths    []string                `json:"snapshot_paths"`
	Session  string                  `json:"session_id"`
	URL      string                  `json:"session_url"`
	Error    string                  `json:"error"`
}

func (f *importRouteFixture) submit(t *testing.T) string {
	t.Helper()
	w := importRouteCall(f.d, "POST", "/api/claude-import/jobs", f.body(map[string]string{"file_path": f.source}))
	if w.Code != 202 {
		t.Fatalf("submit: %d %s", w.Code, w.Body.String())
	}
	var j importRouteJob
	if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(j.ID, "imp_") || j.Status != "running" {
		t.Fatalf("accepted job: %+v", j)
	}
	return j.ID
}
func (f *importRouteFixture) terminal(t *testing.T, id, status string) importRouteJob {
	t.Helper()
	var j importRouteJob
	wstestutil.Wait(t, "import job "+status, func() (bool, string) {
		w := importRouteCall(f.d, "GET", "/api/claude-import/jobs/"+id, "")
		if w.Code != 200 {
			return false, fmt.Sprintf("%d %s", w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil {
			return false, err.Error()
		}
		return j.Status == status, w.Body.String()
	})
	return j
}
func (f *importRouteFixture) noStaging(t *testing.T, id string) {
	t.Helper()
	_, err := os.Stat(filepath.Join(f.d.dir, "claude-import-staging", id))
	if !os.IsNotExist(err) {
		t.Fatalf("staging remains: %v", err)
	}
}

func TestClaudeImportHTTPGates(t *testing.T) {
	f := newImportRouteFixture(t)
	routes := []struct{ method, path string }{{"GET", "sessions?workspace=" + url.QueryEscape(f.workspace)}, {"GET", "preview?path=" + url.QueryEscape(f.source)}, {"POST", "jobs"}, {"GET", "jobs/unknown"}, {"DELETE", "jobs/unknown"}}
	for _, route := range routes {
		for _, remote := range []string{"192.0.2.1:1234", "127.0.0.1:1234"} {
			r := httptest.NewRequest(route.method, "http://localhost:3000/api/claude-import/"+route.path, strings.NewReader(`{}`))
			r.RemoteAddr = remote
			if strings.HasPrefix(remote, "127.") {
				r.Host = "example.com"
			}
			r.Header.Set("Origin", "http://"+r.Host)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			f.d.handleClaudeImport(w, r)
			if w.Code != 404 {
				t.Errorf("%s %s remote=%s host=%s: %d", route.method, route.path, remote, r.Host, w.Code)
			}
		}
	}
	for _, method := range []string{"POST", "DELETE"} {
		for _, origin := range []string{"", "null", "http://evil.example"} {
			r := httptest.NewRequest(method, "http://localhost:3000/api/claude-import/jobs/unknown", strings.NewReader(`{}`))
			if method == "POST" {
				r.URL.Path = "/api/claude-import/jobs"
			}
			r.RemoteAddr = "127.0.0.1:1234"
			r.Header.Set("Origin", origin)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			f.d.handleClaudeImport(w, r)
			if w.Code != 403 {
				t.Errorf("%s origin=%q: %d %s", method, origin, w.Code, w.Body.String())
			}
		}
	}
	r := httptest.NewRequest("POST", "http://localhost:3000/api/claude-import/jobs", strings.NewReader(`{}`))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Origin", "http://localhost:3000")
	r.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	f.d.handleClaudeImport(w, r)
	if w.Code != 403 {
		t.Fatalf("non JSON: %d %s", w.Code, w.Body.String())
	}
	for _, method := range []string{"GET", "DELETE"} {
		if w := importRouteCall(f.d, method, "/api/claude-import/jobs/unknown", ""); w.Code != 404 {
			t.Errorf("unknown %s: %d", method, w.Code)
		}
	}
}

func TestClaudeImportLaunchRefusalBeforeWork(t *testing.T) {
	for _, code := range []int{400, 403} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			f := newImportRouteFixture(t)
			f.fake.prepare = func(json.RawMessage) (ClaudeImportLaunch, error) {
				return ClaudeImportLaunch{}, importRouteRefusal{code, "permission acknowledgement required"}
			}
			w := importRouteCall(f.d, "POST", "/api/claude-import/jobs", f.body(map[string]string{"file_path": f.source}))
			if w.Code != code || !strings.Contains(w.Body.String(), "permission acknowledgement required") {
				t.Fatalf("refusal: %d %s", w.Code, w.Body.String())
			}
			f.d.claudeImports.mu.Lock()
			n := len(f.d.claudeImports.jobs)
			f.d.claudeImports.mu.Unlock()
			if n != 0 || f.fake.summaries.Load() != 0 || f.fake.creates.Load() != 0 {
				t.Fatalf("refused launch performed work: jobs=%d", n)
			}
			entries, err := os.ReadDir(filepath.Join(f.d.dir, "claude-import-staging"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatal("refused launch staged files")
			}
		})
	}
}

func TestClaudeImportHappyPipeline(t *testing.T) {
	f := newImportRouteFixture(t)
	var captured []byte
	var handoff wsclaudeimport.ImportHandoff
	f.fake.summarize = func(ctx context.Context, l ClaudeImportLaunch, r ClaudeImportSummaryRequest) (string, error) {
		if r.SystemPrompt != wsclaudeimport.SummarySystemPrompt || r.Role != wsclaudeimport.AttributionRole || r.ResponseStartTimeout != 30*time.Second || r.InferenceTimeout != 180*time.Second || !json.Valid(r.ResponseSchema) || !strings.Contains(r.Prompt, "Fix the route") {
			return "", fmt.Errorf("incorrect summary request: %+v", r)
		}
		return importTestSummary, nil
	}
	f.fake.create = func(l ClaudeImportLaunch, dir string) (string, error) {
		b, err := os.ReadFile(filepath.Join(dir, wsclaudeimport.HandoffFileName))
		if err != nil {
			return "", err
		}
		if err = json.Unmarshal(b, &handoff); err != nil {
			return "", err
		}
		for _, name := range append(append([]string{}, handoff.SnapshotPaths...), wsclaudeimport.HandoffFileName) {
			p := filepath.Join(dir, name)
			info, err := os.Stat(p)
			if err != nil {
				return "", err
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
				return "", fmt.Errorf("mode %s: %v", name, info.Mode())
			}
		}
		for _, name := range handoff.SnapshotPaths {
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				return "", err
			}
			captured = append(captured, b...)
		}
		return "importedtestsession", nil
	}
	id := f.submit(t)
	j := f.terminal(t, id, "done")
	f.d.claudeImports.wg.Wait()
	f.d.claudeImports.mu.Lock()
	ops := f.d.claudeImports.jobs[id].fileOps
	f.d.claudeImports.mu.Unlock()
	if ops.SourceOpens != 2 || ops.SourceStats != 2 || ops.SourceCloses != 2 || ops.SnapshotParts != len(handoff.SnapshotPaths) || ops.HandoffWrites != 1 {
		t.Fatalf("file operation counts: %+v", ops)
	}
	t.Logf("MEASURE import source_open=%d source_stat=%d source_close=%d snapshot_parts=%d handoff_writes=%d", ops.SourceOpens, ops.SourceStats, ops.SourceCloses, ops.SnapshotParts, ops.HandoffWrites)

	if j.Progress != 100 || j.Step != "done" || j.Summary == nil || j.Summary.GoalAndContext != "Continue the repair" || j.Session != "importedtestsession" || j.URL != "/s/importedtestsession" || j.Error != "" {
		t.Fatalf("done: %+v", j)
	}
	if !bytes.Equal(captured, f.raw) {
		t.Fatal("staged snapshot differs from source")
	}
	if len(j.Paths) != len(handoff.SnapshotPaths) || len(j.Paths) == 0 {
		t.Fatalf("paths: %v", j.Paths)
	}
	for i, p := range j.Paths {
		if !filepath.IsAbs(p) || p != filepath.Join(SessionDir(f.d.dir, j.Session), handoff.SnapshotPaths[i]) {
			t.Errorf("snapshot path: %s", p)
		}
	}
	f.noStaging(t, id)
	if w := importRouteCall(f.d, "DELETE", "/api/claude-import/jobs/"+id, ""); w.Code != 409 {
		t.Fatalf("delete done: %d", w.Code)
	}
}

func TestClaudeImportCancelSummarize(t *testing.T) {
	f := newImportRouteFixture(t)
	entered := make(chan struct{})
	exited := make(chan struct{})
	f.fake.summarize = func(ctx context.Context, _ ClaudeImportLaunch, _ ClaudeImportSummaryRequest) (string, error) {
		close(entered)
		<-ctx.Done()
		close(exited)
		return "", ctx.Err()
	}
	id := f.submit(t)
	wstestutil.WaitSignal(t, "summarizer entered", entered)
	w := importRouteCall(f.d, "DELETE", "/api/claude-import/jobs/"+id, "")
	if w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	wstestutil.WaitSignal(t, "summarizer cancelled", exited)
	f.terminal(t, id, "cancelled")
	f.noStaging(t, id)
	if f.fake.creates.Load() != 0 {
		t.Fatal("cancel created a lead")
	}
}

func TestClaudeImportCreateBoundary(t *testing.T) {
	f := newImportRouteFixture(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	f.fake.create = func(ClaudeImportLaunch, string) (string, error) {
		close(entered)
		<-release
		return "importedtestsession", nil
	}
	id := f.submit(t)
	wstestutil.WaitSignal(t, "create entered", entered)
	w := importRouteCall(f.d, "DELETE", "/api/claude-import/jobs/"+id, "")
	if w.Code != 409 {
		t.Fatalf("delete create_session: %d %s", w.Code, w.Body.String())
	}
	once.Do(func() { close(release) })
	f.terminal(t, id, "done")
}

func TestClaudeImportFailuresCleanStaging(t *testing.T) {
	for _, kind := range []string{"summary-error", "invalid-summary", "create-error", "source-shrank"} {
		t.Run(kind, func(t *testing.T) {
			f := newImportRouteFixture(t)
			f.fake.summarize = func(context.Context, ClaudeImportLaunch, ClaudeImportSummaryRequest) (string, error) {
				switch kind {
				case "summary-error":
					return "", errors.New("private provider secret")
				case "invalid-summary":
					return `{}`, nil
				case "source-shrank":
					if err := os.Truncate(f.source, 0); err != nil {
						return "", err
					}
				}
				return importTestSummary, nil
			}
			f.fake.create = func(ClaudeImportLaunch, string) (string, error) { return "", errors.New("private provider secret") }
			id := f.submit(t)
			j := f.terminal(t, id, "failed")
			if j.Error == "" || strings.Contains(j.Error, "private provider secret") {
				t.Fatalf("unsafe error: %+v", j)
			}
			f.noStaging(t, id)
			if kind != "create-error" && f.fake.creates.Load() != 0 {
				t.Fatal("failed preparation created lead")
			}
			if w := importRouteCall(f.d, "DELETE", "/api/claude-import/jobs/"+id, ""); w.Code != 409 {
				t.Fatalf("delete failed: %d", w.Code)
			}
		})
	}
}

func TestClaudeImportListPreviewAndValidation(t *testing.T) {
	f := newImportRouteFixture(t)
	for _, size := range []struct {
		query string
		want  int
	}{{"", 8}, {"&page_size=0", 1}, {"&page_size=999", 50}} {
		w := importRouteCall(f.d, "GET", "/api/claude-import/sessions?workspace="+url.QueryEscape(f.workspace)+size.query, "")
		var v wsclaudeimport.ListResult
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || v.Total != 1 || v.PageSize != size.want || v.Page != 1 || len(v.Items) != 1 || v.Items[0].SessionID != "native-session-123" {
			t.Fatalf("list: %d %s", w.Code, w.Body.String())
		}
	}
	for _, query := range []string{"path=" + url.QueryEscape(f.source), "session_id=native-session-123&workspace=" + url.QueryEscape(f.workspace)} {
		w := importRouteCall(f.d, "GET", "/api/claude-import/preview?"+query, "")
		var v wsclaudeimport.PreviewResult
		err := json.Unmarshal(w.Body.Bytes(), &v)
		if w.Code != 200 || err != nil || len(v.Turns) != 2 || v.Turns[0].Text != "Fix the route" {
			t.Fatalf("preview: %d %s", w.Code, w.Body.String())
		}
	}
	for _, source := range []map[string]string{{}, {"session_id": "../../bad"}, {"session_id": "short"}, {"file_path": f.source, "session_id": "native-session-123"}, {"file_path": f.workspace}, {"file_path": "relative.jsonl"}} {
		w := importRouteCall(f.d, "POST", "/api/claude-import/jobs", f.body(source))
		if w.Code != 400 {
			t.Errorf("invalid %v: %d %s", source, w.Code, w.Body.String())
		}
	}
	if w := importRouteCall(f.d, "GET", "/api/claude-import/sessions?workspace=relative", ""); w.Code != 400 {
		t.Fatalf("relative workspace: %d", w.Code)
	}
	if w := importRouteCall(f.d, "GET", "/api/claude-import/preview?path="+url.QueryEscape(filepath.Join(f.home, "missing.jsonl")), ""); w.Code != 404 {
		t.Fatalf("missing: %d", w.Code)
	}
	// Credential denial must happen before suffix validation.
	cred := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), ".credentials.json")
	if err := os.MkdirAll(filepath.Dir(cred), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cred, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if w := importRouteCall(f.d, "GET", "/api/claude-import/preview?path="+url.QueryEscape(cred), ""); w.Code != 403 {
		t.Fatalf("credential: %d %s", w.Code, w.Body.String())
	}
	denied := filepath.Join(f.d.dir, "secret.jsonl")
	if err := os.WriteFile(denied, f.raw, 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(f.home, "alias.jsonl")
	if err := os.Symlink(denied, alias); err == nil {
		if w := importRouteCall(f.d, "GET", "/api/claude-import/preview?path="+url.QueryEscape(alias), ""); w.Code != 403 {
			t.Fatalf("denied alias: %d", w.Code)
		}
	} else {
		t.Logf("symlink unavailable: %v", err)
	}
	other := filepath.Join(filepath.Dir(filepath.Dir(f.source)), "other", "native-session-123.jsonl")
	if err := os.MkdirAll(filepath.Dir(other), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, f.raw, 0600); err != nil {
		t.Fatal(err)
	}
	if w := importRouteCall(f.d, "GET", "/api/claude-import/preview?session_id=native-session-123", ""); w.Code != 409 {
		t.Fatalf("ambiguous: %d %s", w.Code, w.Body.String())
	}
	if f.fake.summaries.Load() != 0 {
		t.Fatal("validation performed summarization")
	}
}

func TestClaudeImportConcurrencyCapAndShutdown(t *testing.T) {
	f := newImportRouteFixture(t)
	entered := make(chan struct{}, 2)
	f.fake.summarize = func(ctx context.Context, _ ClaudeImportLaunch, _ ClaudeImportSummaryRequest) (string, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return "", ctx.Err()
	}
	ids := []string{f.submit(t), f.submit(t)}
	for range ids {
		wstestutil.WaitSignal(t, "blocked summary", entered)
	}
	w := importRouteCall(f.d, "POST", "/api/claude-import/jobs", f.body(map[string]string{"file_path": f.source}))
	if w.Code != 429 {
		t.Fatalf("third running job: %d %s", w.Code, w.Body.String())
	}
	f.d.closeClaudeImport()
	for _, id := range ids {
		f.terminal(t, id, "cancelled")
		f.noStaging(t, id)
	}
	if f.fake.creates.Load() != 0 {
		t.Fatal("shutdown created session")
	}
}

func TestClaudeImportTTLAndOldestTerminalEviction(t *testing.T) {
	f := newImportRouteFixture(t)
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	f.d.claudeImports.mu.Lock()
	f.d.claudeImports.now = func() time.Time { return now }
	for i := 0; i < 16; i++ {
		id := fmt.Sprintf("imp_old_%02d", i)
		f.d.claudeImports.jobs[id] = &claudeImportJob{ID: id, Status: "done", Step: "done", finished: now.Add(time.Duration(i-16) * time.Second)}
	}
	f.d.claudeImports.mu.Unlock()
	staging := filepath.Join(f.d.dir, wsclaudeimport.StagingDirName, "imp_old_00")
	if err := os.MkdirAll(staging, 0700); err != nil {
		t.Fatal(err)
	}
	id := f.submit(t)
	f.terminal(t, id, "done")
	f.d.claudeImports.wg.Wait()
	if w := importRouteCall(f.d, "GET", "/api/claude-import/jobs/imp_old_00", ""); w.Code != 404 {
		t.Fatalf("oldest not evicted: %d", w.Code)
	}
	f.noStaging(t, "imp_old_00")
	f.d.claudeImports.mu.Lock()
	count := len(f.d.claudeImports.jobs)
	now = now.Add(31 * time.Minute)
	f.d.claudeImports.mu.Unlock()
	if count != 16 {
		t.Fatalf("retained count=%d", count)
	}
	if w := importRouteCall(f.d, "GET", "/api/claude-import/jobs/"+id, ""); w.Code != 404 {
		t.Fatalf("expired retained: %d", w.Code)
	}
	f.d.claudeImports.mu.Lock()
	count = len(f.d.claudeImports.jobs)
	f.d.claudeImports.mu.Unlock()
	if count != 0 {
		t.Fatalf("expired count=%d", count)
	}
}

func TestClaudeImportStartupRemovesStaleStaging(t *testing.T) {
	f := newImportRouteFixture(t)
	stale := filepath.Join(f.d.dir, wsclaudeimport.StagingDirName, "imp_stale")
	if err := os.MkdirAll(stale, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "partial"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	f.d.closeClaudeImport()
	if err := f.d.initClaudeImport(); err != nil {
		t.Fatal(err)
	}
	f.noStaging(t, "imp_stale")
}

func TestClaudeImportUnknownSessionFilesSurviveRegistryOperations(t *testing.T) {
	f := newImportRouteFixture(t)
	id := "retainedimportsession"
	dir := SessionDir(f.d.dir, id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"imported-claude-transcript.001.jsonl": f.raw, "import-handoff.json": []byte(importTestSummary), "unrelated.unknown": []byte("keep exactly\x00\xff")}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	reg := Registration{ReplyID: id, Project: f.workspace}
	if err := WriteRegistration(f.d.dir, reg); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRegistration(f.d.dir, id); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRegistrations(f.d.dir); err != nil {
		t.Fatal(err)
	}
	if n := PruneRegistrations(f.d.dir, time.Now(), RegistryRetention); n != 0 {
		t.Fatalf("fresh session pruned: %d", n)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("registry changed %s: %v", name, err)
		}
	}
	if n := PruneRegistrations(f.d.dir, time.Now().Add(2*RegistryRetention), RegistryRetention); n != 1 {
		t.Fatalf("whole session prune: %d", n)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("whole session retained: %v", err)
	}
}

func TestClaudeImportSourceSizeAndRequestDecode(t *testing.T) {
	f := newImportRouteFixture(t)
	large := filepath.Join(f.home, "large.jsonl")
	file, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	err = file.Truncate(wsclaudeimport.MaxSourceBytes + 1)
	closeErr := file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	w := importRouteCall(f.d, "POST", "/api/claude-import/jobs", f.body(map[string]string{"file_path": large}))
	if w.Code != 413 {
		t.Fatalf("oversize: %d %s", w.Code, w.Body.String())
	}
	for _, body := range []string{"", `{`, f.body(map[string]string{"file_path": f.source}) + ` {}`} {
		w := importRouteCall(f.d, "POST", "/api/claude-import/jobs", body)
		if w.Code != 400 {
			t.Errorf("invalid JSON: %d %s", w.Code, w.Body.String())
		}
	}
	if f.fake.summaries.Load() != 0 || f.fake.creates.Load() != 0 {
		t.Fatal("invalid request started pipeline")
	}
}

func TestClaudeImportSourceBoundsAndSlotExclusion(t *testing.T) {
	f := newImportRouteFixture(t)
	large := filepath.Join(f.home, "large.jsonl")
	file, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(wsclaudeimport.MaxSourceBytes + 1); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	w := importRouteCall(f.d, "POST", "/api/claude-import/jobs", f.body(map[string]string{"file_path": large}))
	if w.Code != 413 {
		t.Fatalf("oversized source: %d %s", w.Code, w.Body.String())
	}
	ordinary := filepath.Join(f.home, "ordinary.txt")
	if err = os.WriteFile(ordinary, []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	w = importRouteCall(f.d, "GET", "/api/claude-import/preview?path="+url.QueryEscape(ordinary), "")
	if w.Code != 400 {
		t.Fatalf("non-jsonl: %d %s", w.Code, w.Body.String())
	}
	// DefaultSlotsRoot(cacheHome) is deliberately outside the normal Claude home.
	slots, err := wscred.DefaultSlotsRoot(filepath.Dir(f.d.dir))
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(slots, "test-slot")
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	project := filepath.Join(config, "projects", wsclaudeimport.MangleWorkspace(f.workspace))
	if err = os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(config) })
	if err = os.WriteFile(filepath.Join(project, "managed-session.jsonl"), f.raw, 0600); err != nil {
		t.Fatal(err)
	}
	w = importRouteCall(f.d, "GET", "/api/claude-import/sessions?workspace="+url.QueryEscape(f.workspace), "")
	var result wsclaudeimport.ListResult
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || result.Total != 1 {
		t.Fatalf("managed slot discovered: %d %s", w.Code, w.Body.String())
	}
}

func TestClaudeImportSnapshotBindsSummarizedPrefix(t *testing.T) {
	for _, kind := range []string{"rewrite", "replace", "append"} {
		t.Run(kind, func(t *testing.T) {
			f := newImportRouteFixture(t)
			f.fake.summarize = func(context.Context, ClaudeImportLaunch, ClaudeImportSummaryRequest) (string, error) {
				var err error
				switch kind {
				case "rewrite":
					changed := bytes.ReplaceAll(f.raw, []byte("Fix the route"), []byte("Mix the route"))
					err = os.WriteFile(f.source, changed, 0600)
				case "replace":
					replacement := f.source + ".new"
					err = os.WriteFile(replacement, f.raw, 0600)
					if err == nil {
						err = os.Rename(f.source, f.source+".old")
					}
					if err == nil {
						err = os.Rename(replacement, f.source)
					}
				case "append":
					var file *os.File
					file, err = os.OpenFile(f.source, os.O_APPEND|os.O_WRONLY, 0600)
					if err == nil {
						_, err = file.Write(f.raw)
						ce := file.Close()
						if err == nil {
							err = ce
						}
					}
				}
				return importTestSummary, err
			}
			var captured []byte
			f.fake.create = func(_ ClaudeImportLaunch, dir string) (string, error) {
				data, err := os.ReadFile(filepath.Join(dir, wsclaudeimport.SnapshotPartName(1)))
				captured = data
				return "importedtestsession", err
			}
			id := f.submit(t)
			want := "failed"
			if kind == "append" {
				want = "done"
			}
			j := f.terminal(t, id, want)
			f.d.claudeImports.wg.Wait()
			f.noStaging(t, id)
			if kind == "append" {
				if f.fake.creates.Load() != 1 || !bytes.Equal(captured, f.raw) {
					t.Fatal("snapshot is not original prefix")
				}
			} else if f.fake.creates.Load() != 0 || j.Error != "Claude import failed" {
				t.Fatalf("changed source published: %+v", j)
			}
		})
	}
}
