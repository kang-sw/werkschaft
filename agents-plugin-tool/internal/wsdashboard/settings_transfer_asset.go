package wsdashboard

import "sync"

const settingsTransferModule = "settings-transfer.mjs"

var settingsTransferOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, settingsTransferModule)
	return hashFrontendModule("settings-transfer", body, err)
})

func settingsTransferAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(settingsTransferModule)
		return hashFrontendModule("settings-transfer", body, err)
	}
	return settingsTransferOnce()
}
