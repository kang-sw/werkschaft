package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const railHistoryModule = "rail-history.mjs"

var railHistoryOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, railHistoryModule)
	return hashFrontendModule("rail-history", body, err)
})

func railHistoryAsset() (string, []byte) {
	name, data, _ := railHistoryAssetFor(wsdevassets.Current())
	return name, data
}
func railHistoryAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, railHistoryModule)
		return liveFrontendModule("rail-history", body, err)
	}
	name, data := railHistoryOnce()
	return name, data, nil
}
