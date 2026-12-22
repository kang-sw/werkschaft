package mcp

import "fmt"

// HostedLeadStartState is model-bound context and its delivery acknowledgement.
// Delivered is idempotent and must only run after a successful send.
type HostedLeadStartState struct {
	Text      string
	Delivered func()
}

// RenderHostedLeadStartState reads mutable state through the lead's backend
// environment and root. Retries render again without consuming one-shot notices.
func RenderHostedLeadStartState(env []string, root string, render HostedRender, key string) (HostedLeadStartState, error) {
	s, release, err := hostedRenderServer(env, root, render, key, true)
	if err != nil {
		return HostedLeadStartState{}, fmt.Errorf("lead start state: %w", err)
	}
	defer release()
	rec, err := s.readStateForRestore(key, partAgenda|partTodos|partWhiteboard)
	if err != nil {
		return HostedLeadStartState{}, err
	}
	context := s.renderManualContext(key, rec, true)
	state := s.withCollectionState(s.withProjectModeForMode(s.renderSessionStateFor(rec, key), s.rootIsPlain(rec.Root)), key)
	text := state + "\n\n" + context.withState("")
	return HostedLeadStartState{Text: text, Delivered: context.delivered}, nil
}
