package wsdashboard

import "sync"

const gallerySceneryModule = "gallery-scenery.mjs"

var gallerySceneryOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, gallerySceneryModule)
	return hashFrontendModule("gallery-scenery", body, err)
})

func gallerySceneryAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(gallerySceneryModule)
		return hashFrontendModule("gallery-scenery", body, err)
	}
	return gallerySceneryOnce()
}

func gallerySceneryAssetName() string  { name, _ := gallerySceneryAsset(); return name }
func gallerySceneryAssetBytes() []byte { _, body := gallerySceneryAsset(); return body }
