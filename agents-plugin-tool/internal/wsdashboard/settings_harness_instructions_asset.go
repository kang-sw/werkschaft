package wsdashboard

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// The Settings > Prompts harness instruction card, imported on demand.
const settingsHarnessInstructionsModule = "settings-harness-instructions.mjs"

var settingsHarnessInstructionsOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, settingsHarnessInstructionsModule)
	return hashFrontendModule("settings-harness-instructions", body, err)
})

func settingsHarnessInstructionsAsset() (string, []byte) {
	name, data, _ := settingsHarnessInstructionsAssetFor(wsdevassets.Current())
	return name, data
}

func settingsHarnessInstructionsAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, settingsHarnessInstructionsModule)
		return liveFrontendModule("settings-harness-instructions", body, err)
	}
	name, data := settingsHarnessInstructionsOnce()
	return name, data, nil
}
