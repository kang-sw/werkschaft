package wsdashboard

import (
	"fmt"
	"net/http"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
)

// SessionMigrationNotice is the bounded, read-only migration state a rail row
// or session page renders. It is derived from SessionMigrationViews (RAM only).
type SessionMigrationNotice struct {
	JobID, SourceReplyID, ReplyID, Root, Label, Status string
	Mode                                               SessionMigrationMode
	Fallback                                           bool
	ForSource, Moved, Active                           bool
	StatusKey                                          string
	// Placeholder marks a framed migration-state page that stands in for a
	// destination session not indexed yet. Phase 3 TS switches the frame in
	// place when the indexed destination row appears.
	Placeholder bool
}

// migrationTerminalNoticeWindow bounds how long a terminal migration view may
// keep a failure/fallback notice, a Move-source completion notice, or an
// interim completed-before-index destination row. Zero timestamps are treated
// as fresh so in-memory and fixture views without a timestamp stay visible.
const migrationTerminalNoticeWindow = 5 * time.Minute

func (d *Daemon) sessionMigrationJobs() SessionMigrationJobs {
	if d == nil || d.sessionMigration == nil {
		return nil
	}
	jobs, _ := d.sessionMigration.(SessionMigrationJobs)
	return jobs
}

// sessionMigrationViews reads the runner's bounded RAM projection; render
// paths never touch the durable store or files.
func (d *Daemon) sessionMigrationViews() []SessionMigrationView {
	jobs := d.sessionMigrationJobs()
	if jobs == nil {
		return nil
	}
	return jobs.SessionMigrationViews()
}

// wakeSessionMigration invalidates the shared rail stream and advances the
// rail stamp generation. Session page streams are not woken for every recent
// migration view: the .Migration section is outside the refreshed regions and
// Phase 3 TS observes the rail event stream.
func (d *Daemon) wakeSessionMigration() {
	if d == nil {
		return
	}
	d.migrationGen.Add(1)
	if d.broker == nil {
		return
	}
	d.broker.wake(railListRepoKey)
}

func (d *Daemon) sessionIndexed(replyID string) bool {
	if d == nil || d.index == nil || replyID == "" {
		return false
	}
	_, ok := d.index.PeekSession(replyID)
	return ok
}

func migrationStatusActive(status string) bool {
	switch status {
	case MigrationPreparing, MigrationSummarizing, MigrationPublishing:
		return true
	}
	return false
}

func migrationStatusTerminal(status string) bool {
	switch status {
	case MigrationCompleted, MigrationFailed, MigrationCanceled:
		return true
	}
	return false
}

// migrationViewFresh reports whether a terminal view is still within the
// bounded notice window. Active and timestamp-less views are always fresh.
func migrationViewFresh(v SessionMigrationView, now time.Time) bool {
	if !migrationStatusTerminal(v.Status) || v.UpdatedAt <= 0 {
		return true
	}
	return now.Sub(time.UnixMilli(v.UpdatedAt)) <= migrationTerminalNoticeWindow
}

func migrationStatusLabelKey(status string, mode SessionMigrationMode, forSource bool) string {
	if forSource && mode == MigrationMove && status == MigrationCompleted {
		return "rail.mig.moved"
	}
	switch status {
	case MigrationPreparing:
		return "rail.mig.preparing"
	case MigrationSummarizing:
		return "rail.mig.summarizing"
	case MigrationPublishing:
		return "rail.mig.publishing"
	case MigrationCompleted:
		return "rail.mig.completed"
	case MigrationCanceled:
		return "rail.mig.canceled"
	case MigrationFailed:
		return "rail.mig.failed"
	}
	return "rail.mig.preparing"
}

func newMigrationNotice(v SessionMigrationView, forSource bool) SessionMigrationNotice {
	return SessionMigrationNotice{
		JobID: v.JobID, SourceReplyID: v.SourceReplyID, ReplyID: v.ReplyID,
		Root: v.Root, Label: v.Label, Status: v.Status, Mode: v.Mode,
		Fallback: v.Fallback, ForSource: forSource,
		Moved:     forSource && v.Mode == MigrationMove && v.Status == MigrationCompleted,
		Active:    migrationStatusActive(v.Status),
		StatusKey: migrationStatusLabelKey(v.Status, v.Mode, forSource),
	}
}

// migrationViewIndex is built once per rail/page pass so row projection is
// O(rows + views) rather than scanning every view for every row.
type migrationViewIndex struct {
	byDestination map[string]SessionMigrationView
	byMoveSource  map[string]SessionMigrationView
	bySource      map[string]SessionMigrationView
}

func indexMigrationViews(views []SessionMigrationView) migrationViewIndex {
	idx := migrationViewIndex{
		byDestination: make(map[string]SessionMigrationView, len(views)),
		byMoveSource:  make(map[string]SessionMigrationView, len(views)),
		bySource:      make(map[string]SessionMigrationView, len(views)),
	}
	for _, v := range views {
		if v.ReplyID != "" {
			if _, ok := idx.byDestination[v.ReplyID]; !ok {
				idx.byDestination[v.ReplyID] = v
			}
		}
		if v.SourceReplyID != "" {
			if v.Mode == MigrationMove {
				if _, ok := idx.byMoveSource[v.SourceReplyID]; !ok {
					idx.byMoveSource[v.SourceReplyID] = v
				}
			}
			if _, ok := idx.bySource[v.SourceReplyID]; !ok {
				idx.bySource[v.SourceReplyID] = v
			}
		}
	}
	return idx
}

func migrationViewForDestination(views []SessionMigrationView, replyID string) (SessionMigrationView, bool) {
	for _, v := range views {
		if v.ReplyID == replyID {
			return v, true
		}
	}
	return SessionMigrationView{}, false
}

func migrationViewForMoveSource(views []SessionMigrationView, replyID string) (SessionMigrationView, bool) {
	for _, v := range views {
		if v.SourceReplyID == replyID && v.Mode == MigrationMove {
			return v, true
		}
	}
	return SessionMigrationView{}, false
}

func migrationViewForSource(views []SessionMigrationView, replyID string) (SessionMigrationView, bool) {
	for _, v := range views {
		if v.SourceReplyID == replyID {
			return v, true
		}
	}
	return SessionMigrationView{}, false
}

// migrationNoticeForReply returns the notice a normal session page renders in
// place (an active Move source, a Move source that just retired, a preparing
// or bounded terminal destination). A Move source notice takes precedence
// over an earlier destination view for chained Move (previous destination is
// source).
func (d *Daemon) migrationNoticeForReply(replyID string) *SessionMigrationNotice {
	views := d.sessionMigrationViews()
	if len(views) == 0 {
		return nil
	}
	idx := indexMigrationViews(views)
	now := time.Now()
	if v, ok := idx.byMoveSource[replyID]; ok && migrationViewFresh(v, now) {
		n := newMigrationNotice(v, true)
		return &n
	}
	if v, ok := idx.byDestination[replyID]; ok && migrationViewFresh(v, now) {
		indexed := d.sessionIndexed(replyID)
		if v.Status == MigrationCompleted && indexed && !v.Fallback {
			return nil
		}
		n := newMigrationNotice(v, false)
		return &n
	}
	return nil
}

// migrationPageState reports whether replyID should be served as a migration
// state page instead of a normal session page or the finding poll.
func (d *Daemon) migrationPageState(replyID string) (SessionMigrationNotice, bool) {
	views := d.sessionMigrationViews()
	if len(views) == 0 {
		return SessionMigrationNotice{}, false
	}
	idx := indexMigrationViews(views)
	now := time.Now()
	indexed := d.sessionIndexed(replyID)
	if v, ok := idx.byMoveSource[replyID]; ok && migrationViewFresh(v, now) {
		if !indexed {
			return newMigrationNotice(v, true), true
		}
		return SessionMigrationNotice{}, false
	}
	if v, ok := idx.byDestination[replyID]; ok && migrationViewFresh(v, now) {
		switch v.Status {
		case MigrationCompleted:
			if !indexed {
				return newMigrationNotice(v, false), true
			}
			return SessionMigrationNotice{}, false
		case MigrationFailed, MigrationCanceled:
			if !indexed {
				return newMigrationNotice(v, false), true
			}
			return SessionMigrationNotice{}, false
		default:
			if !indexed {
				return newMigrationNotice(v, false), true
			}
			return SessionMigrationNotice{}, false
		}
	}
	return SessionMigrationNotice{}, false
}

func (d *Daemon) serveMigrationStatePage(w http.ResponseWriter, r *http.Request, replyID, lang string, notice SessionMigrationNotice) {
	_, pref := requestLang(r)
	view := SessionView{
		ReplyID: replyID, Label: notice.Label, Project: notice.Root, ProjectName: lastElem(notice.Root),
		Lifecycle: SessionActiveOn, Lang: lang, LangPref: pref, Theme: requestTheme(r), Migration: &notice,
	}
	// Unframed old URLs get the normal iframe shell; its frame is the
	// migration-state page below. No finding/session poll is involved.
	if !framedRequest(r) {
		frameURL := "/s/" + replyID + "?frame=1"
		if r.URL.Query().Get("copy") == "archive" {
			frameURL += "&copy=archive"
		}
		d.serveShell(w, r, &view, frameURL)
		return
	}
	notice.Placeholder = true
	view.Migration = &notice
	snap := wsdevassets.Current()
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	regions, _, err := renderSessionRegionsWithAssets(a, view, nil, nil)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: render migration %s: %v\n", replyID, err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	railView := d.railView(d.pagesIn(lang))
	rail, err := renderRailRegionWithAssets(a, railView, lang)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: render migration rail %s: %v\n", replyID, err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	rhseq, err := renderRailSeqRegionWithAssets(a, railView, lang)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: render migration rail seq %s: %v\n", replyID, err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	regions[regionRail] = rail
	regions[railHistorySeqRegion] = rhseq
	page := sessionPageData{resolvedAssets: a, SessionView: view, SysOpen: localViewer(r), Frame: true, regions: regions}
	page.Kind = frameKindFor(snap, page)
	html, err := renderSessionPageDataFor(snap, page)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: render migration page %s: %v\n", replyID, err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	admitShellFrame(w, sessionPageCSP(true))
	writeHTMLStatus(w, http.StatusOK, html)
}

// migrationReadinessJob adds active/terminal job identity to a preview answer
// when the bridge left those additive fields empty.
func migrationReadinessJob(views []SessionMigrationView, sourceID string, ready *SessionMigrationReadiness) {
	if ready.JobID != "" && ready.Status != "" {
		return
	}
	if v, ok := migrationViewForSource(views, sourceID); ok {
		if ready.JobID == "" {
			ready.JobID = v.JobID
		}
		if ready.Status == "" {
			ready.Status = v.Status
		}
	}
}

// currentRootAdmitted reports a live, admitted current root that Clone may
// preselect (repo admitted worktree or plain workspace).
func currentRootAdmitted(targets []migrationTarget, sourceRoot string) bool {
	if sourceRoot == "" {
		return false
	}
	for _, target := range targets {
		if !target.Repo {
			if target.Current && samePath(target.Workspace, sourceRoot) {
				return true
			}
			continue
		}
		if target.Worktrees == nil {
			continue
		}
		for _, wt := range *target.Worktrees {
			if wt.Current && samePath(wt.Path, sourceRoot) {
				return true
			}
		}
	}
	return false
}

// migrationStateText returns the localized status text for a view (used by
// tests and non-template callers). The literal calls keep every dynamic
// state key visible to the i18n key sweep.
func migrationStateText(lang string, v SessionMigrationView, forSource bool) string {
	switch migrationStatusLabelKey(v.Status, v.Mode, forSource) {
	case "rail.mig.preparing":
		return wsi18n.T(lang, "rail.mig.preparing")
	case "rail.mig.summarizing":
		return wsi18n.T(lang, "rail.mig.summarizing")
	case "rail.mig.publishing":
		return wsi18n.T(lang, "rail.mig.publishing")
	case "rail.mig.completed":
		return wsi18n.T(lang, "rail.mig.completed")
	case "rail.mig.canceled":
		return wsi18n.T(lang, "rail.mig.canceled")
	case "rail.mig.failed":
		return wsi18n.T(lang, "rail.mig.failed")
	case "rail.mig.moved":
		return wsi18n.T(lang, "rail.mig.moved")
	}
	return wsi18n.T(lang, "rail.mig.preparing")
}

func migrationRailFields(row *RailRow, v SessionMigrationView, forSource bool) {
	row.MigrationStatus = v.Status
	row.MigrationJobID = v.JobID
	row.MigrationSource = v.SourceReplyID
	row.MigrationDestination = v.ReplyID
	row.MigrationMode = v.Mode
	row.MigrationKey = migrationStatusLabelKey(v.Status, v.Mode, forSource)
	row.MigrationFallback = v.Fallback
	row.MigrationActive = migrationStatusActive(v.Status)
	row.MigrationForSource = forSource
}

func migrationRowForView(v SessionMigrationView) RailRow {
	row := RailRow{
		ReplyID: v.ReplyID, Label: v.Label, Project: v.Root, Hosted: true,
		Lifecycle: SessionActiveOn, MigrationReserved: true,
	}
	migrationRailFields(&row, v, false)
	return row
}

func railRowsContain(rows []RailRow, replyID string) bool {
	for i := range rows {
		if rows[i].ReplyID == replyID || railRowsContain(rows[i].Children, replyID) {
			return true
		}
	}
	return false
}

func railViewHasRow(view *RailView, replyID string) bool {
	if view == nil || replyID == "" {
		return false
	}
	for i := range view.Workspaces {
		w := &view.Workspaces[i]
		if railRowsContain(w.Sessions, replyID) || railRowsContain(w.Ended, replyID) || railRowsContain(w.Archived, replyID) {
			return true
		}
		for j := range w.Worktrees {
			wt := &w.Worktrees[j]
			if railRowsContain(wt.Sessions, replyID) || railRowsContain(wt.Ended, replyID) || railRowsContain(wt.Archived, replyID) {
				return true
			}
		}
	}
	return false
}

// appendMigrationRailRow adds an interim row only into an existing workspace
// or worktree. It never synthesizes workspaces or worktrees, so rail
// overlays cannot affect migration target authorization.
func appendMigrationRailRow(view *RailView, root string, row RailRow) bool {
	appendTo := func(workspaces []RailWorkspace) bool {
		for i := range workspaces {
			w := &workspaces[i]
			if !w.Repo {
				if samePath(w.Path, root) {
					w.Sessions = append(w.Sessions, row)
					return true
				}
				continue
			}
			for j := range w.Worktrees {
				if samePath(w.Worktrees[j].Path, root) {
					w.Worktrees[j].Sessions = append(w.Worktrees[j].Sessions, row)
					return true
				}
			}
		}
		return false
	}
	return appendTo(view.Workspaces) || appendTo(view.PendingWorkspaces) || appendTo(view.RejectedWorkspaces)
}

// overlaySessionMigrations projects the bounded RAM-only migration views onto
// the rail: it annotates existing destination and Move source rows and adds
// the pre-registration destination sibling row while an active job runs or
// until a completed destination is indexed. Terminal failures/cancelations
// never become synthetic rows, and stale terminal views do not resurrect a
// deleted/moved/archived destination.
func (d *Daemon) overlaySessionMigrations(view *RailView) {
	if view == nil {
		return
	}
	views := d.sessionMigrationViews()
	if len(views) == 0 {
		return
	}
	idx := indexMigrationViews(views)
	now := time.Now()
	seen := make(map[string]bool, len(views))
	var annotate func([]RailRow)
	annotate = func(rows []RailRow) {
		for i := range rows {
			row := &rows[i]
			if row.ReplyID != "" {
				seen[row.ReplyID] = true
			}
			// Move-source notices take precedence over an earlier destination
			// view for chained Move (previous destination is source).
			if v, ok := idx.byMoveSource[row.ReplyID]; ok && migrationViewFresh(v, now) {
				migrationRailFields(row, v, true)
			} else if v, ok := idx.byDestination[row.ReplyID]; ok {
				indexed := d.sessionIndexed(row.ReplyID)
				switch v.Status {
				case MigrationFailed, MigrationCanceled:
					// No destination row notice for failed/canceled jobs.
				default:
					if v.Status == MigrationCompleted && !indexed && !migrationViewFresh(v, now) {
						break
					}
					migrationRailFields(row, v, false)
					// Keep completed metadata on the destination for live TS
					// Move-source links, but an indexed completed destination
					// is a normal sibling row with no permanent status chip.
					if v.Status == MigrationCompleted && indexed {
						row.MigrationKey = ""
					}
				}
			}
			annotate(row.Children)
		}
	}
	annotateWorkspaces := func(workspaces []RailWorkspace) {
		for i := range workspaces {
			w := &workspaces[i]
			annotate(w.Sessions)
			annotate(w.Ended)
			annotate(w.Archived)
			for j := range w.Worktrees {
				wt := &w.Worktrees[j]
				annotate(wt.Sessions)
				annotate(wt.Ended)
				annotate(wt.Archived)
			}
		}
	}
	annotateWorkspaces(view.Workspaces)
	annotateWorkspaces(view.PendingWorkspaces)
	annotateWorkspaces(view.RejectedWorkspaces)
	for _, v := range views {
		if (v.Status == MigrationFailed || v.Status == MigrationCanceled) && migrationViewFresh(v, now) {
			view.MigrationAborts = append(view.MigrationAborts, newMigrationNotice(v, false))
		}
		if v.ReplyID == "" || seen[v.ReplyID] || d.sessionIndexed(v.ReplyID) {
			continue
		}
		if _, isMoveSource := idx.byMoveSource[v.ReplyID]; isMoveSource {
			continue
		}
		switch v.Status {
		case MigrationCompleted:
			if !migrationViewFresh(v, now) {
				continue
			}
		case MigrationFailed, MigrationCanceled:
			continue
		}
		row := migrationRowForView(v)
		if appendMigrationRailRow(view, v.Root, row) {
			seen[v.ReplyID] = true
		}
	}
}
