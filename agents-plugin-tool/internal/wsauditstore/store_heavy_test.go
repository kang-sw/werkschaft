//go:build heavy

package wsauditstore

import "testing"

// Full-scale stress fixtures; the default lane runs each body at reduced
// scale as <Name>Small in store_test.go.

func TestCheckpointRetriesAndKeepsWatermarkPastEviction(t *testing.T) {
	testCheckpointRetriesAndKeepsWatermarkPastEviction(t, fullStress)
}

func TestStoreFileOpsPerAppendedEvent(t *testing.T) { testStoreFileOpsPerAppendedEvent(t, fullStress) }

func TestStoreLossCountSurvivesWrapAndRestart(t *testing.T) {
	testStoreLossCountSurvivesWrapAndRestart(t, fullStress)
}

func TestStoreLostSetFoldsIntoABoundedHeader(t *testing.T) {
	testStoreLostSetFoldsIntoABoundedHeader(t, fullStress)
}
