package main

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// WithCompanionWorkChoice orders every explicit selection before ensure and
// before the runner conversation lock. Reattachment is metadata-only: posting
// from a retained full session page must work before Messenger is opened.
func (r *companionRuntime) WithCompanionWorkChoice(id string, apply func(save func(string, *wsconfig.CompanionModelChoice) error) (wsagent.State, error)) (wsagent.State, error) {
	r.workLaunchMu.Lock()
	defer r.workLaunchMu.Unlock()
	r.mu.Lock()
	current := r.workReplyID
	closed := r.closedRuntime
	held := r.workHandoff != nil
	r.mu.Unlock()
	if current == "" && !closed && !held {
		current, _ = r.reattachWorkLocked(r.liveDaemon())
	}
	if closed || held || current != id || r.agents != nil && r.agents.IsCompanionHandoffHeld(id) {
		return wsagent.State{}, wsagent.ErrCompanionChoiceStale
	}
	return apply(func(preset string, choice *wsconfig.CompanionModelChoice) error {
		if err := wsconfig.SaveCompanionWorkChoice(r.configOpts, preset, choice); err != nil {
			return fmt.Errorf("save companion choice: %w", err)
		}
		return nil
	})
}
