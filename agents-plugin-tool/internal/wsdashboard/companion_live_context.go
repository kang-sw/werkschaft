package wsdashboard

import (
	"path"
	"sort"
	"strings"
)

// The Brain's live context: the user's top-level sessions (roster) and what
// the dashboard shows (focus). Everything here is a projection of state the
// daemon already holds in memory — the index's sessions and the bridge's tab
// heartbeats — so building it reads no file, spawns nothing, and the change
// hooks that announce it fire from in-memory transitions only.

// CompanionRosterRow is one top-level user session in the Brain's roster.
type CompanionRosterRow struct {
	ReplyID  string
	Label    string
	Project  string
	Status   string // active | asleep | stopped
	HasBoard bool
	OpenAsks int
}

// CompanionFocus is what the user's most recently focused visible dashboard
// tab shows. View is "" when no tab is connected.
type CompanionFocus struct {
	View    string
	ReplyID string
	Label   string
	Project string
}

// CompanionMemoPreview is one compact single-line global memo summary in the
// Brain's live context snapshot.
type CompanionMemoPreview struct {
	ID   string
	Text string
}

// CompanionLiveSnapshot is the Brain's live context at one instant. Roster is
// sorted by ReplyID.
type CompanionLiveSnapshot struct {
	Roster    []CompanionRosterRow
	Focus     CompanionFocus
	MemoCount int
	Memos     []CompanionMemoPreview
}

// SetCompanionLiveChanged installs the hook called, without blocking and with
// no lock held, when the roster or focus may have changed: an index change of
// any session, or a tab's navigation, focus, or visibility change. The hook
// must only schedule work (the runner debounces it); nil removes it.
func (d *Daemon) SetCompanionLiveChanged(fn func()) {
	if d == nil {
		return
	}
	if fn == nil {
		d.daemonBridge.liveHook.Store(nil)
		return
	}
	d.daemonBridge.liveHook.Store(&fn)
}

func (b *daemonBridge) notifyLive() {
	if fn := b.liveHook.Load(); fn != nil {
		(*fn)()
	}
}

// companionRosterCandidate is the top-level user session predicate: a listed,
// non-agent, parentless registration. Every companion session registers
// unlisted, so the Brain never lists itself.
func companionRosterCandidate(reg Registration) bool {
	return !reg.Unlisted && !reg.Agent && reg.ParentReplyID == ""
}

// companionRosterStatus projects a lifecycle onto the roster; "" drops the
// session (archived, or ended and awaiting deletion).
func companionRosterStatus(s Session) string {
	if s.Hidden {
		return ""
	}
	switch s.Lifecycle {
	case SessionActiveOn:
		return "active"
	case SessionAsleep:
		return "asleep"
	case SessionStopped:
		return "stopped"
	}
	return ""
}

// openAskCount counts a session's unheld open policy/check asks from its
// in-memory space-separated id set, falling back to the (hold-excluding)
// policy count.
func openAskCount(s Session) int {
	if n := len(strings.Fields(s.OpenUnheldAskIDs)); n > 0 {
		return n
	}
	return max(s.CountPolicy, 0)
}

// CompanionLiveSnapshot builds the Brain's live context from memory.
func (d *Daemon) CompanionLiveSnapshot() CompanionLiveSnapshot {
	var out CompanionLiveSnapshot
	if d == nil {
		return out
	}
	if d.index != nil {
		for _, s := range d.index.Sessions() {
			if d.isMiniSession(s.ReplyID) || !companionRosterCandidate(s.Registration) {
				continue
			}
			if d.cardBound != nil && d.cardBound(s.ReplyID) {
				continue
			}
			status := companionRosterStatus(s)
			if status == "" {
				continue
			}
			out.Roster = append(out.Roster, CompanionRosterRow{
				ReplyID:  s.ReplyID,
				Label:    s.Label,
				Project:  normalizeWorkspace(s.Project),
				Status:   status,
				HasBoard: s.HasBoard,
				OpenAsks: openAskCount(s),
			})
		}
	}
	sort.Slice(out.Roster, func(i, j int) bool { return out.Roster[i].ReplyID < out.Roster[j].ReplyID })
	out.Focus = d.companionFocus()
	memos := d.GlobalMemos()
	out.MemoCount = len(memos)
	if len(memos) > 0 {
		const maxLiveMemos = 10
		const maxPreviewRunes = 120
		limit := min(len(memos), maxLiveMemos)
		out.Memos = make([]CompanionMemoPreview, 0, limit)
		for _, m := range memos[:limit] {
			out.Memos = append(out.Memos, CompanionMemoPreview{
				ID:   m.ID,
				Text: compactCompanionMemoPreview(m.Text, maxPreviewRunes),
			})
		}
	}
	return out
}

func compactCompanionMemoPreview(text string, maxRunes int) string {
	text = strings.Join(strings.Fields(text), " ")
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

// companionFocus reads the top-ranked tab (visible first, most recently
// focused) and resolves its session's label and project from the index. A
// companion (unlisted) session in focus is reported by view only.
func (d *Daemon) companionFocus() CompanionFocus {
	tabs := d.daemonTabsSnapshot()
	if len(tabs) == 0 || !tabs[0].Visible {
		return CompanionFocus{}
	}
	t := tabs[0]
	f := CompanionFocus{View: daemonTabView(t.ActiveRoute)}
	if t.ActiveReplyID == "" || d.index == nil {
		return f
	}
	if s, ok := d.index.PeekSession(t.ActiveReplyID); ok && !s.Unlisted && !d.isMiniSession(s.ReplyID) {
		f.ReplyID, f.Label, f.Project = s.ReplyID, s.Label, normalizeWorkspace(s.Project)
	}
	return f
}

// convFocusedReplyID is the session the top-ranked visible tab shows, "" when
// none.
func (d *Daemon) convFocusedReplyID() string {
	tabs := d.daemonTabsSnapshot()
	if len(tabs) == 0 || !tabs[0].Visible {
		return ""
	}
	return tabs[0].ActiveReplyID
}

// tabProject resolves a tab's shown session to its project from the index;
// "" for none or a companion (unlisted) session.
func (d *Daemon) tabProject(replyID string) string {
	if replyID == "" || d.index == nil {
		return ""
	}
	if s, ok := d.index.PeekSession(replyID); ok && !s.Unlisted && !d.isMiniSession(s.ReplyID) {
		return normalizeWorkspace(s.Project)
	}
	return ""
}

// daemonTabView names the page a dashboard route shows: home, session,
// settings, or the route's first path segment (bounded) for any other page.
func daemonTabView(route string) string {
	route = strings.TrimSpace(route)
	if route == "" {
		return ""
	}
	if i := strings.IndexAny(route, "?#"); i >= 0 {
		route = route[:i]
	}
	route = path.Clean("/" + strings.TrimLeft(route, "/"))
	if route == "/" {
		return "home"
	}
	seg, _, _ := strings.Cut(strings.TrimPrefix(route, "/"), "/")
	switch seg {
	case "s":
		return "session"
	case "settings":
		return "settings"
	}
	var b strings.Builder
	for _, r := range seg {
		if b.Len() >= 32 {
			break
		}
		if r == '-' || r == '_' || r == '.' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "other"
	}
	return b.String()
}

// convSessionLiveFlags fills conv.sessions rows' in-memory live flags.
func (d *Daemon) convSessionLiveFlags(items []ConvSessionItem) {
	if d == nil || len(items) == 0 {
		return
	}
	focused := d.convFocusedReplyID()
	for i := range items {
		items[i].Focused = focused != "" && items[i].SessionID == focused
		if d.index == nil {
			continue
		}
		if s, ok := d.index.PeekSession(items[i].SessionID); ok {
			items[i].HasBoard = s.HasBoard
			items[i].OpenAsks = openAskCount(s)
		}
	}
}
