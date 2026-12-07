package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const alarmCommandModule = "alarm-command.mjs"

var alarmCommandOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, alarmCommandModule)
	return hashFrontendModule("alarm-command", body, err)
})

func alarmCommandAsset() (string, []byte) {
	name, data, _ := alarmCommandAssetFor(wsdevassets.Current())
	return name, data
}
func alarmCommandAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, alarmCommandModule)
		return liveFrontendModule("alarm-command", body, err)
	}
	name, data := alarmCommandOnce()
	return name, data, nil
}
