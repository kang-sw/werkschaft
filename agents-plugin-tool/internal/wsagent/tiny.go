package wsagent

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// tinyAcquire is for daemon decisions on behalf of a hosted lead. The caller
// harness comes from the lead record, even when the global slot targets a
// different backend. A refusal must not retry on another harness.
func (r *Runner) tinyAcquire(pool SupervisorPool, root, replyID, harness, system string) (AcquireSpec, error) {
	if pool == nil {
		return AcquireSpec{}, errors.New("decision model pool is unavailable")
	}
	cfg := r.opts.Config
	cfg.RepoRoot = root
	binding, found, err := wsconfig.ResolveTiny(cfg, harness)
	if err != nil {
		return AcquireSpec{}, err
	}
	if !found {
		caller := AgentCaller{Config: cfg, Parent: ParentRef{ReplyID: replyID}, Harness: harness}
		graph, err := r.tierGraph(caller)
		if err != nil {
			return AcquireSpec{}, err
		}
		routed, err := graph.Resolve("small", harness, r.RootLeadHarness(caller))
		if err != nil {
			return AcquireSpec{}, err
		}
		binding, err = NewTierBindingResolver(cfg, r.opts.Backends).Routed(routed)
		if err != nil {
			return AcquireSpec{}, err
		}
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
