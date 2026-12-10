package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const boardJSONModule = "board-json.mjs"

var boardJSONOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, boardJSONModule)
	return hashFrontendModule("board-json", body, err)
})

func boardJSONAsset() (string, []byte) {
	name, data, _ := boardJSONAssetFor(wsdevassets.Current())
	return name, data
}

func boardJSONAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, boardJSONModule)
		return liveFrontendModule("board-json", body, err)
	}
	name, data := boardJSONOnce()
	return name, data, nil
}
