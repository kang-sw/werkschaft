package mcp

import (
	"strconv"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Guardrail knobs of the two-stage worker supervisor. Its per-harness toggle
// (agent.worker_supervisor) is a configRegistry entry.
var (
	workerSupervisorCooldownKey = declaredConfigKey{
		Key:          wsconfig.ItemAgentWorkerSupervisorCooldownMinutes,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(1),
		Description:  "Minutes the worker supervisor waits after alerting a parent lead about a worker before it may alert about that worker again; the cooldown survives the worker's turns.",
		DefaultScope: wsconfig.ScopeGlobal,
		Default:      strconv.Itoa(wsconfig.DefaultWorkerSupervisorCooldownMinutes),
		DefaultValue: int64(wsconfig.DefaultWorkerSupervisorCooldownMinutes),
	}
	workerSupervisorAlertCapKey = declaredConfigKey{
		Key:          wsconfig.ItemAgentWorkerSupervisorAlertCap,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(1),
		Description:  "Maximum worker supervisor alerts about one worker turn; the count resets when the worker starts a new turn.",
		DefaultScope: wsconfig.ScopeGlobal,
		Default:      strconv.Itoa(wsconfig.DefaultWorkerSupervisorAlertCap),
		DefaultValue: int64(wsconfig.DefaultWorkerSupervisorAlertCap),
	}
)

// workerSupervisorKeys lists the supervisor guardrail knobs for every built-in registration site.
var workerSupervisorKeys = []declaredConfigKey{
	workerSupervisorCooldownKey,
	workerSupervisorAlertCapKey,
}
