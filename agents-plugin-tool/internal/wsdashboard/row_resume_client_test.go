//go:build browser

package wsdashboard

import (
	"os"
	"strconv"
	"testing"
)

func TestRowResumeClient(t *testing.T) {
	fixture, err := os.ReadFile("testdata/row-resume-client.cjs")
	if err != nil {
		t.Fatal(err)
	}
	setup, err := os.ReadFile("testdata/region-inputs.cjs")
	if err != nil {
		t.Fatal(err)
	}
	src := streamClientFuncs(t, "connect", "openStream", "connected", "prepareSwap", "swap", "applyRegions", "showRegions", "held",
		"treeRowKey", "treeSlots", "treeInputFull", "treeRowNode", "treeInputPatch", "mergeTreeRows",
		"panelRowKey", "panelInputFull", "panelRowNode", "panelInputPatch", "mergePanelRows",
		"entryInputFull", "entryRowNode", "entryInputPatch", "mergeEntriesRegion", "mergeEntries", "entryKeys", "convoWBIndex", "convoWBStore", "convoWBFlag", "convoWBJoined", "convoWBReconcile", "convoWBPut", "convoWBRemove", "entryFloor", "underFloor", "firstEntryEl", "gapped", "gappedKey", "lastEntryEl", "resetEntries",
		"keyedSame", "keyedInputPatch")
	queue := dashboardJSBlock(t, "\n  var pendingRegions =", "\n  var lastBootId =")
	for _, scenario := range []string{"resume", "hashes", "canonical", "old-server", "session-reset", "entries", "full-delta", "tree", "rail"} {
		t.Run(scenario, func(t *testing.T) {
			runNode(t, "row resume "+scenario, streamPageHarness(t)+string(setup)+src+queue+string(fixture)+"\nrunResumeCase("+strconv.Quote(scenario)+");")
		})
	}
}
