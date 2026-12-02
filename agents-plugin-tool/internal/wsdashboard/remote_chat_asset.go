package wsdashboard

import "sync"

const remoteChatModule = "remote-chat.mjs"

var remoteChatOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, remoteChatModule)
	return hashFrontendModule("remote-chat", body, err)
})

func remoteChatAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(remoteChatModule)
		return hashFrontendModule("remote-chat", body, err)
	}
	return remoteChatOnce()
}
