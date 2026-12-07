package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

var textFileOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, "textfile-classic.mjs")
	return hashFrontendModule("textfile", body, err)
})

func textFileAsset() (string, []byte) {
	name, data, _ := textFileAssetFor(wsdevassets.Current())
	return name, data
}
func textFileAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, "textfile-classic.mjs")
		return liveFrontendModule("textfile", body, err)
	}
	name, data := textFileOnce()
	return name, data, nil
}
