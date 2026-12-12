package wsdashboard

import (
	"html"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

// instructionStatusAgents is a minimal AgentHost that reports per-session
// instruction status the way the resident runner does: from memory, with no
// record write when a global Settings edit changes the effective text.
type instructionStatusAgents struct {
	mu     sync.Mutex
	status map[string]InstructionStatus
}

var _ AgentInstructionHost = (*instructionStatusAgents)(nil)

func newInstructionStatusAgents() *instructionStatusAgents {
	return &instructionStatusAgents{status: map[string]InstructionStatus{}}
}

func (a *instructionStatusAgents) Handler() http.Handler      { return http.NotFoundHandler() }
func (a *instructionStatusAgents) Start(func(string, string)) {}
func (a *instructionStatusAgents) InboxChanged(string)        {}
func (a *instructionStatusAgents) Close()                     {}

func (a *instructionStatusAgents) InstructionStatus(replyID string) InstructionStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status[replyID]
}

func (a *instructionStatusAgents) set(replyID string, status InstructionStatus) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status[replyID] = status
}

// The chip carries its localized caption (the accessible text) and an
// aria-hidden level glyph that only the short header strip shows.
var instructionChipPattern = regexp.MustCompile(`<span class="chip instr-chip" data-instruction-status="([^"]*)" title="([^"]*)"><span class="instr-tx">([^<]*)</span><span class="instr-gl" aria-hidden="true">([^<]*)</span></span>`)

type instructionChip struct{ status, title, label, glyph string }

// instructionChips returns every instruction chip in markup, unescaped.
func instructionChips(markup string) []instructionChip {
	var chips []instructionChip
	for _, m := range instructionChipPattern.FindAllStringSubmatch(markup, -1) {
		chips = append(chips, instructionChip{html.UnescapeString(m[1]), html.UnescapeString(m[2]), html.UnescapeString(m[3]), html.UnescapeString(m[4])})
	}
	return chips
}

// instructionGlyphs names each status's level on the short strip: H for the
// harness level, M for the model level, both, a check, or a question mark.
var instructionGlyphs = map[InstructionStatus]string{
	InstructionsCurrent: "✓", InstructionsUnknown: "?", InstructionsPendingHarness: "H",
	InstructionsPendingModel: "M", InstructionsPendingBoth: "H+M",
}

// instructionStatuses lists every rendered status with its label and title
// keys; the empty status renders nothing.
var instructionStatuses = []struct {
	status     InstructionStatus
	label, tip string
}{
	{InstructionsCurrent, "head.instructions.current", "head.instructions.current.title"},
	{InstructionsUnknown, "head.instructions.unknown", "head.instructions.unknown.title"},
	{InstructionsPendingHarness, "head.instructions.pending_harness", "head.instructions.pending_harness.title"},
	{InstructionsPendingModel, "head.instructions.pending_model", "head.instructions.pending_model.title"},
	{InstructionsPendingBoth, "head.instructions.pending_both", "head.instructions.pending_both.title"},
}

func assertInstructionChip(t *testing.T, label, markup string, status InstructionStatus, labelKey, tipKey string) {
	t.Helper()
	chips := instructionChips(markup)
	if status == "" {
		if len(chips) != 0 || strings.Contains(markup, `class="chip instr-chip`) {
			t.Fatalf("%s: empty status rendered an instruction chip: %+v", label, chips)
		}
		return
	}
	if len(chips) != 1 {
		t.Fatalf("%s: want one instruction chip, got %+v", label, chips)
	}
	got := chips[0]
	want := instructionChip{string(status), wsi18n.T("en", tipKey), wsi18n.T("en", labelKey), instructionGlyphs[status]}
	if got != want {
		t.Fatalf("%s: chip %+v, want %+v", label, got, want)
	}
	if want.label == labelKey || want.title == tipKey {
		t.Fatalf("%s: untranslated chip key %q/%q", label, labelKey, tipKey)
	}
	// The chip belongs to the header's chip strip, the only group the short
	// strip (.top.tch) keeps for it.
	_, chipsOnward, ok := strings.Cut(markup, `<span class="tph tph-chips">`)
	if !ok || !strings.Contains(chipsOnward, `data-instruction-status="`+string(status)+`"`) {
		t.Fatalf("%s: instruction chip is outside .tph-chips", label)
	}
}

// TestInstructionChipTemplateStatuses renders the production r-head template
// for leads and children in every status, including the fallback that reads
// an unrecognized value as unknown rather than current.
func TestInstructionChipTemplateStatuses(t *testing.T) {
	for _, child := range []bool{false, true} {
		role := "lead"
		if child {
			role = "child"
		}
		view := SessionView{ReplyID: "instrsession", IsChild: child}
		if child {
			view.Parent = &ParentView{ReplyID: "instrparent", Name: "instrparent", Linked: true}
		}
		assertInstructionChip(t, role+" empty", renderDashboardTemplate(t, "r-head", view), "", "", "")
		for _, tc := range instructionStatuses {
			view.InstructionStatus = tc.status
			assertInstructionChip(t, role+" "+string(tc.status), renderDashboardTemplate(t, "r-head", view), tc.status, tc.label, tc.tip)
		}
		view.InstructionStatus = "future_status"
		chips := instructionChips(renderDashboardTemplate(t, "r-head", view))
		if len(chips) != 1 || chips[0].label != wsi18n.T("en", "head.instructions.unknown") || chips[0].title != wsi18n.T("en", "head.instructions.unknown.title") || chips[0].glyph != "?" {
			t.Fatalf("%s unrecognized status must read as unknown: %+v", role, chips)
		}
	}
}

// startInstructionChipFixture serves the page fixture's lead plus a child of
// it, with an instruction host the test drives.
func startInstructionChipFixture(t *testing.T) (*pageFixture, *instructionStatusAgents) {
	t.Helper()
	host := newInstructionStatusAgents()
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Agents = host
		reg := register(t, o.Dir, "childsession", t.TempDir(), time.Now())
		reg.ParentReplyID = "livesession"
		if err := WriteRegistration(o.Dir, reg); err != nil {
			t.Fatal(err)
		}
		o.Sessions.(*pageFake).setPage("childsession", PageContent{})
	})
	waitFor(t, "the child session in the index", func() bool {
		_, ok := f.d.Index().Session("childsession")
		return ok
	})
	return f, host
}

// TestInstructionChipSessionPages renders real session pages for a lead and
// its child through the daemon for every status the host reports.
func TestInstructionChipSessionPages(t *testing.T) {
	f, host := startInstructionChipFixture(t)
	for _, id := range []string{"livesession", "childsession"} {
		statuses := append([]struct {
			status     InstructionStatus
			label, tip string
		}{{status: ""}}, instructionStatuses...)
		for _, tc := range statuses {
			host.set(id, tc.status)
			code, page := get(t, f.base+"/s/"+id)
			if code != http.StatusOK {
				t.Fatalf("%s page: %d", id, code)
			}
			head, _, _ := strings.Cut(page, `id="rail"`)
			if child := strings.Contains(head, `class="tph tph-parent`); child != (id == "childsession") {
				t.Fatalf("%s: parent pill present=%v", id, child)
			}
			assertInstructionChip(t, id+" "+string(tc.status), page, tc.status, tc.label, tc.tip)
		}
	}
}

// TestInstructionStatusMovesSessionStamp proves a global edit refreshes an
// idle session: the refresh stamp follows the host's status while the
// session's registration (its record revision) stays byte-identical, an
// unchanged status reuses the shared render, and a changed one re-renders the
// head with the new chip. A private page cache with a fake clock steps past
// pageStampInterval instead of waiting it out.
func TestInstructionStatusMovesSessionStamp(t *testing.T) {
	f, host := startInstructionChipFixture(t)
	// Instruction status is the only changing stamp input in this test.
	// A first stamp can start an asynchronous tier load for the child's
	// separate project; its publication would otherwise change the revision
	// between the current-status baseline and the return to current. Fence
	// new loads and join any existing loaders before measuring either role.
	f.d.hudTiers.close()
	f.d.tierBadges.close()
	stampTime := time.Now()
	for _, id := range []string{"livesession", "childsession"} {
		host.set(id, InstructionsCurrent)
		regPath := RegistrationPath(f.dir, id)
		before, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}
		stats := &streamStats{}
		cache := newPageCache(f.d.broker, stats)
		now := time.Now()
		cache.now = func() time.Time { return now }
		cache.wait = func(delay time.Duration) { now = now.Add(delay) }
		src := f.d.sessionPageSource(id, "en", "")
		reader := f.d.pagesIn("en")
		// Keep registration, snapshot and contact liveness fixed while the
		// independent cache clock advances through refresh intervals. Use
		// the real sessionStamp for both direct and page-cache checks.
		reader.now = func() time.Time { return stampTime }
		src.stamp = func(in refreshInputs) (string, bool) { return reader.sessionStamp(id, in) }
		page := cache.acquire(src.key)
		first, _ := cache.get(page, src, true)
		assertInstructionChip(t, id+" first render", string(first.regions[regionHead].content()), InstructionsCurrent, instructionLabelKey(InstructionsCurrent), instructionLabelKey(InstructionsCurrent)+".title")
		current, ok := reader.sessionStamp(id, first.inputs)
		if !ok {
			t.Fatalf("%s: stamp unavailable", id)
		}
		if again, _ := reader.sessionStamp(id, first.inputs); again != current {
			t.Fatalf("%s: unchanged status moved the stamp", id)
		}
		// Establish the checked stamp, then prove an unchanged status skips.
		now = now.Add(pageStampInterval + time.Millisecond)
		cache.get(page, src, true)
		now = now.Add(pageStampInterval + time.Millisecond)
		skips := stats.RefreshSkips.Load()
		cache.get(page, src, true)
		if stats.RefreshSkips.Load() != skips+1 {
			t.Fatalf("%s: unchanged status re-rendered the page", id)
		}
		seen := map[string]InstructionStatus{current: InstructionsCurrent}
		for _, status := range []InstructionStatus{InstructionsPendingHarness, InstructionsPendingModel, InstructionsPendingBoth, InstructionsUnknown, InstructionsCurrent} {
			host.set(id, status)
			stamp, ok := reader.sessionStamp(id, first.inputs)
			if !ok {
				t.Fatalf("%s %s: stamp unavailable", id, status)
			}
			if status == InstructionsCurrent {
				if stamp != current {
					t.Fatalf("%s: returning to current did not restore the stamp", id)
				}
			} else if prev, dup := seen[stamp]; dup {
				t.Fatalf("%s: %s shares a stamp with %s", id, status, prev)
			}
			seen[stamp] = status
			now = now.Add(pageStampInterval + time.Millisecond)
			skips := stats.RefreshSkips.Load()
			fresh, _ := cache.get(page, src, true)
			if stats.RefreshSkips.Load() != skips {
				t.Fatalf("%s %s: status change did not re-render the page", id, status)
			}
			assertInstructionChip(t, id+" refreshed "+string(status), string(fresh.regions[regionHead].content()), status, instructionLabelKey(status), instructionLabelKey(status)+".title")
		}
		cache.release(src.key, page)
		after, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(before) {
			t.Fatalf("%s: status changes rewrote the registration", id)
		}
	}
}

func instructionLabelKey(status InstructionStatus) string {
	return "head.instructions." + string(status)
}
