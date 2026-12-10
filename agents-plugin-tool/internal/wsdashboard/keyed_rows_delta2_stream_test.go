package wsdashboard

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestKeyedRowsDelta2Streams(t *testing.T) {
	f, snap := treeRowsFixture(t)
	for _, region := range []string{regionTree, regionEntries} {
		t.Run(region, func(t *testing.T) {
			flag, event := "treerows", "tree-rows"
			if region == regionEntries {
				flag, event = "entryrows", "entry-rows"
			}
			path := "/s/livesession/events?frame=1&regions=" + region + "&" + flag + "=1"
			modern := openSSE(t, f.base+path+"&rowdelta=2")
			legacy := openSSE(t, f.base+path+"&rowdelta=3")
			baseline := func(events <-chan sseEvent) regionEvent {
				all := rowStreamUntil(t, events, func(e sseEvent) bool { return e.name == "region" })
				return rowStreamFull(t, all[len(all)-1])
			}
			if a, b := baseline(modern), baseline(legacy); a != b {
				t.Fatal("cold initial regions differ")
			}
			if region == regionTree {
				snap.Agents = append(snap.Agents, wslive.Agent{ID: "added", Label: "added", ParentID: "parent", Status: wslive.StatusRunning})
				f.d.snapshots.SetLive(f.dir, "livesession", snap)
				f.d.broker.wake(liveDep("livesession"))
			} else {
				appendUsers(t, f, "livesession", 0, 1)
				f.d.broker.wake(ringDep("livesession"))
			}
			delta := rowStreamDelta(t, modern, region, event)
			var patch keyedRowsEvent
			if json.Unmarshal([]byte(delta.data), &patch) != nil || len(patch.Rows) == 0 {
				t.Fatal("membership delta has no changed rows")
			}
			full := baseline(legacy)
			if patch.Hash != full.Hash || reflect.DeepEqual(patch.Order, []string{}) {
				t.Fatal("membership delta differs from legacy render")
			}
			if region == regionTree && patch.Parents == nil {
				t.Fatal("tree membership delta omitted parents")
			}
			if region == regionEntries && (patch.Shell == nil || len(patch.Shell) != len(patch.Order)+1) {
				t.Fatal("entry membership delta omitted new shell")
			}
		})
	}
}
