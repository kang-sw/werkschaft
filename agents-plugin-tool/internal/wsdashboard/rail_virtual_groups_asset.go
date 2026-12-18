package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const railVirtualGroupsModule = "rail-virtual-groups.mjs"

var railVirtualGroupsOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, railVirtualGroupsModule)
	return hashFrontendModule("rail-virtual-groups", body, err)
})

func railVirtualGroupsAsset() (string, []byte) {
	name, data, _ := railVirtualGroupsAssetFor(wsdevassets.Current())
	return name, data
}

func railVirtualGroupsAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, railVirtualGroupsModule)
		return liveFrontendModule("rail-virtual-groups", body, err)
	}
	name, data := railVirtualGroupsOnce()
	return name, data, nil
}
