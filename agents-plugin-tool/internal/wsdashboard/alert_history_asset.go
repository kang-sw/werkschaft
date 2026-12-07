package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// alertHistoryModule is the topbar alarm-history bell and popover
// (frontend/src/alert-history.ts). The shell loads it on its page stream's
// first `alert-history` revision, from the content-hashed /s/ name the shell
// <html> element carries in data-alert-history-module.
const alertHistoryModule = "alert-history.mjs"

var alertHistoryOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, alertHistoryModule)
	return hashFrontendModule("alert-history", body, err)
})

func alertHistoryAsset() (string, []byte) {
	name, data, _ := alertHistoryAssetFor(wsdevassets.Current())
	return name, data
}
func alertHistoryAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, alertHistoryModule)
		return liveFrontendModule("alert-history", body, err)
	}
	name, data := alertHistoryOnce()
	return name, data, nil
}
