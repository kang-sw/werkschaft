package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

var tasksPanelOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, tasksPanelModule)
	return hashFrontendModule("tasks-panel", body, err)
})

func tasksPanelAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, tasksPanelModule)
		return liveFrontendModule("tasks-panel", body, err)
	}
	name, data := tasksPanelOnce()
	return name, data, nil
}
