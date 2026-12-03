package wsdashboard

import "sync"

const extChatDrawerModule = "ext-chat-drawer.mjs"

var extChatDrawerOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, extChatDrawerModule)
	return hashFrontendModule("ext-chat-drawer", body, err)
})

func extChatDrawerAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(extChatDrawerModule)
		return hashFrontendModule("ext-chat-drawer", body, err)
	}
	return extChatDrawerOnce()
}
