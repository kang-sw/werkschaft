package wsdashboard

import "sync"

const boardAuditModule = "board-audit.mjs"

var boardAuditOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, boardAuditModule)
	return hashFrontendModule("board-audit", body, err)
})

func boardAuditAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(boardAuditModule)
		return hashFrontendModule("board-audit", body, err)
	}
	return boardAuditOnce()
}
