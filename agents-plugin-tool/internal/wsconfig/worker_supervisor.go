package wsconfig

import (
	"strconv"
	"strings"
)

// Layered config keys for the daemon's two-stage worker supervisor.
//
// ItemAgentWorkerSupervisor is the opt-in toggle, stored per harness bucket
// as ItemAgentWorkerSupervisor+"."+<claude|codex|pi|pi-rpc|agy|werk|all>
// and read for the watched worker's harness, then .all, then the bare key;
// builtin off. It has no registered default scope, so a write naming no
// scope lands in the project: the opt-in is per project unless a write names
// repo or global.
//
// The cooldown (minutes between a worker's alerts, surviving turns) and the
// per-turn alert cap are integers >= 1 with a global default write scope.
const (
	ItemAgentWorkerSupervisor                = "agent.worker_supervisor"
	ItemAgentWorkerSupervisorCooldownMinutes = "agent.worker_supervisor_cooldown_minutes"
	ItemAgentWorkerSupervisorAlertCap        = "agent.worker_supervisor_alert_cap"
)

// Builtin defaults for the worker supervisor keys.
const (
	DefaultWorkerSupervisorEnabled         = false
	DefaultWorkerSupervisorCooldownMinutes = 15
	DefaultWorkerSupervisorAlertCap        = 3
)

// WorkerSupervisorConfig is the resolved supervisor setting for one worker.
type WorkerSupervisorConfig struct {
	Enabled         bool
	CooldownMinutes int
	AlertCap        int
}

// DefaultWorkerSupervisorConfig returns the builtin supervisor settings.
func DefaultWorkerSupervisorConfig() WorkerSupervisorConfig {
	return WorkerSupervisorConfig{
		Enabled:         DefaultWorkerSupervisorEnabled,
		CooldownMinutes: DefaultWorkerSupervisorCooldownMinutes,
		AlertCap:        DefaultWorkerSupervisorAlertCap,
	}
}

// ResolveWorkerSupervisor resolves the supervisor setting for a worker on
// harness. The toggle takes the first set value of the harness bucket, the
// .all bucket, and the bare key; values that fail to parse fall back to the
// defaults, and a read error leaves the supervisor off.
func ResolveWorkerSupervisor(resolver *Resolver, sessionKey, harness string) WorkerSupervisorConfig {
	cfg := DefaultWorkerSupervisorConfig()
	if resolver == nil {
		return cfg
	}
	values, err := resolver.ListScalars(sessionKey, ItemAgentWorkerSupervisor)
	if err != nil {
		return cfg
	}
	byKey := make(map[string]string, len(values))
	for _, v := range values {
		byKey[v.Key] = v.Value
	}
	keys := []string{ItemAgentWorkerSupervisor + ".all", ItemAgentWorkerSupervisor}
	if harness = strings.TrimSpace(harness); harness != "" && harness != "all" {
		keys = append([]string{ItemAgentWorkerSupervisor + "." + harness}, keys...)
	}
	for _, key := range keys {
		raw, ok := byKey[key]
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		if b, ok := parseConfigBool(raw); ok {
			cfg.Enabled = b
		}
		break
	}
	if n, ok := positiveConfigInt(byKey[ItemAgentWorkerSupervisorCooldownMinutes]); ok {
		cfg.CooldownMinutes = n
	}
	if n, ok := positiveConfigInt(byKey[ItemAgentWorkerSupervisorAlertCap]); ok {
		cfg.AlertCap = n
	}
	return cfg
}

func positiveConfigInt(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	return n, err == nil && n >= 1
}
