package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const settingsProjectNoticeModule = "settings-project-notice.mjs"

var settingsProjectNoticeOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, settingsProjectNoticeModule)
	return hashFrontendModule("settings-project-notice", body, err)
})

func settingsProjectNoticeAsset() (string, []byte) {
	name, data, _ := settingsProjectNoticeAssetFor(wsdevassets.Current())
	return name, data
}
func settingsProjectNoticeAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, settingsProjectNoticeModule)
		return liveFrontendModule("settings-project-notice", body, err)
	}
	name, data := settingsProjectNoticeOnce()
	return name, data, nil
}
