package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type composerChangesRows struct {
	execjob.HostedStore
	rows []execjob.HostedJobRow
}

func (s *composerChangesRows) Load() ([]execjob.HostedJobRow, error) { return s.rows, nil }
func (*composerChangesRows) Close() error                            { return nil }

type composerChangesHolders struct{ execjob.HostedHolders }
type composerChangesSessions struct{ execjob.HostedSessions }

type composerChangesSource struct{}

func (composerChangesSource) ReadSession(wsdashboard.Registration) (wsdashboard.SessionData, bool, error) {
	return wsdashboard.SessionData{}, true, nil
}

type composerChangesRunner struct {
	composerRunnerFake
	workerGen    uint64
	workerClosed bool
}

func (r *composerChangesRunner) ExecOwner(id string) (wsagent.ExecOwner, error) {
	if id == "worker" {
		if r.workerClosed {
			return wsagent.ExecOwner{}, errors.New("closed")
		}
		return wsagent.ExecOwner{ID: id, Gen: r.workerGen}, nil
	}
	return wsagent.ExecOwner{ID: id, Gen: r.target.Owner.Gen, Lead: true}, r.err
}
func (*composerChangesRunner) Subtree(id string) []wsagent.SubtreeNode {
	if id == "worker" {
		return []wsagent.SubtreeNode{{ID: id, Label: "worker label"}}
	}
	return []wsagent.SubtreeNode{{ID: id, Label: "lead label"}, {ID: "worker", Label: "worker label", Depth: 1, Path: []string{"worker label"}}}
}

func TestComposerExecChangesBindingWorkerGenerationAndScopes(t *testing.T) {
	// All reads pass through the actual composerExec adapter, live dashboard
	// authorization, Hosted cursor/index read, and production JSON encoding.
	rows := make([]execjob.HostedJobRow, 0, 4104)
	for i := 0; i < 4104; i++ {
		owner := "lead"
		if i%2 == 1 {
			owner = "worker"
		}
		row := execjob.HostedJobRow{ID: fmt.Sprintf("exec_binding_%04d", i), Owner: owner, Gen: 7, State: execjob.HostedExited, Command: "build", StartedAt: 1, EndedAt: 2, RealRoot: "/fixture"}
		if i >= 4096 {
			row.State = execjob.HostedRunning
			row.HolderID = fmt.Sprintf("holder-%d", i)
			row.EndedAt = 0
		}
		rows = append(rows, row)
	}
	h, err := execjob.NewHosted(execjob.HostedOptions{Store: &composerChangesRows{rows: rows}, Holders: composerChangesHolders{}, Sessions: composerChangesSessions{}, ExitDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	runner := &composerChangesRunner{workerGen: 7}
	runner.target.Owner = wsagent.ExecOwner{ID: "lead", Gen: 7, Lead: true}
	c := composerExec{runner: runner, hosted: h}
	dir := t.TempDir()
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), ScratchCapture: true, Sessions: composerChangesSource{}, Port: 0, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	project := t.TempDir()
	for _, id := range []string{"lead", "worker"} {
		if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{ReplyID: id, Project: project, Hosted: true, RegisteredAt: time.Now().UTC().Format(time.RFC3339Nano), HeartbeatAt: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	d.SetExecJobs(c)
	d.Index().Refresh()
	d.Index().Settle()
	credential := httptest.NewRequest("POST", "http://127.0.0.1/auth/cookie", nil)
	credential.RemoteAddr = "127.0.0.1:9"
	credential.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	credentials := httptest.NewRecorder()
	d.Handler().ServeHTTP(credentials, credential)
	var cookie struct{ Name, Value string }
	if credentials.Code != 200 || json.Unmarshal(credentials.Body.Bytes(), &cookie) != nil || cookie.Name == "" {
		t.Fatalf("credential=%d %s", credentials.Code, credentials.Body)
	}
	get := func(id, suffix, cursor string) *httptest.ResponseRecorder {
		path := "http://127.0.0.1/s/" + id + "/exec/" + suffix
		if cursor != "" {
			path += "?cursor=" + url.QueryEscape(cursor)
		}
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "127.0.0.1:9"
		r.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
		w := httptest.NewRecorder()
		d.Handler().ServeHTTP(w, r)
		return w
	}
	type changes struct {
		Cursor  string
		Reset   bool
		Upserts []struct {
			ID         string
			OwnerID    string   `json:"owner_id"`
			OwnerDepth *int     `json:"owner_depth"`
			OwnerPath  []string `json:"owner_path"`
			Written    int64
		}
		Self     int `json:"self_running"`
		Desc     int `json:"descendant_running"`
		Total    int `json:"total_running"`
		Finished int `json:"total_finished"`
	}
	decode := func(w *httptest.ResponseRecorder) changes {
		t.Helper()
		var out changes
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("read=%d %s", w.Code, w.Body)
		}
		return out
	}
	lead := decode(get("lead", "bg/changes", ""))
	worker := decode(get("worker", "bg/changes", ""))
	if !lead.Reset || !worker.Reset || len(lead.Upserts) != 4104 || len(worker.Upserts) != 2052 || lead.Self != 4 || lead.Desc != 4 || lead.Total != 8 || lead.Finished != 4096 || worker.Self != 4 || worker.Desc != 0 || worker.Finished != 2048 {
		t.Fatalf("wrong binding aggregates lead=%d/%d/%d/%d worker=%d/%d/%d/%d", lead.Self, lead.Desc, lead.Total, lead.Finished, worker.Self, worker.Desc, worker.Total, worker.Finished)
	}
	for _, row := range lead.Upserts {
		if row.OwnerID == "worker" && (row.OwnerDepth == nil || *row.OwnerDepth != 1 || len(row.OwnerPath) != 1 || row.OwnerPath[0] != "worker label") {
			t.Fatalf("worker presentation=%+v", row)
		}
	}
	if w := get("worker", "bg/changes", worker.Cursor); w.Code != 304 || w.Body.Len() != 0 {
		t.Fatalf("worker unchanged=%d", w.Code)
	}
	// The worker's ExecOwner.Gen, not ComposerOpen's lead generation, must
	// revoke its cursor even when the conversation ID and edges are reused.
	runner.workerClosed = true
	if w := get("worker", "bg/changes", worker.Cursor); w.Code != 404 {
		t.Fatalf("closed worker=%d", w.Code)
	}
	runner.workerClosed = false
	runner.workerGen++
	newWorker := decode(get("worker", "bg/changes", worker.Cursor))
	if !newWorker.Reset || newWorker.Cursor == worker.Cursor {
		t.Fatal("reopened worker reused old generation cursor")
	}
	if w := get("worker", "bg/changes", newWorker.Cursor); w.Code != 304 {
		t.Fatalf("new worker generation=%d", w.Code)
	}
	// Equal generations still cannot exchange owner/tree/root scope cursors.
	runner.workerGen = runner.target.Owner.Gen
	owner := decode(get("lead", "changes", ""))
	for _, request := range []struct{ id, suffix, cursor string }{{"lead", "bg/changes", owner.Cursor}, {"lead", "changes", lead.Cursor}, {"worker", "bg/changes", lead.Cursor}} {
		if out := decode(get(request.id, request.suffix, request.cursor)); !out.Reset {
			t.Fatal("foreign scope cursor accepted")
		}
	}
	// Same process, old/full client shape stays intact through this binding.
	for _, request := range []struct {
		id, suffix string
		count      int
	}{{"lead", "jobs", 2052}, {"lead", "bg/jobs", 4104}, {"worker", "bg/jobs", 2052}} {
		w := get(request.id, request.suffix, "")
		var out struct{ Jobs []json.RawMessage }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Jobs) != request.count {
			t.Fatalf("legacy %s/%s=%d rows=%d", request.id, request.suffix, w.Code, len(out.Jobs))
		}
	}
	// One Hosted output mutation reaches the bound owner and tree independently.
	h.HolderEvent("holder-4096", wsholder.Event{Event: "output", Stream: "stdout", Data: []byte("changed")})
	before := wsstate.FileIOCounters()["file_io_total"]
	for _, request := range []struct{ suffix, cursor string }{{"changes", owner.Cursor}, {"bg/changes", lead.Cursor}} {
		w := get("lead", request.suffix, request.cursor)
		out := decode(w)
		if out.Reset || len(out.Upserts) != 1 || out.Upserts[0].Written != 7 || out.Self != 4 || out.Finished == 0 {
			t.Fatalf("binding delta=%+v", out)
		}
		t.Logf("actual composerExec + Hosted 4096+8 %s: delta bytes=%d self=%d desc=%d finished=%d", request.suffix, w.Body.Len(), out.Self, out.Desc, out.Finished)
	}
	if ops := wsstate.FileIOCounters()["file_io_total"] - before; ops != 0 {
		t.Fatalf("binding delta added file ops=%d", ops)
	}
	runner.err = errors.New("lead closed")
	for _, suffix := range []string{"changes", "bg/changes", "jobs", "bg/jobs"} {
		if w := get("lead", suffix, owner.Cursor); w.Code != 404 {
			t.Fatalf("closed lead %s=%d", suffix, w.Code)
		}
	}
	runner.err = nil
	runner.target.Owner.Gen++
	for _, request := range []struct{ suffix, cursor string }{{"changes", owner.Cursor}, {"bg/changes", lead.Cursor}} {
		reset := decode(get("lead", request.suffix, request.cursor))
		if !reset.Reset || reset.Cursor == request.cursor {
			t.Fatalf("reopened lead reused %s cursor", request.suffix)
		}
		if w := get("lead", request.suffix, reset.Cursor); w.Code != 304 {
			t.Fatalf("fresh lead %s=%d", request.suffix, w.Code)
		}
	}
}
