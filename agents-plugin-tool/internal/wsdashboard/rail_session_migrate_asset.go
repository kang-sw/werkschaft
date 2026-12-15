package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// railSessionMigrateModule is the session rail's Move/Clone dialog
// (frontend/src/rail-session-migrate.ts): it installs window.WsRailMigrate,
// which the rail's drag and row menu read for a hosted lead's cross
// workspace/worktree target, and runs /rail/sessions/migrate[/preview].
const railSessionMigrateModule = "rail-session-migrate.mjs"

var railSessionMigrateOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, railSessionMigrateModule)
	return hashFrontendModule("rail-session-migrate", body, err)
})

func railSessionMigrateAsset() (string, []byte) {
	name, data, _ := railSessionMigrateAssetFor(wsdevassets.Current())
	return name, data
}

func railSessionMigrateAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, railSessionMigrateModule)
		return liveFrontendModule("rail-session-migrate", body, err)
	}
	name, data := railSessionMigrateOnce()
	return name, data, nil
}
