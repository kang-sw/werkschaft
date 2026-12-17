package wsdashboard

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRailLabelHistoryGroups builds the rail through the pageview builders and
// renders its label source: active rows stay in the group .rsessions with
// their child ownership intact, while archived and ended folder members remain
// separate .rended sources whose .drren[data-label] carries the slash labels
// retention reads. Children stay parent-nested in .rkids[data-parent].
func TestRailLabelHistoryGroups(t *testing.T) {
	now := time.Now()
	root := filepath.Join(t.TempDir(), "labels")
	liveParent := railSession("labelparent", root, now.Add(-2*time.Hour), time.Time{})
	liveParent.Label = "Shared/Parent"
	liveChild := railSession("labelchild", root, now.Add(-time.Hour), time.Time{})
	liveChild.Label = "Shared/Child"
	archived := Session{
		Registration: Registration{
			ReplyID:        "labelarch",
			Project:        root,
			Harness:        "claude",
			Hosted:         true,
			RegisteredAt:   stampFor(now.Add(-3 * time.Hour)),
			HeartbeatAt:    stampFor(now),
			HostStopped:    true,
			HostExitReason: "stop",
			HostStoppedAt:  stampFor(now.Add(-2 * time.Hour)),
		},
		Hidden: true,
		Label:  "Shared/Archived",
	}
	ended := railSession("labelended", root, now.Add(-4*time.Hour), now.Add(-time.Hour))
	ended.Label = "Shared/Ended"
	view := buildRailView([]railInput{
		{Session: liveParent},
		{Session: liveChild},
		{Session: archived, CanRevive: true},
		{Session: ended},
	}, nil, nil, now)
	layout := &railLayoutDoc{SchemaVersion: railLayoutSchemaVersion, Workspaces: map[string]*railLayoutWS{
		root: {Children: map[string][]string{"labelparent": {"labelchild"}}},
	}}
	orderRailView(&view, layout, railFactsOf(view))
	splitRailArchived(&view)
	if len(view.Workspaces) != 1 {
		t.Fatalf("workspaces = %d, want 1", len(view.Workspaces))
	}
	ws := view.Workspaces[0]
	if got := strings.Join(railIDs(ws.Sessions), " "); got != "labelparent" {
		t.Fatalf("active rows = %q, want labelparent", got)
	}
	if got := strings.Join(railIDs(ws.Archived), " "); got != "labelarch" {
		t.Fatalf("archived rows = %q, want labelarch", got)
	}
	if got := strings.Join(railIDs(ws.Ended), " "); got != "labelended" {
		t.Fatalf("ended rows = %q, want labelended", got)
	}
	parent := ws.Sessions[0]
	if len(parent.Children) != 1 {
		t.Fatalf("parent children = %+v, want labelchild", parent.Children)
	}
	child := parent.Children[0]
	if child.ReplyID != "labelchild" || !child.Child || !child.StarHidden {
		t.Fatalf("child ownership lost: %+v", child)
	}
	if arch := ws.Archived[0]; !arch.Archived || arch.Live || arch.Lifecycle != SessionArchived {
		t.Fatalf("archived classification = %+v", arch)
	}
	if end := ws.Ended[0]; end.Archived || end.InSessionList() || end.Lifecycle != SessionPendingDeletion {
		t.Fatalf("ended classification = %+v", end)
	}

	region, err := renderRailRegion(view, "en")
	if err != nil {
		t.Fatal(err)
	}
	html := string(region.HTML)
	archMarker := `<div class="rended" data-k="arch"><div class="rsessions">`
	delMarker := `<div class="rended" data-k="del"><div class="rsessions">`
	archStart := strings.Index(html, archMarker)
	delStart := strings.Index(html, delMarker)
	if archStart < 0 || delStart < 0 || archStart >= delStart {
		t.Fatalf("rendered rail lacks separate archived and ended groups:\n%s", html)
	}
	active, archivedHTML, endedHTML := html[:archStart], html[archStart:delStart], html[delStart:]

	rowHTML := func(chunk, id string) string {
		t.Helper()
		marker := `data-rid="` + id + `"`
		i := strings.Index(chunk, marker)
		if i < 0 {
			t.Fatalf("rendered chunk lacks row %s:\n%s", id, chunk)
		}
		end := len(chunk)
		if j := strings.Index(chunk[i+len(marker):], `data-rid="`); j >= 0 {
			end = i + len(marker) + j
		}
		return chunk[i:end]
	}
	checkLabel := func(chunk, id, label string) string {
		t.Helper()
		row := rowHTML(chunk, id)
		if !strings.Contains(row, `class="drren" data-label="`+label+`"`) {
			t.Errorf("row %s lacks rendered label source %q:\n%s", id, label, row)
		}
		return row
	}
	checkLabel(active, "labelparent", "Shared/Parent")
	checkLabel(active, "labelchild", "Shared/Child")
	checkLabel(archivedHTML, "labelarch", "Shared/Archived")
	checkLabel(endedHTML, "labelended", "Shared/Ended")
	if strings.Contains(active, `data-rid="labelarch"`) || strings.Contains(active, `data-rid="labelended"`) {
		t.Error("archived or ended row leaked into the active group")
	}
	if strings.Contains(archivedHTML, `data-rid="labelended"`) || strings.Contains(endedHTML, `data-rid="labelarch"`) {
		t.Error("archived and ended rows share a group")
	}
	if n := strings.Count(html, `data-rid="labelchild"`); n != 1 {
		t.Fatalf("child row appears %d times, want once nested under its parent", n)
	}
	kids := `<div class="rkids" data-parent="labelparent">`
	parentAt := strings.Index(active, `data-rid="labelparent"`)
	kidsAt := strings.Index(active, kids)
	childAt := strings.Index(active, `data-rid="labelchild"`)
	if parentAt < 0 || kidsAt < parentAt || childAt < kidsAt {
		t.Fatalf("child is not nested in .rkids[data-parent=labelparent]: parent=%d kids=%d child=%d", parentAt, kidsAt, childAt)
	}
}
