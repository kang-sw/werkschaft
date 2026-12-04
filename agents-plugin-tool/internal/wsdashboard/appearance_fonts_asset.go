package wsdashboard

import "sync"

const appearanceFontsModule = "appearance-fonts.mjs"

var appearanceFontsOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, appearanceFontsModule)
	return hashFrontendModule("appearance-fonts", body, err)
})

func appearanceFontsAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(appearanceFontsModule)
		return hashFrontendModule("appearance-fonts", body, err)
	}
	return appearanceFontsOnce()
}
