//go:build browser

package wsdashboard

import (
	"os"
	"strconv"
	"testing"
)

func TestStreamKeyedRegionSingleParse(t *testing.T) {
	fixture, err := os.ReadFile("testdata/region-inputs.cjs")
	if err != nil {
		t.Fatal(err)
	}
	src := streamClientFuncs(t, "connect", "openStream", "connected", "prepareSwap", "swap", "applyRegions", "showRegions", "tlHold",
		"treeRowKey", "treeSlots", "treeInputFull", "treeRowNode", "treeInputPatch", "treeInputHTML", "mergeTreeRows",
		"panelRowKey", "panelInputFull", "panelRowNode", "panelInputPatch", "panelInputHTML", "mergePanelRows",
		"entryInputFull", "entryRowNode", "entryInputPatch", "entryInputHTML", "mergeEntriesRegion",
		"keyedSame", "keyedInputPatch", "keyedInputHTML", "boardInputFull", "boardInputPatch", "boardNodes", "boardInputFragment", "topicKey", "topicSeen")
	queue := dashboardJSBlock(t, "\n  var pendingRegions =", "\n  var lastBootId =")
	for _, name := range []string{"tree", "entries", "panels", "board"} {
		t.Run(name, func(t *testing.T) {
			runNode(t, "single parse "+name, streamPageHarness(t)+string(fixture)+src+queue+"\nrunRegion("+strconv.Quote(name)+");")
			t.Log("full burst: 1 full parse, 0 serializations; full + delta: 1 full parse + 1 row parse, 0 reconnects; consumed cache remount verified")
		})
	}
	for _, name := range []string{"tree", "board"} {
		t.Run(name+"/hidden-read", func(t *testing.T) {
			runNode(t, "hidden single parse "+name, streamPageHarness(t)+string(fixture)+src+queue+"\nrunHiddenRegion("+strconv.Quote(name)+");")
			t.Log("hidden notification read + apply: 1 full parse; scratch clone remains separate from canonical/install nodes")
		})
		t.Run(name+"/hidden-read-reconnect", func(t *testing.T) {
			runNode(t, "hidden reconnect single parse "+name, streamPageHarness(t)+string(fixture)+src+queue+"\nrunHiddenRegion("+strconv.Quote(name)+", true);")
		})
	}
}
