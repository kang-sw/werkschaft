package wsagent

import (
	"errors"
	"fmt"
	"strings"
)

// tinyAcquire is for daemon decisions on behalf of a hosted lead. The caller
// harness comes from the lead record, even when the shared decision role
// resolves to a different backend. Resolution goes through the tier graph's
// decision role (project config at root included): an unset decision uses
// the caller's harness lightweight default or its small fallback, and an
// explicit decision route that refuses (disabled, unavailable, unsupported
// or missing binding) surfaces its error here without retrying another
// harness or falling back to a default. The deprecated agent.tiny key is
// not read at runtime.
func (r *Runner) tinyAcquire(pool SupervisorPool, root, replyID, harness, system string) (AcquireSpec, error) {
	if pool == nil {
		return AcquireSpec{}, errors.New("decision model pool is unavailable")
	}
	cfg := r.opts.Config
	cfg.RepoRoot = root
	caller := AgentCaller{Config: cfg, Parent: ParentRef{ReplyID: replyID}, Harness: harness}
	graph, err := r.tierGraph(caller)
	if err != nil {
		return AcquireSpec{}, err
	}
	routed, err := graph.ResolveDecision(harness, r.RootLeadHarness(caller))
	if err != nil {
		return AcquireSpec{}, err
	}
	binding, err := NewTierBindingResolver(cfg, r.opts.Backends).Routed(routed)
	if err != nil {
		return AcquireSpec{}, err
	}
	target := binding.Backend
	if err := disabledHarnessError(cfg, target); err != nil {
		return AcquireSpec{}, err
	}
	if target == "" || strings.TrimSpace(binding.Model) == "" || !pool.SupportsHarness(target) {
		return AcquireSpec{}, fmt.Errorf("no usable ephemeral decision model for %q", target)
	}
	if why := r.SpawnableHarness(harness, target); why != "" {
		return AcquireSpec{}, errors.New(why)
	}
	if why := r.workerProviderGap(target, binding.Provider); why != "" {
		return AcquireSpec{}, errors.New(why)
	}
	return AcquireSpec{
		Harness: target, Model: binding.Model, Effort: binding.Effort,
		Provider: binding.Provider, Mode: PureOneShot, SystemPrompt: system,
	}, nil
}
