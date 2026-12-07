package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const boardAuditModule = "board-audit.mjs"

var boardAuditOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, boardAuditModule)
	return hashFrontendModule("board-audit", body, err)
})

func boardAuditAsset() (string, []byte) {
	name, data, _ := boardAuditAssetFor(wsdevassets.Current())
	return name, data
}
func boardAuditAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, boardAuditModule)
		return liveFrontendModule("board-audit", body, err)
	}
	name, data := boardAuditOnce()
	return name, data, nil
}
