package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// wbReplyModule clamps chat whiteboard reply rows (.wbupdate-reply) to five
// lines and owns their expand/collapse toggle. Without the built module the
// server-rendered clamp stays on and the #eN jump still reaches the full text.
const wbReplyModule = "wbupdate-reply.mjs"

var wbReplyOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, wbReplyModule)
	return hashFrontendModule("wbupdate-reply", body, err)
})

func wbReplyAsset() (string, []byte) {
	name, data, _ := wbReplyAssetFor(wsdevassets.Current())
	return name, data
}

func wbReplyAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, wbReplyModule)
		return liveFrontendModule("wbupdate-reply", body, err)
	}
	name, data := wbReplyOnce()
	return name, data, nil
}
