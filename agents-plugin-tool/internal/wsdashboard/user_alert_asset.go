package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const userAlertModule = "user-alert.mjs"

var userAlertOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, userAlertModule)
	return hashFrontendModule("user-alert", body, err)
})

func userAlertAsset() (string, []byte) {
	name, data, _ := userAlertAssetFor(wsdevassets.Current())
	return name, data
}
func userAlertAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, userAlertModule)
		return liveFrontendModule("user-alert", body, err)
	}
	name, data := userAlertOnce()
	return name, data, nil
}
