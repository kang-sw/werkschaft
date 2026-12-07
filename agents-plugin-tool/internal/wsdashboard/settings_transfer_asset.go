package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const settingsTransferModule = "settings-transfer.mjs"

var settingsTransferOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, settingsTransferModule)
	return hashFrontendModule("settings-transfer", body, err)
})

func settingsTransferAsset() (string, []byte) {
	name, data, _ := settingsTransferAssetFor(wsdevassets.Current())
	return name, data
}
func settingsTransferAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, settingsTransferModule)
		return liveFrontendModule("settings-transfer", body, err)
	}
	name, data := settingsTransferOnce()
	return name, data, nil
}
