package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const lockTraceModule = "lock-trace-dump.mjs"

var lockTraceOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, lockTraceModule)
	return hashFrontendModule("lock-trace-dump", body, err)
})

func lockTraceAsset() (string, []byte) {
	name, data, _ := lockTraceAssetFor(wsdevassets.Current())
	return name, data
}
func lockTraceAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, lockTraceModule)
		return liveFrontendModule("lock-trace-dump", body, err)
	}
	name, data := lockTraceOnce()
	return name, data, nil
}
