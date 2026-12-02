package wsdashboard

import "sync"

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
	if devAssets.Load() != nil {
		body, err := generatedAsset(topbarGitDiffModule)
		return hashFrontendModule("topbar-git-diff", body, err)
	}
	return topbarGitDiffOnce()
}
