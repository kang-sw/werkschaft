package main

import (
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
)

// renderHostedLeadStartState selects the same backend and root-scoped package
// environment as the restore renderer, leaving acknowledgement to the runner.
func renderHostedLeadStartState(render mcp.HostedRender, dir, key string) (wsagent.LeadStartState, error) {
	env, err := hostedRenderEnv(dir)
	if err != nil {
		return wsagent.LeadStartState{}, err
	}
	state, err := mcp.RenderHostedLeadStartState(env, dir, render, key)
	return wsagent.LeadStartState{Text: state.Text, Delivered: state.Delivered}, err
}
