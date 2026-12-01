package wsdashboard

import "sync"

var textFileOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, "textfile-classic.mjs")
	return hashFrontendModule("textfile", body, err)
})

func textFileAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset("textfile-classic.mjs")
		return hashFrontendModule("textfile", body, err)
	}
	return textFileOnce()
}
