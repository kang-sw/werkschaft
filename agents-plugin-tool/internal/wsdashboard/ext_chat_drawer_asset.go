package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const extChatDrawerModule = "ext-chat-drawer.mjs"

var extChatDrawerOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, extChatDrawerModule)
	return hashFrontendModule("ext-chat-drawer", body, err)
})

func extChatDrawerAsset() (string, []byte) {
	name, data, _ := extChatDrawerAssetFor(wsdevassets.Current())
	return name, data
}
func extChatDrawerAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, extChatDrawerModule)
		return liveFrontendModule("ext-chat-drawer", body, err)
	}
	name, data := extChatDrawerOnce()
	return name, data, nil
}
