package wsdashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsredact"
)

type insightsReportRequest struct {
	Range     string   `json:"range"`
	Workspace string   `json:"workspace"`
	Preset    string   `json:"preset"`
	Sections  []string `json:"sections"`
	LLM       bool     `json:"llm"`
	Harness   string   `json:"harness"`
}
type insightsReportJob struct {
	JobID    string `json:"job_id"`
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
	ReportID string `json:"report_id,omitempty"`
}
type insightsReportsHost struct {
	// Test seam after the frozen document is owned by the job; nil in production.
	beforeRender func()
	mu           sync.RWMutex
	rows         map[string]wsmeta.InsightsReport
	jobs         map[string]insightsReportJob
	dir          string
	home         string
	runtime      []byte
	harnesses    []insightsLLMHarness
	closing      bool
	active       bool
	wg           sync.WaitGroup
}

var insightsReportFileHook atomic.Pointer[func(string)]

func insightsReportFileOperation(op string) {
	if hook := insightsReportFileHook.Load(); hook != nil {
		(*hook)(op)
	}
}

func (d *Daemon) openInsightsReports() {
	if d.meta == nil {
		return
	}
	rows, err := d.meta.LoadInsightsReports(context.Background())
	if err != nil {
		d.logInsights("report index: %v", err)
		return
	}
	dir := filepath.Join(d.dir, "insights", "reports")
	if err = os.MkdirAll(dir, 0700); err != nil {
		d.logInsights("report directory: %v", err)
		return
	}
	home, _ := os.UserHomeDir()
	h := &insightsReportsHost{rows: map[string]wsmeta.InsightsReport{}, jobs: map[string]insightsReportJob{}, dir: dir, home: home, runtime: insightsReportRuntime()}
	for _, row := range rows {
		h.rows[row.ID] = row
	}
	// A delete stages its file before the index commit. Recover either side of
	// a crash once at startup; report reads/listing never scan directories.
	entries, err := os.ReadDir(dir)
	if err != nil {
		d.logInsights("report recovery: %v", err)
		return
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".html.deleting")
		if id == entry.Name() || !insightsReportID.MatchString(id) {
			continue
		}
		staged := filepath.Join(dir, entry.Name())
		if _, ok := h.rows[id]; ok {
			err = os.Rename(staged, filepath.Join(dir, id+".html"))
		} else {
			err = os.Remove(staged)
		}
		if err != nil {
			d.logInsights("report delete recovery: %v", err)
			return
		}
	}
	d.insightsReports = h
	d.refreshInsightsLLMTiers()
}
func (d *Daemon) closeInsightsReports() {
	h := d.insightsReports
	if h == nil {
		return
	}
	h.mu.Lock()
	h.closing = true
	h.mu.Unlock()
	h.wg.Wait()
}
func newInsightsReportID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}
func (h *insightsReportsHost) list() []wsmeta.InsightsReport {
	h.mu.RLock()
	defer h.mu.RUnlock()
	rows := make([]wsmeta.InsightsReport, 0, len(h.rows))
	for _, row := range h.rows {
		row.WorkspaceKeys = append([]string{}, row.WorkspaceKeys...)
		row.Metrics = append([]wsmeta.InsightsReportTile{}, row.Metrics...)
		if row.Tokens != nil {
			v := *row.Tokens
			row.Tokens = &v
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CreatedMs != rows[j].CreatedMs {
			return rows[i].CreatedMs > rows[j].CreatedMs
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}
func (d *Daemon) reportPrivacy(o InsightsOverview) insightsReportPrivacy {
	p := insightsReportPrivacy{Roots: map[string]string{}, Home: d.insightsReports.home, IDs: []string{}}
	for _, ws := range o.Workspaces {
		p.Roots[ws.Key] = ws.Label
	}
	if d.index != nil {
		for _, session := range d.index.Sessions() {
			p.IDs = append(p.IDs, session.ReplyID)
		}
	}
	// Freeze current native identities from their RAM owner. The held SQLite
	// store also retains historical identities for older/cold sessions.
	if host, ok := d.agents.(AgentPrivateIdentityHost); ok {
		p.IDs = append(p.IDs, host.AgentPrivateIDs()...)
	}
	if d.meta != nil {
		records, _ := d.meta.Records(context.Background())
		for id, record := range records {
			p.IDs = append(p.IDs, id)
			var fields map[string]any
			if json.Unmarshal(record.JSON, &fields) == nil {
				if sid, ok := fields["backend_session_id"].(string); ok && sid != "" {
					p.IDs = append(p.IDs, sid)
				}
			}
		}
	}
	return p
}

// Internal callers retain the static-only contract. Only the browser POST
// handler supplies userInitiated=true to the queue.
func (d *Daemon) startInsightsReport(req insightsReportRequest, lang, theme string) (string, error) {
	return d.queueInsightsReport(req, lang, theme, false)
}
func (d *Daemon) queueInsightsReport(req insightsReportRequest, lang, theme string, userInitiated bool) (string, error) {
	h := d.insightsReports
	if h == nil {
		return "", fmt.Errorf("storage unavailable")
	}
	if req.Range == "" {
		req.Range = "7d"
	}
	if req.Range != "7d" && req.Range != "30d" && req.Range != "all" {
		return "", fmt.Errorf("invalid range")
	}
	if req.Preset == "" {
		req.Preset = "personal_full"
	}
	if req.Preset != "personal_full" && req.Preset != "shareable" {
		return "", fmt.Errorf("invalid preset")
	}
	var choice insightsLLMHarness
	if req.LLM {
		if !userInitiated {
			return "", fmt.Errorf("llm unavailable")
		}
		options := d.insightsLLMChoices()
		if req.Harness == "" {
			req.Harness = options.Default
		}
		for _, option := range options.Harnesses {
			if option.ID == req.Harness {
				choice = option
			}
		}
		if choice.ID == "" {
			return "", fmt.Errorf("llm unavailable")
		}
		// CompanionConfig.Lang projects workflow.lang into RAM. Freeze it with
		// the routing and snapshot so settings changes cannot alter queued work.
		choice.language = d.companion.current().config.Lang
	}
	if req.Sections == nil {
		req.Sections = []string{"01", "03", "05"}
		if req.LLM {
			req.Sections = []string{"01", "02", "03", "04", "05", "06", "07", "08"}
		}
		if req.Preset == "personal_full" {
			req.Sections = append(req.Sections, "snapshot")
		}
	}
	if err := validateInsightsReportSections(req.Sections); err != nil {
		return "", err
	}
	if !wsi18n.Supported(lang) {
		lang = wsi18n.Default
	}
	if theme != "light" {
		theme = "dark"
	}
	now := time.Now()
	// Freeze from RAM synchronously at start, BEFORE queued/running work. No
	// refresh, runner or ephemeral pool runs while freezing the snapshot.
	snapshot := d.insightsOverview(req.Range, "all", req.Workspace, now)
	keys := []string{}
	label := wsi18n.T(lang, "js.insights.workspace.all") + " · " + fmt.Sprint(len(snapshot.Workspaces))
	found := req.Workspace == ""
	for _, ws := range snapshot.Workspaces {
		if req.Workspace == "" || req.Workspace == ws.Key {
			keys = append(keys, ws.Key)
			if req.Workspace != "" {
				label = ws.Label
				found = true
			}
		}
	}
	if !found {
		return "", fmt.Errorf("unknown workspace")
	}
	id, err := newInsightsReportID()
	if err != nil {
		return "", err
	}
	privacy := d.reportPrivacy(snapshot)
	if req.Workspace != "" {
		selected := make([]InsightsWorkspace, 0, 1)
		for _, ws := range snapshot.Workspaces {
			if ws.Key == req.Workspace {
				selected = append(selected, ws)
			}
		}
		snapshot.Workspaces = selected
	}
	doc := insightsReportDocument{SchemaVersion: insightsReportSchemaVersion, ID: id, Title: wsi18n.T(lang, "js.insights.report.title"),
		CreatedMs: now.UnixMilli(), Locale: lang, Theme: theme, ScopeLabel: wsredact.Secrets(label), Preset: req.Preset, Sections: req.Sections,
		Snapshot: redactInsightsReportSnapshot(snapshot), Figures: insightsReportFigures(lang)}
	h.mu.Lock()
	if h.closing || h.active {
		h.mu.Unlock()
		return "", fmt.Errorf("report generation busy")
	}
	// Terminal job metadata is ephemeral; keep at most 256 jobs in RAM.
	if len(h.jobs) >= 256 {
		for key, j := range h.jobs {
			if j.Status == "done" || j.Status == "failed" {
				delete(h.jobs, key)
				break
			}
		}
	}
	h.active = true
	h.jobs[id] = insightsReportJob{JobID: id, Status: "queued"}
	h.wg.Add(1)
	h.mu.Unlock()
	go func() {
		defer h.wg.Done()
		h.mu.Lock()
		job := h.jobs[id]
		job.Status = "running"
		h.jobs[id] = job
		h.mu.Unlock()
		if h.beforeRender != nil {
			h.beforeRender()
		}
		var row wsmeta.InsightsReport
		var err error
		if req.LLM {
			ctx, cancel := context.WithTimeout(context.Background(), insightsReportTimeout)
			defer cancel()
			err = d.hydrateInsightsEvidence(ctx, snapshot)
			var pack insightsEvidencePack
			if err == nil {
				pack, err = d.insightsEvidencePack(snapshot)
				if err != nil {
					err = fmt.Errorf("evidence_limit: %w", err)
				}
			}
			if err == nil {
				for _, ev := range pack.Evidence {
					if session, _, ok := strings.Cut(ev.SourceRef, "/"); ok {
						privacy.IDs = append(privacy.IDs, session)
					}
				}
				err = d.writeInsightsEditorial(&doc, pack, choice)
			}
		}
		if err == nil {
			row, err = d.generateStaticInsightsReport(doc, privacy, keys)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		h.active = false
		job = h.jobs[id]
		if err != nil {
			job.Status = "failed"
			job.Reason = wsi18n.T(lang, "js.insights.report.failed")
			if req.LLM {
				job.Reason += " " + wsredact.Secrets(err.Error())
			}
			d.logInsights("report generation: %s", wsredact.Secrets(err.Error()))
		} else {
			job.Status = "done"
			job.ReportID = row.ID
			h.rows[row.ID] = row
		}
		h.jobs[id] = job
	}()
	return id, nil
}

func (d *Daemon) generateStaticInsightsReport(doc insightsReportDocument, privacy insightsReportPrivacy, keys []string) (wsmeta.InsightsReport, error) {
	h := d.insightsReports
	var row wsmeta.InsightsReport
	if !validInsightsReportRuntime(h.runtime) {
		return row, fmt.Errorf("invalid report runtime")
	}
	raw, csp, hash, err := renderInsightsReport(doc, privacy, h.runtime)
	if err != nil {
		return row, err
	}
	row = wsmeta.InsightsReport{ID: doc.ID, Title: doc.Title, CreatedMs: doc.CreatedMs, Range: doc.Snapshot.Range, ScopeLabel: doc.ScopeLabel,
		WorkspaceKeys: keys, Preset: doc.Preset, Metrics: []wsmeta.InsightsReportTile{}, Size: len(raw), SHA256: hash, SchemaVersion: doc.SchemaVersion, CSP: csp}
	if doc.Generation != nil {
		row.LLM = true
		row.Harness = doc.Generation.Harness
		row.Model = doc.Generation.Model
		row.Tokens = doc.Generation.Tokens
		for _, section := range doc.Editorial.Sections {
			switch section.ID {
			case "01":
				row.Persona = section.Summary.Text
			case "02":
				row.Teaser = section.Summary.Text
			}
		}
	}
	for _, figure := range doc.Figures[:min(3, len(doc.Figures))] {
		value, _ := insightsReportMetric(doc.Snapshot, figure.MetricKey)
		row.Metrics = append(row.Metrics, wsmeta.InsightsReportTile{MetricKey: figure.MetricKey, Label: figure.Label, Value: value})
	}
	filename := filepath.Join(h.dir, doc.ID+".html")
	insightsReportFileOperation("file-create")
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return row, err
	}
	insightsReportFileOperation("file-write")
	n, writeErr := file.Write(raw)
	insightsReportFileOperation("file-close")
	closeErr := file.Close()
	if writeErr == nil && n != len(raw) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(filename)
		return row, writeErr
	}
	if err = d.meta.InsertInsightsReport(context.Background(), row); err != nil {
		_ = os.Remove(filename)
		return row, err
	}
	return row, nil
}

func (d *Daemon) deleteInsightsReport(id string) error {
	h := d.insightsReports
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.rows[id]; !ok {
		return os.ErrNotExist
	}
	file := filepath.Join(h.dir, id+".html")
	staged := file + ".deleting"
	insightsReportFileOperation("file-rename")
	if err := os.Rename(file, staged); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := d.meta.DeleteInsightsReport(context.Background(), id); err != nil {
		_ = os.Rename(staged, file)
		return err
	}
	insightsReportFileOperation("file-remove")
	if err := os.Remove(staged); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Restore the row and name so a failed action remains retryable.
		restore := d.meta.InsertInsightsReport(context.Background(), h.rows[id])
		if restore == nil {
			_ = os.Rename(staged, file)
		} else {
			delete(h.rows, id)
		}
		return err
	}
	delete(h.rows, id)
	return nil
}

func insightsReportJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func insightsReportError(w http.ResponseWriter, r *http.Request, status int, code, key string) {
	lang, _ := requestLang(r)
	message := wsi18n.T(lang, "js.insights.report.failed")
	switch key {
	case "unavailable":
		message = wsi18n.T(lang, "js.insights.report.unavailable")
	case "invalid_request":
		message = wsi18n.T(lang, "js.insights.report.invalid_request")
	case "llm_unavailable":
		message = wsi18n.T(lang, "js.insights.report.llm_unavailable")
	}
	insightsReportJSON(w, status, map[string]string{"code": code, "error": message})
}
func (d *Daemon) handleInsightsJobs(w http.ResponseWriter, r *http.Request) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if !own {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", 405)
		return
	}
	if d.insightsReports == nil {
		insightsReportError(w, r, 503, "unavailable", "unavailable")
		return
	}
	var req insightsReportRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		insightsReportError(w, r, 400, "invalid_request", "invalid_request")
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		insightsReportError(w, r, 400, "invalid_request", "invalid_request")
		return
	}
	lang, _ := requestLang(r)
	id, err := d.queueInsightsReport(req, lang, requestTheme(r), true)
	if err != nil {
		if err.Error() == "llm unavailable" {
			insightsReportError(w, r, 400, "llm_unavailable", "llm_unavailable")
			return
		}
		insightsReportError(w, r, 400, "invalid_request", "invalid_request")
		return
	}
	insightsReportJSON(w, 202, map[string]string{"job_id": id})
}
func (d *Daemon) handleInsightsJob(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/insights/jobs/")
	if d.insightsReports == nil {
		http.NotFound(w, r)
		return
	}
	h := d.insightsReports
	h.mu.RLock()
	job, ok := h.jobs[id]
	h.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	insightsReportJSON(w, 200, job)
}
func (d *Daemon) handleInsightsReports(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	if d.insightsReports == nil {
		insightsReportError(w, r, 503, "unavailable", "unavailable")
		return
	}
	insightsReportJSON(w, 200, map[string]any{"reports": d.insightsReports.list()})
}
func (d *Daemon) handleInsightsReport(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/insights/reports/")
	parts := strings.Split(rest, "/")
	if len(parts) > 2 || !insightsReportID.MatchString(parts[0]) || d.insightsReports == nil {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	if len(parts) == 1 {
		if r.Method != http.MethodDelete {
			w.Header().Set("Allow", "DELETE")
			http.Error(w, "method not allowed", 405)
			return
		}
		local, own := TrustedWrite(r)
		if !local {
			http.NotFound(w, r)
			return
		}
		if !own {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		err := d.deleteInsightsReport(id)
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			insightsReportError(w, r, 500, "delete_failed", "failed")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if parts[1] != "frame" && parts[1] != "download" {
		http.NotFound(w, r)
		return
	}
	if !readMethod(w, r) {
		return
	}
	variant := r.URL.Query().Get("variant")
	if variant == "" {
		variant = "full"
	}
	if variant != "full" && variant != "shareable" {
		insightsReportError(w, r, 400, "invalid_request", "invalid_request")
		return
	}
	h := d.insightsReports
	h.mu.RLock()
	row, ok := h.rows[id]
	if !ok {
		h.mu.RUnlock()
		http.NotFound(w, r)
		return
	}
	insightsReportFileOperation("file-read")
	raw, err := os.ReadFile(filepath.Join(h.dir, id+".html"))
	h.mu.RUnlock()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if parts[1] == "download" {
		if variant == "shareable" {
			raw, err = shareableInsightsReport(raw)
			if err != nil {
				insightsReportError(w, r, 500, "download_failed", "failed")
				return
			}
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "insights-"+time.UnixMilli(row.CreatedMs).UTC().Format("2006-01-02")+"-"+id[:8]+"-"+variant+".html"))
	}
	w.Header().Set("Content-Security-Policy", row.CSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodHead {
		_, _ = w.Write(raw)
	}
}
