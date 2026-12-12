package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

type importAdapterRunner struct {
	launch wsagent.ImportLaunch
	err    error
	staged string
}

func (r *importAdapterRunner) PrepareImportLaunch(json.RawMessage) (wsagent.ImportLaunch, error) {
	return r.launch, r.err
}
func (r *importAdapterRunner) ImportSummaryTarget(l wsagent.ImportLaunch) wsagent.AcquireSpec {
	return wsagent.AcquireSpec{Harness: "codex", Model: "summary-model", Effort: "low", Provider: "routed", Mode: wsagent.PureOneShot}
}
func (r *importAdapterRunner) CreateImportedLead(l wsagent.ImportLaunch, dir string) (wsagent.State, error) {
	r.staged = dir
	return wsagent.State{ID: "reply-id"}, r.err
}

type importAdapterPool struct {
	req wsagent.EphemeralRequest
	ctx context.Context
}

func (p *importAdapterPool) Execute(ctx context.Context, r wsagent.EphemeralRequest) (string, error) {
	p.ctx = ctx
	p.req = r
	return "structured-summary", nil
}
func TestClaudeImportAdapter(t *testing.T) {
	runner := &importAdapterRunner{launch: wsagent.ImportLaunch{Root: "/workspace", Harness: "claude", Model: "target-model", Effort: "high", Provider: "target"}}
	pool := &importAdapterPool{}
	a := claudeImportAdapter{agents: runner, pool: pool}
	l, err := a.PrepareLaunch(json.RawMessage("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if l.Root != runner.launch.Root || l.Harness != runner.launch.Harness || !reflect.DeepEqual(l.Handle, runner.launch) {
		t.Fatalf("launch fields lost: %+v", l)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := wsdashboard.ClaudeImportSummaryRequest{SystemPrompt: "system", Prompt: "digest", ResponseSchema: json.RawMessage(`{"type":"object"}`), ResponseStartTimeout: 30 * time.Second, InferenceTimeout: 180 * time.Second, Role: "claude-import"}
	got, err := a.Summarize(ctx, l, req)
	if err != nil || got != "structured-summary" {
		t.Fatalf("summary %q %v", got, err)
	}
	r := pool.req
	if pool.ctx != ctx || r.Acquire.Model != "summary-model" || r.Acquire.Harness != "codex" || r.Acquire.SystemPrompt != req.SystemPrompt || r.Prompt != req.Prompt || !reflect.DeepEqual(r.ResponseSchema, req.ResponseSchema) || r.ResponseStartTimeout != req.ResponseStartTimeout || r.InferenceTimeout != req.InferenceTimeout || r.Attribution.Role != req.Role {
		t.Fatalf("pool call lost contract: %+v", r)
	}
	id, err := a.CreateLead(l, "staging")
	if err != nil || id != "reply-id" || runner.staged != "staging" {
		t.Fatalf("create: %s %v %s", id, err, runner.staged)
	}
	refusal := errors.New("launch refused")
	runner.err = refusal
	if _, err = a.PrepareLaunch(nil); err != refusal {
		t.Fatalf("refusal replaced: %v", err)
	}
}
