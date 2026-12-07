package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// railFolderDropModule is the session rail OS folder drag-and-drop module
// (frontend/src/rail-folder-drop.ts): it mounts the rail drop overlay,
// forwards framed drag state to the shell, posts dropped paths to
// /rail/workspaces/drop, and reveals registered workspaces and worktrees.
const railFolderDropModule = "rail-folder-drop.mjs"

var railFolderDropOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, railFolderDropModule)
	return hashFrontendModule("rail-folder-drop", body, err)
})

func railFolderDropAsset() (string, []byte) {
	name, data, _ := railFolderDropAssetFor(wsdevassets.Current())
	return name, data
}
func railFolderDropAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, railFolderDropModule)
		return liveFrontendModule("rail-folder-drop", body, err)
	}
	name, data := railFolderDropOnce()
	return name, data, nil
}
