package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// sessionUsageModalModule is the session telemetry modal (frontend/src/
// session-usage-modal.ts): on the context bar's session-usage open event it
// fetches GET /s/{id}/usage once and shows the session tree's token usage in
// a body-level dialog with View D's table (WsUsage.tokenViewD).
const sessionUsageModalModule = "session-usage-modal.mjs"

var sessionUsageModalOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, sessionUsageModalModule)
	return hashFrontendModule("session-usage-modal", body, err)
})

func sessionUsageModalAsset() (string, []byte) {
	name, data, _ := sessionUsageModalAssetFor(wsdevassets.Current())
	return name, data
}

func sessionUsageModalAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, sessionUsageModalModule)
		return liveFrontendModule("session-usage-modal", body, err)
	}
	name, data := sessionUsageModalOnce()
	return name, data, nil
}
