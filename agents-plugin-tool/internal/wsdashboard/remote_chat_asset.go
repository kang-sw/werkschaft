package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const remoteChatModule = "remote-chat.mjs"

var remoteChatOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, remoteChatModule)
	return hashFrontendModule("remote-chat", body, err)
})

func remoteChatAsset() (string, []byte) {
	name, data, _ := remoteChatAssetFor(wsdevassets.Current())
	return name, data
}
func remoteChatAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, remoteChatModule)
		return liveFrontendModule("remote-chat", body, err)
	}
	name, data := remoteChatOnce()
	return name, data, nil
}
