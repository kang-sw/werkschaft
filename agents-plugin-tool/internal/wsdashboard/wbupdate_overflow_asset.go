package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// wbupdateOverflowModule is the standalone overflow-only bottom fade gating
// module (frontend/src/wbupdate-preview-overflow.ts): it toggles
// data-overflow="1" on .wbupdate-panel-body inside LayoutScheduler phases
// across initial boot, SSE appends, /history prepends, and resize events.
const wbupdateOverflowModule = "wbupdate-preview-overflow.mjs"

var wbupdateOverflowOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, wbupdateOverflowModule)
	return hashFrontendModule("wbupdate-preview-overflow", body, err)
})

func wbupdateOverflowAsset() (string, []byte) {
	name, data, _ := wbupdateOverflowAssetFor(wsdevassets.Current())
	return name, data
}
func wbupdateOverflowAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, wbupdateOverflowModule)
		return liveFrontendModule("wbupdate-preview-overflow", body, err)
	}
	name, data := wbupdateOverflowOnce()
	return name, data, nil
}
