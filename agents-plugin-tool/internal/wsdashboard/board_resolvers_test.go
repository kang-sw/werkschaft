package wsdashboard

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"reflect"
	"strings"
	"testing"
)

// Both historical system authority and wrefs must survive past the projection
// tail in replies, effect logs, panel previews, chips, and entry cache keys.
func TestProjectedConversationResolversMatchFullHistory(t *testing.T) {
	state := dashboardWrefState()
	old := wswhiteboard.Entry{ID: "e9", Kind: wswhiteboard.EntrySystem, ItemID: 42, Text: "Item {{42}} added [policy]: old <ws:wref e=\"8\"/>"}
	state.Topics[0].Entries = append(state.Topics[0].Entries, old)
	for i := 10; i < 150; i++ {
		state.Topics[0].Entries = append(state.Topics[0].Entries, wswhiteboard.Entry{ID: fmt.Sprintf("e%d", i), Kind: wswhiteboard.EntrySystem, Text: "later", Seq: i})
	}
	state.EntrySeq = 149
	p := wswhiteboard.ProjectState(*state, wswhiteboard.DisplayTail)
	full := dashboardWrefPage(state)
	full.SystemEntries = SystemEntryMap{"e9": old}
	projected := PageContent{BoardTargets: ProjectedBoardNavigation(p), SystemEntries: ProjectedSystemEntries(p), References: p.ReferenceLookup(wswhiteboard.ViewInput{}), ResolveReferences: p.ReferencesFor}
	effect := wswhiteboard.Effect{Kind: "log", Topic: "plan", EntryID: "e9", Field: "text", After: old.Text}
	e := effectPresentation(t, effect)
	oracle, got := ConversationView{Entries: []ConvEntry{e}}, ConversationView{Entries: []ConvEntry{e}}
	attributeBoardNavigation(&oracle, full.BoardTargets, full)
	attributeBoardNavigation(&got, projected.BoardTargets, projected)
	if a, b := renderNamed(t, "whiteboardentry", oracle.Entries[0]), renderNamed(t, "whiteboardentry", got.Entries[0]); a != b || !strings.Contains(b, `data-wb-nav="item-42"`) {
		t.Fatalf("effect output differs:\n%s\n%s", a, b)
	}
	if a, b := boardNavigationKey(oracle.Entries[0]), boardNavigationKey(got.Entries[0]); a != b {
		t.Fatal("entry cache key differs")
	}
	ring := []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingReply, Text: dashboardWrefs})}
	if a, b := presentationHTML(t, ring, full, newEntryCache()), presentationHTML(t, ring, projected, newEntryCache()); a != b {
		t.Fatal("historical reply references differ")
	}
	a := pageReplyMarkdown("", "fixture", full)
	b := pageReplyMarkdown("", "fixture", projected)
	if !reflect.DeepEqual(a.streaming(dashboardWrefs, ""), b.streaming(dashboardWrefs, "")) {
		t.Fatal("streaming reply references differ")
	}
	// Missing identities never gain system provenance.
	if _, ok := projected.SystemEntries.Lookup("e8"); ok {
		t.Fatal("panel gained system provenance")
	}
	if _, ok := projected.SystemEntries.Lookup("e99999"); ok {
		t.Fatal("missing system entry resolved")
	}
	if target := projected.BoardTargets.Resolve("e99999"); target != "" {
		t.Fatal("missing destination resolved")
	}
}
