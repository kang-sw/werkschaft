package wsdashboard

import "sync"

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
	if devAssets.Load() != nil {
		body, err := generatedAsset(alertHistoryModule)
		return hashFrontendModule("alert-history", body, err)
	}
	return alertHistoryOnce()
}
