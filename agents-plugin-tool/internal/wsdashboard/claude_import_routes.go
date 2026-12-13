package wsdashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	ci "github.com/kang-sw/devenv/internal/wsclaudeimport"
	"github.com/kang-sw/devenv/internal/wscred"
)

const claudeImportRoute = "/api/claude-import/"

type claudeImportFileOps struct{ SourceOpens, SourceStats, SourceCloses, SnapshotParts, HandoffWrites int }

type claudeImportJob struct {
	fileOps    claudeImportFileOps
	ID         string      `json:"job_id"`
	Status     string      `json:"status"`
	Step       string      `json:"step"`
	Progress   int         `json:"progress_pct"`
	Summary    *ci.Summary `json:"summary_preview,omitempty"`
	Paths      []string    `json:"snapshot_paths"`
	SessionID  string      `json:"session_id"`
	SessionURL string      `json:"session_url"`
	Error      string      `json:"error"`
	cancel     context.CancelFunc
	finished   time.Time
	active     bool
}
type claudeImportJobs struct {
	mu     sync.Mutex
	jobs   map[string]*claudeImportJob
	now    func() time.Time
	closed bool
	wg     sync.WaitGroup
	lister *ci.Lister
	listMu sync.Mutex
}

func (d *Daemon) initClaudeImport() error {
	// Type 5 staging is private, temporary and never recovered as a live job.
	if err := os.RemoveAll(filepath.Join(d.dir, ci.StagingDirName)); err != nil {
		return err
	}
	d.claudeImports = &claudeImportJobs{jobs: map[string]*claudeImportJob{}, now: time.Now, lister: ci.NewLister(ci.ListerOptions{})}
	return nil
}
func (d *Daemon) closeClaudeImport() {
	m := d.claudeImports
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	for _, j := range m.jobs {
		if j.Status == "running" {
			j.cancel()
		}
	}
	m.mu.Unlock()
	m.wg.Wait()
}

// Retained name check: CLAUDE_CONFIG_DIR locates the provider transcript directory.
func (d *Daemon) importRoots() []string {
	home, _ := os.UserHomeDir()
	exclude := wscred.RegisteredSlotDirs()
	for _, cache := range []string{filepath.Dir(d.dir), ""} {
		if root, err := wscred.DefaultSlotsRoot(cache); err == nil {
			exclude = append(exclude, root)
		}
	}
	return ci.ProjectRoots(ci.Env{Home: home, ClaudeConfigDir: os.Getenv("CLAUDE_CONFIG_DIR"), ExcludeDirs: exclude})
}
func importJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

var errImportDenied = errors.New("transcript source is protected")

func importError(w http.ResponseWriter, err error) {
	code := 400
	switch {
	case errors.Is(err, errImportDenied), errors.Is(err, os.ErrPermission):
		code = 403
	case errors.Is(err, ci.ErrSourceNotFound), errors.Is(err, os.ErrNotExist):
		code = 404
	case errors.Is(err, ci.ErrSourceTooLarge):
		code = 413
	case errors.Is(err, ci.ErrAmbiguousSession):
		code = 409
	}
	http.Error(w, err.Error(), code)
}
func (d *Daemon) importSource(path, id string) (string, error) {
	if (path == "") == (id == "") {
		return "", ci.ErrInvalidSource
	}
	if id != "" {
		var err error
		// No preferred shortcut: resolve all project folders to reject ambiguous IDs.
		path, err = ci.ResolveSessionID(d.importRoots(), nil, id)
		if err != nil {
			return "", err
		}
	}
	// Protect both spellings, including aliases of credential files.
	if alwaysDenied(path, homeDirs()) {
		return "", errImportDenied
	}
	p, _, err := ci.ValidateSourceFile(path)
	if err != nil {
		return "", err
	}
	// ValidateSourceFile resolves source aliases; compare the daemon directory
	// in the same spelling (notably /var vs /private/var on macOS).
	dir := filepath.Clean(d.dir)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	if alwaysDenied(p, homeDirs()) || pathWithin(dir, p) {
		return "", errImportDenied
	}
	if err = NewFileCredentialProtection().CheckPath(p); err != nil {
		return "", errImportDenied
	}
	return p, nil
}
func (d *Daemon) handleClaudeImport(w http.ResponseWriter, r *http.Request) {
	if !localViewer(r) || d.claudeImport == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost || r.Method == http.MethodDelete {
		_, own := TrustedWrite(r)
		if !own {
			http.Error(w, "forbidden", 403)
			return
		}
		// DELETE is bodyless, like other dashboard resource deletes. When it
		// carries a body it follows the same JSON media-type rule as POST.
		if r.Method == http.MethodPost || r.ContentLength != 0 {
			mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mt != "application/json" {
				http.Error(w, "agent routes take a JSON body from this machine's clients or the dashboard's own pages", 403)
				return
			}
		}
	}
	rest := strings.TrimPrefix(r.URL.Path, claudeImportRoute)
	switch {
	case rest == "sessions" && r.Method == http.MethodGet:
		workspace := r.URL.Query().Get("workspace")
		if !filepath.IsAbs(workspace) {
			importError(w, ci.ErrInvalidSource)
			return
		}
		dirs, verify := ci.SourceDirs(d.importRoots(), workspace)
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
		if r.URL.Query().Has("page_size") && size < 1 {
			size = 1
		}
		m := d.claudeImports
		m.listMu.Lock()
		v, err := m.lister.List(r.Context(), ci.ListRequest{Workspace: workspace, SourceDirs: dirs, VerifyCwd: verify, Query: r.URL.Query().Get("q"), Page: page, PageSize: size})
		m.listMu.Unlock()
		if err != nil {
			importError(w, err)
			return
		}
		importJSON(w, 200, v)
	case rest == "preview" && r.Method == http.MethodGet:
		p, err := d.importSource(r.URL.Query().Get("path"), r.URL.Query().Get("session_id"))
		if err != nil {
			importError(w, err)
			return
		}
		v, err := ci.Preview(p)
		if err != nil {
			importError(w, err)
			return
		}
		importJSON(w, 200, v)
	case rest == "jobs" && r.Method == http.MethodPost:
		var body struct {
			Source struct {
				FilePath  string `json:"file_path"`
				SessionID string `json:"session_id"`
			} `json:"source"`
			Launch json.RawMessage `json:"launch"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		if err := dec.Decode(&body); err != nil {
			http.Error(w, "invalid import request", 400)
			return
		}
		var extra any
		if dec.Decode(&extra) != io.EOF {
			http.Error(w, "invalid import request", 400)
			return
		}
		p, err := d.importSource(body.Source.FilePath, body.Source.SessionID)
		if err != nil {
			importError(w, err)
			return
		}
		launch, err := d.claudeImport.PrepareLaunch(body.Launch)
		if err != nil {
			code := 400
			var status interface{ HTTPStatus() int }
			if errors.As(err, &status) {
				code = status.HTTPStatus()
			}
			http.Error(w, err.Error(), code)
			return
		}
		d.startImport(w, p, launch)
	case strings.HasPrefix(rest, "jobs/") && (r.Method == http.MethodGet || r.Method == http.MethodDelete):
		m := d.claudeImports
		m.mu.Lock()
		defer m.mu.Unlock()
		d.pruneImportsLocked()
		j := m.jobs[strings.TrimPrefix(rest, "jobs/")]
		if j == nil {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodGet {
			importJSON(w, 200, j)
			return
		}
		if j.Status != "running" || j.Step == "create_session" {
			importJSON(w, 409, map[string]any{"job_id": j.ID, "status": j.Status, "step": j.Step})
			return
		}
		j.cancel()
		j.Status = "cancelled"
		j.finished = m.now()
		importJSON(w, 200, map[string]string{"job_id": j.ID, "status": "cancelled"})
	default:
		http.NotFound(w, r)
	}
}
func (d *Daemon) pruneImportsLocked() {
	m := d.claudeImports
	for id, j := range m.jobs {
		if !j.active && !j.finished.IsZero() && m.now().Sub(j.finished) >= 30*time.Minute {
			delete(m.jobs, id)
			_ = os.RemoveAll(filepath.Join(d.dir, ci.StagingDirName, id))
		}
	}
}
func (d *Daemon) startImport(w http.ResponseWriter, path string, l ClaudeImportLaunch) {
	m := d.claudeImports
	m.mu.Lock()
	defer m.mu.Unlock()
	d.pruneImportsLocked()
	if m.closed {
		http.Error(w, "import service stopped", 503)
		return
	}
	running := 0
	for _, j := range m.jobs {
		if j.active {
			running++
		}
	}
	if running >= 2 {
		http.Error(w, "at most two imports may run concurrently", 429)
		return
	}
	if len(m.jobs) >= 16 {
		var oldest *claudeImportJob
		for _, j := range m.jobs {
			if !j.active && !j.finished.IsZero() && (oldest == nil || j.finished.Before(oldest.finished)) {
				oldest = j
			}
		}
		if oldest == nil {
			http.Error(w, "import job capacity reached", 429)
			return
		}
		delete(m.jobs, oldest.ID)
		_ = os.RemoveAll(filepath.Join(d.dir, ci.StagingDirName, oldest.ID))
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		http.Error(w, "cannot create import", 500)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &claudeImportJob{ID: "imp_" + hex.EncodeToString(raw[:]), Status: "running", Step: "preprocess", Progress: 10, Paths: []string{}, cancel: cancel, active: true}
	m.jobs[j.ID] = j
	importJSON(w, 202, map[string]any{"job_id": j.ID, "status": j.Status, "step": j.Step, "progress_pct": j.Progress})
	m.wg.Add(1)
	go d.runImport(ctx, j, path, l)
}
func (d *Daemon) runImport(ctx context.Context, j *claudeImportJob, path string, l ClaudeImportLaunch) {
	m := d.claudeImports
	defer m.wg.Done()
	defer func() { m.mu.Lock(); j.active = false; m.mu.Unlock() }()
	defer j.cancel()
	staging := filepath.Join(d.dir, ci.StagingDirName, j.ID)
	defer os.RemoveAll(staging)
	failed := func() {
		_ = os.RemoveAll(staging)
		m.mu.Lock()
		defer m.mu.Unlock()
		if j.Status != "cancelled" {
			if ctx.Err() != nil && j.Step != "create_session" {
				j.Status = "cancelled"
			} else {
				j.Status = "failed"
				j.Error = "Claude import failed"
			}
		}
		j.finished = m.now()
	}
	transition := func(step string, pct int) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		if ctx.Err() != nil || j.Status != "running" {
			return false
		}
		j.Step = step
		j.Progress = pct
		return true
	}
	// Accounting boundary: one source open/stat/close for preprocessing;
	// one reopen/stat/close for snapshots. Snapshot parts/handoff are Type 5.
	j.fileOps.SourceOpens++
	f, err := os.Open(path)
	if err != nil {
		failed()
		return
	}
	j.fileOps.SourceStats++
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > ci.MaxSourceBytes {
		f.Close()
		failed()
		return
	}
	original := st
	pre, err := ci.Preprocess(ctx, io.LimitReader(f, st.Size()), ci.PreprocessOptions{})
	j.fileOps.SourceCloses++
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		failed()
		return
	}
	if !transition("preprocess", 35) || !transition("summarize", 40) {
		failed()
		return
	}
	text, err := d.claudeImport.Summarize(ctx, l, ClaudeImportSummaryRequest{SystemPrompt: ci.SummarySystemPrompt, Prompt: ci.SummaryPrompt(pre, l.Root), ResponseSchema: ci.SummaryResponseSchema(), ResponseStartTimeout: 30 * time.Second, InferenceTimeout: 180 * time.Second, Role: ci.AttributionRole})
	if err != nil {
		failed()
		return
	}
	summary, err := ci.ParseSummary(text)
	if err != nil {
		failed()
		return
	}
	m.mu.Lock()
	j.Summary = &summary
	j.Progress = 80
	m.mu.Unlock()
	if !transition("create_session", 85) {
		failed()
		return
	}
	// User cancellation ends at the locked transition above. Daemon shutdown
	// cancels earlier phases and waits for this finite commit section.
	commitCtx := context.WithoutCancel(ctx)
	path, err = d.importSource(path, "")
	if err != nil {
		failed()
		return
	}
	if err = os.MkdirAll(staging, 0700); err != nil {
		failed()
		return
	}
	j.fileOps.SourceOpens++
	f, err = os.Open(path)
	if err != nil {
		failed()
		return
	}
	j.fileOps.SourceStats++
	st, err = f.Stat()
	if err != nil || !os.SameFile(original, st) || !st.Mode().IsRegular() || st.Size() < pre.SourceSize {
		f.Close()
		failed()
		return
	}
	j.fileOps.SnapshotParts = len(pre.Parts)
	names, err := ci.WriteVerifiedSnapshotParts(commitCtx, f, pre, staging)
	j.fileOps.SourceCloses++
	closeErr = f.Close()
	if err != nil || closeErr != nil {
		failed()
		return
	}
	m.mu.Lock()
	at := m.now()
	m.mu.Unlock()
	h := ci.NewHandoff(pre, summary, l.Root, names, at)
	j.fileOps.HandoffWrites++
	if err = ci.WriteHandoff(staging, h); err != nil {
		failed()
		return
	}
	id, err := d.claudeImport.CreateLead(l, staging)
	if err != nil {
		failed()
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = os.RemoveAll(staging)
	j.SessionID = id
	j.SessionURL = "/s/" + id
	for _, name := range names {
		j.Paths = append(j.Paths, filepath.Join(SessionDir(d.dir, id), name))
	}
	j.Status = "done"
	j.Step = "done"
	j.Progress = 100
	j.finished = m.now()
}
