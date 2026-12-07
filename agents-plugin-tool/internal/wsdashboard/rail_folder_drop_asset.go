package wsdashboard

import "sync"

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
	if devAssets.Load() != nil {
		body, err := generatedAsset(railFolderDropModule)
		return hashFrontendModule("rail-folder-drop", body, err)
	}
	return railFolderDropOnce()
}
