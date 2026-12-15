package wsdashboard

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The protocol's initial resumed marker is the boundary for negative assertions:
// every initial region (including the side rail) must precede it.
func rowStreamUntil(t *testing.T, events <-chan sseEvent, done func(sseEvent) bool) []sseEvent {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
	defer timer.Stop()
	var got []sseEvent
	for {
		select {
		case e, open := <-events:
			if !open {
				t.Fatalf("stream closed before boundary: %+v", got)
			}
			got = append(got, e)
			if done(e) {
				return got
			}
		case <-timer.C:
			t.Fatalf("stream boundary not reached: %+v", got)
		}
	}
}

func rowStreamFull(t *testing.T, e sseEvent) regionEvent {
	t.Helper()
	var full regionEvent
	if err := json.Unmarshal([]byte(e.data), &full); err != nil {
		t.Fatal(err)
	}
	return full
}

func rowStreamResume(t *testing.T, events <-chan sseEvent, want []string, fullNames []string) {
	t.Helper()
	all := rowStreamUntil(t, events, func(e sseEvent) bool { return e.name == "resumed" })
	var names []string
	for _, e := range all {
		if e.name == "region" {
			names = append(names, rowStreamFull(t, e).Name)
		}
	}
	var resumed struct {
		Regions []string `json:"regions"`
	}
	last := all[len(all)-1]
	if json.Unmarshal([]byte(last.data), &resumed) != nil || !reflect.DeepEqual(resumed.Regions, want) || !reflect.DeepEqual(names, fullNames) {
		t.Fatalf("resume=%s full=%v want=%v full=%v", last.data, names, want, fullNames)
	}
}

func rowStreamDelta(t *testing.T, events <-chan sseEvent, region, event string) sseEvent {
	t.Helper()
	all := rowStreamUntil(t, events, func(e sseEvent) bool {
		if e.name == "resumed" {
			t.Fatal("duplicate or unsolicited resumed event after initial pass")
		}
		if e.name == "region" && rowStreamFull(t, e).Name == region {
			t.Fatalf("expected %s delta, got full region", region)
		}
		return e.name == event
	})
	return all[len(all)-1]
}

func TestRowResumeStreams(t *testing.T) {
	f, snap := treeRowsFixture(t)
	panelRowsPublish(t, f, "initial", "initial")
	path := "/s/livesession/events?regions=tree,entries,panels,rail&railrows=1&treerows=1&entryrows=1&panelrows=1&rowdelta=2"
	initial := openSSE(t, f.base+path+"&rowresume=unknown")
	all := rowStreamUntil(t, initial, func(e sseEvent) bool { return e.name == "resumed" })
	if all[len(all)-1].data != `{"regions":[]}` {
		t.Fatal("unknown names must produce an empty acknowledgement")
	}
	var held []string
	var fullNames []string
	for _, e := range all {
		if e.name == "region" {
			full := rowStreamFull(t, e)
			held = append(held, full.Name+"."+full.Hash)
			fullNames = append(fullNames, full.Name)
		}
	}
	want := []string{regionTree, regionEntries, regionPanels, regionRail}
	wantInitial := append(append([]string(nil), want...), railHistorySeqRegion)
	if !reflect.DeepEqual(fullNames, wantInitial) {
		t.Fatalf("initial region order=%v", fullNames)
	}
	hashes := "&h=" + url.QueryEscape(strings.Join(held, ","))
	resume := "&rowresume=rail,tree,entries,panels,unknown,tree"
	sse := openSSE(t, f.base+path+hashes+resume)
	ws := openWS(t, f.base, path+hashes+resume, f.base, true).events
	rowStreamResume(t, sse, want, nil)
	rowStreamResume(t, ws, want, nil)

	mismatch := append([]string(nil), held...)
	mismatch[0] = "tree.mismatched"
	bad := openSSE(t, f.base+path+"&h="+url.QueryEscape(strings.Join(mismatch, ","))+resume)
	rowStreamResume(t, bad, []string{regionEntries, regionPanels, regionRail}, []string{regionTree})
	noOptIn := openSSE(t, f.base+strings.Replace(path, "&treerows=1", "", 1)+hashes+resume)
	rowStreamResume(t, noOptIn, []string{regionEntries, regionPanels, regionRail}, nil)
	empty := openSSE(t, f.base+path+hashes+"&rowresume=")
	rowStreamResume(t, empty, []string{}, want)

	legacy := openSSE(t, f.base+path+hashes)
	legacyInitial := rowStreamUntil(t, legacy, func(e sseEvent) bool {
		if e.name == "resumed" {
			t.Fatal("legacy connection received resumed")
		}
		return e.name == "region" && rowStreamFull(t, e).Name == regionRail
	})
	names := []string{}
	for _, e := range legacyInitial {
		if e.name == "region" {
			names = append(names, rowStreamFull(t, e).Name)
		}
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("matching h without rowresume must force first full: %v", names)
	}
	check := func(region, event string) {
		t.Helper()
		a, b := rowStreamDelta(t, sse, region, event), rowStreamDelta(t, ws, region, event)
		if a != b {
			t.Fatalf("SSE/WS delta parity: %s", event)
		}
	}
	if err := f.d.setSessionLabel("livesession", "resumed row"); err != nil {
		t.Fatal(err)
	}
	f.d.index.Refresh()
	check(regionRail, "rail-rows")
	entryRowsSetBodies(t, f, map[string]string{"hist-1.json": "updated after resume"})
	check(regionEntries, "entry-rows")
	snap.Agents[1].Caption = "changed after resume"
	f.d.snapshots.SetLive(f.dir, "livesession", snap)
	f.d.broker.wake(liveDep("livesession"))
	check(regionTree, "tree-rows")
	panelRowsPublish(t, f, "updated", "initial")
	check(regionPanels, "panel-rows")
	// This stream never requested rowresume, including on reconnect.
	rowStreamDelta(t, legacy, regionRail, "rail-rows")
}

func TestRowResumeNilAndFailedBaseline(t *testing.T) {
	d := &Daemon{stats: &streamStats{}}
	for _, tc := range []struct {
		name, raw string
		split     func(string) *keyedRows
	}{
		{regionRail, `<div class="rs" data-rid="a">before</div>`, splitRailRows},
		{regionTree, treeTestRow("a", "before", ""), splitTreeRows},
		{regionEntries, `<div class="centries"><div data-entry="a">before</div></div>`, splitEntryRows},
		{regionPanels, `<details class="panel" id="p-todo"><summary>Tasks</summary>before</details>`, splitPanelRows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, nilBaseline := range []bool{false, true} {
				rows := tc.split(tc.raw)
				if nilBaseline {
					rows = nil
				}
				resumed := []string{}
				state := &keyedRowState{name: tc.name, resume: true, resumed: &resumed}
				sink := &railRowsSink{fail: true}
				first := newRegion(tc.raw)
				held := map[string]string{tc.name: first.Hash}
				sent, ok := d.sendRegions(sink, regionSet{tc.name: first}, held, nil, nil, []rowRegion{{state: state, next: rows}})
				if sent || !ok || !state.initialized || state.previous != rows || !reflect.DeepEqual(resumed, []string{tc.name}) || len(sink.events) != 0 {
					t.Fatal("matching resume wrote a full or lost baseline")
				}
				raw := strings.Replace(tc.raw, "before", "after", 1)
				next := tc.split(raw)
				if _, ok := d.sendRegions(sink, regionSet{tc.name: newRegion(raw)}, held, nil, nil, []rowRegion{{state: state, next: next}}); ok || state.previous != rows || held[tc.name] != first.Hash {
					t.Fatal("failed write advanced resumed baseline")
				}
				sink.fail = false
				if _, ok := d.sendRegions(sink, regionSet{tc.name: newRegion(raw)}, held, nil, nil, []rowRegion{{state: state, next: next}}); !ok {
					t.Fatal("retry failed")
				}
				if (sink.events[0].name == "region") != nilBaseline || len(resumed) != 1 {
					t.Fatal("nil resume must recover full; valid resume must send delta once")
				}
			}
		})
	}
}
