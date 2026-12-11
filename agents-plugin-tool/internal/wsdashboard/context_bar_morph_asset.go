package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// contextBarModule is the composer's morphing context bar (frontend/src/
// context-bar-morph.ts): on hover or focus of the r-ctx row it morphs the
// bar into the segmented bar-pie, lays out its labels and callouts, and on
// click dispatches the session-usage open event. It reads only the region's
// markup and data attributes, running no read of its own.
const contextBarModule = "context-bar-morph.mjs"

var contextBarOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, contextBarModule)
	return hashFrontendModule("context-bar-morph", body, err)
})

func contextBarAsset() (string, []byte) {
	name, data, _ := contextBarAssetFor(wsdevassets.Current())
	return name, data
}

func contextBarAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, contextBarModule)
		return liveFrontendModule("context-bar-morph", body, err)
	}
	name, data := contextBarOnce()
	return name, data, nil
}
