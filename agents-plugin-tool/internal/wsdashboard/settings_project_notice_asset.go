package wsdashboard

import "sync"

const settingsProjectNoticeModule = "settings-project-notice.mjs"

var settingsProjectNoticeOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, settingsProjectNoticeModule)
	return hashFrontendModule("settings-project-notice", body, err)
})

func settingsProjectNoticeAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(settingsProjectNoticeModule)
		return hashFrontendModule("settings-project-notice", body, err)
	}
	return settingsProjectNoticeOnce()
}
