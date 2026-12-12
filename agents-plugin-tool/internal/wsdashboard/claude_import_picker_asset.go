package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// claudeImportPickerModule is the Claude transcript import picker modal
// (frontend/src/claude-import-picker.ts): listens for the New Session modal's
// ws:claude-import-open event, discovers and previews Claude Code JSONL
// transcripts, runs compaction import jobs, and opens the created session.
const claudeImportPickerModule = "claude-import-picker.mjs"

var claudeImportPickerOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, claudeImportPickerModule)
	return hashFrontendModule("claude-import-picker", body, err)
})

func claudeImportPickerAsset() (string, []byte) {
	name, data, _ := claudeImportPickerAssetFor(wsdevassets.Current())
	return name, data
}

func claudeImportPickerAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, claudeImportPickerModule)
		return liveFrontendModule("claude-import-picker", body, err)
	}
	name, data := claudeImportPickerOnce()
	return name, data, nil
}
