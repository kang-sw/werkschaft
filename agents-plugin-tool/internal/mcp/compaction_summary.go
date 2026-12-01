package mcp

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

var packagedCompactionSummaryStage = sync.OnceValues(func() (wsagent.SupervisorStage, error) {
	root, err := wsrsrc.PackageResources("ws")
	if err != nil {
		return wsagent.SupervisorStage{}, err
	}
	return supervisorStageFrom(root, wsagent.CompactionSummaryRole)
})

// PackagedCompactionSummaryStage loads the internal pooled summary prompt and schema.
func PackagedCompactionSummaryStage() (wsagent.SupervisorStage, error) {
	return packagedCompactionSummaryStage()
}
