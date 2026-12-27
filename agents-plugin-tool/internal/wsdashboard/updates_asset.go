package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// updatesPopoverModule is the lazy shell-footer Updates popover: harness
// update rows from /api/updates plus the Desktop Shell card driven by the
// sole window.werkschaftDesktop.update.onStatus listener.
const updatesPopoverModule = "updates-popover.mjs"

var updatesPopoverOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, updatesPopoverModule)
	return hashFrontendModule("updates-popover", body, err)
})

func updatesPopoverAsset() (string, []byte) {
	name, data, _ := updatesPopoverAssetFor(wsdevassets.Current())
	return name, data
}

func updatesPopoverAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, updatesPopoverModule)
		return liveFrontendModule("updates-popover", body, err)
	}
	name, data := updatesPopoverOnce()
	return name, data, nil
}
