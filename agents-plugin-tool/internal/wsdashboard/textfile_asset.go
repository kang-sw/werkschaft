package wsdashboard

import "sync"

var textFileOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, "textfile.mjs")
	return hashFrontendModule("textfile", body, err)
})

func textFileAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset("textfile.mjs")
		return hashFrontendModule("textfile", body, err)
	}
	return textFileOnce()
}
