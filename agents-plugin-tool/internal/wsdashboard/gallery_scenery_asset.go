package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const gallerySceneryModule = "gallery-scenery.mjs"

var gallerySceneryOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, gallerySceneryModule)
	return hashFrontendModule("gallery-scenery", body, err)
})

func gallerySceneryAsset() (string, []byte) {
	name, data, _ := gallerySceneryAssetFor(wsdevassets.Current())
	return name, data
}
func gallerySceneryAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, gallerySceneryModule)
		return liveFrontendModule("gallery-scenery", body, err)
	}
	name, data := gallerySceneryOnce()
	return name, data, nil
}

func gallerySceneryAssetName() string  { name, _ := gallerySceneryAsset(); return name }
func gallerySceneryAssetBytes() []byte { _, body := gallerySceneryAsset(); return body }
