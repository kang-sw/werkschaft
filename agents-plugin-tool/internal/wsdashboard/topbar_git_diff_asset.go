package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// topbarGitDiffModule is the top bar's live branch diff (frontend/src/
// topbar-git-diff.ts): it reads the git region's data carrier (#gitdata)
// and draws the counts beside the branch pill of the head region, running
// no read of its own.
const topbarGitDiffModule = "topbar-git-diff.mjs"

var topbarGitDiffOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, topbarGitDiffModule)
	return hashFrontendModule("topbar-git-diff", body, err)
})

func topbarGitDiffAsset() (string, []byte) {
	name, data, _ := topbarGitDiffAssetFor(wsdevassets.Current())
	return name, data
}
func topbarGitDiffAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, topbarGitDiffModule)
		return liveFrontendModule("topbar-git-diff", body, err)
	}
	name, data := topbarGitDiffOnce()
	return name, data, nil
}
