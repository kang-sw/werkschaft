package wsdashboard

import "sync"

const alarmCommandModule = "alarm-command.mjs"

var alarmCommandOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, alarmCommandModule)
	return hashFrontendModule("alarm-command", body, err)
})

func alarmCommandAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(alarmCommandModule)
		return hashFrontendModule("alarm-command", body, err)
	}
	return alarmCommandOnce()
}
