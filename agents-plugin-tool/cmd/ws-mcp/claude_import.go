package main

import (
	"context"
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

type claudeImportAdapter struct {
	agents interface {
		PrepareImportLaunch(json.RawMessage) (wsagent.ImportLaunch, error)
		ImportSummaryTarget(wsagent.ImportLaunch) wsagent.AcquireSpec
		CreateImportedLead(wsagent.ImportLaunch, string) (wsagent.State, error)
	}
	pool interface {
		Execute(context.Context, wsagent.EphemeralRequest) (string, error)
	}
}

var _ wsdashboard.ClaudeImportBridge = claudeImportAdapter{}

func (a claudeImportAdapter) PrepareLaunch(raw json.RawMessage) (wsdashboard.ClaudeImportLaunch, error) {
	l, err := a.agents.PrepareImportLaunch(raw)
	if err != nil {
		return wsdashboard.ClaudeImportLaunch{}, err
	}
	return wsdashboard.ClaudeImportLaunch{Root: l.Root, Harness: l.Harness, Model: l.Model, Effort: l.Effort, Provider: l.Provider, Handle: l}, nil
}
func (a claudeImportAdapter) Summarize(ctx context.Context, l wsdashboard.ClaudeImportLaunch, req wsdashboard.ClaudeImportSummaryRequest) (string, error) {
	prepared := l.Handle.(wsagent.ImportLaunch)
	spec := a.agents.ImportSummaryTarget(prepared)
	spec.SystemPrompt = req.SystemPrompt
	return a.pool.Execute(ctx, wsagent.EphemeralRequest{
		Acquire: spec, Prompt: req.Prompt, ResponseSchema: req.ResponseSchema,
		ResponseStartTimeout: req.ResponseStartTimeout, InferenceTimeout: req.InferenceTimeout,
		Attribution: wsagent.EphemeralAttribution{Role: req.Role},
	})
}
func (a claudeImportAdapter) CreateLead(l wsdashboard.ClaudeImportLaunch, staging string) (string, error) {
	st, err := a.agents.CreateImportedLead(l.Handle.(wsagent.ImportLaunch), staging)
	return st.ID, err
}
