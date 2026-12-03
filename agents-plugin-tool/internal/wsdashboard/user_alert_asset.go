package wsdashboard

import "sync"

const userAlertModule = "user-alert.mjs"

var userAlertOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, userAlertModule)
	return hashFrontendModule("user-alert", body, err)
})

func userAlertAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(userAlertModule)
		return hashFrontendModule("user-alert", body, err)
	}
	return userAlertOnce()
}
