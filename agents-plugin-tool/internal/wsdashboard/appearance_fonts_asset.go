package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const appearanceFontsModule = "appearance-fonts.mjs"

var appearanceFontsOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, appearanceFontsModule)
	return hashFrontendModule("appearance-fonts", body, err)
})

func appearanceFontsAsset() (string, []byte) {
	name, data, _ := appearanceFontsAssetFor(wsdevassets.Current())
	return name, data
}
func appearanceFontsAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, appearanceFontsModule)
		return liveFrontendModule("appearance-fonts", body, err)
	}
	name, data := appearanceFontsOnce()
	return name, data, nil
}
