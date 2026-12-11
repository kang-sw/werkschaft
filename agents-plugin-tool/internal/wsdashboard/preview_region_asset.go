package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const previewRegionModule = "preview-region-capture.mjs"

var previewRegionOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, previewRegionModule)
	return hashFrontendModule("preview-region-capture", body, err)
})

func previewRegionAsset() (string, []byte) {
	name, data, _ := previewRegionAssetFor(wsdevassets.Current())
	return name, data
}
func previewRegionAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, previewRegionModule)
		return liveFrontendModule("preview-region-capture", body, err)
	}
	name, data := previewRegionOnce()
	return name, data, nil
}
