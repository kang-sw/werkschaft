package wsdashboard

import (
	"fmt"
	"net/http"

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
}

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

// wakeSessionMigration invalidates rail and session streams and advances the
// rail stamp generation so a refresh tick cannot skip a changed job state.
func (d *Daemon) wakeSessionMigration() {
	if d == nil {
		return
	}
	d.migrationGen.Add(1)
	if d.broker == nil {
		return
	}
	d.broker.wake(railListRepoKey)
	jobs := d.sessionMigrationJobs()
	if jobs == nil {
		return
	}
	for _, v := range jobs.SessionMigrationViews() {
		if v.ReplyID != "" {
			d.broker.wake(v.ReplyID)
		}
		if v.SourceReplyID != "" {
			d.broker.wake(v.SourceReplyID)
		}
	}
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
// place (an active Move source or an indexed destination still preparing).
func (d *Daemon) migrationNoticeForReply(replyID string) *SessionMigrationNotice {
	views := d.sessionMigrationViews()
	if len(views) == 0 {
		return nil
	}
	if v, ok := migrationViewForDestination(views, replyID); ok {
		if v.Status == MigrationCompleted && d.sessionIndexed(replyID) {
			return nil
		}
		n := newMigrationNotice(v, false)
		return &n
	}
	if v, ok := migrationViewForMoveSource(views, replyID); ok {
		n := newMigrationNotice(v, true)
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
	indexed := d.sessionIndexed(replyID)
	if v, ok := migrationViewForDestination(views, replyID); ok {
		switch {
		case v.Status == MigrationFailed || v.Status == MigrationCanceled:
			return newMigrationNotice(v, false), true
		case !indexed:
			return newMigrationNotice(v, false), true
		}
		return SessionMigrationNotice{}, false
	}
	if v, ok := migrationViewForMoveSource(views, replyID); ok {
		if !indexed {
			return newMigrationNotice(v, true), true
		}
	}
	return SessionMigrationNotice{}, false
}

func (d *Daemon) serveMigrationStatePage(w http.ResponseWriter, r *http.Request, replyID, lang string, notice SessionMigrationNotice) {
	snap := wsdevassets.Current()
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	_, pref := requestLang(r)
	view := SessionView{
		ReplyID: replyID, Label: notice.Label, Project: notice.Root, ProjectName: lastElem(notice.Root),
		Lifecycle: SessionActiveOn, Lang: lang, LangPref: pref, Theme: requestTheme(r), Migration: &notice,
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
	page := sessionPageData{resolvedAssets: a, SessionView: view, SysOpen: localViewer(r), Frame: framedRequest(r)}
	if page.Frame {
		page.Kind = frameKindFor(snap, page)
	}
	html, err := renderSessionPageDataFor(snap, page)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: render migration page %s: %v\n", replyID, err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	if page.Frame {
		admitShellFrame(w, sessionPageCSP(true))
	} else {
		w.Header().Set("Content-Security-Policy", sessionPageCSP(false))
	}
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
		Lifecycle: SessionActiveOn,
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

func appendMigrationRailRow(view *RailView, root string, row RailRow) {
	for i := range view.Workspaces {
		w := &view.Workspaces[i]
		if !w.Repo {
			if samePath(w.Path, root) {
				w.Sessions = append(w.Sessions, row)
				return
			}
			continue
		}
		for j := range w.Worktrees {
			if samePath(w.Worktrees[j].Path, root) {
				w.Worktrees[j].Sessions = append(w.Worktrees[j].Sessions, row)
				return
			}
		}
		if samePath(w.Path, root) {
			wt := RailWorktree{Path: root, Folder: lastElem(root), Root: true, Sessions: []RailRow{row}}
			w.Worktrees = append(w.Worktrees, wt)
			return
		}
	}
	ws := RailWorkspace{Name: lastElem(root), Path: root, Sessions: []RailRow{row}}
	view.Workspaces = append(view.Workspaces, ws)
}

// overlaySessionMigrations projects the bounded RAM-only migration views onto
// the rail: it annotates existing destination and Move source rows and adds
// the pre-registration destination sibling row until the indexed row appears.
func (d *Daemon) overlaySessionMigrations(view *RailView) {
	if view == nil {
		return
	}
	views := d.sessionMigrationViews()
	if len(views) == 0 {
		return
	}
	var annotate func([]RailRow)
	annotate = func(rows []RailRow) {
		for i := range rows {
			row := &rows[i]
			if v, ok := migrationViewForDestination(views, row.ReplyID); ok {
				migrationRailFields(row, v, false)
			}
			if v, ok := migrationViewForMoveSource(views, row.ReplyID); ok {
				migrationRailFields(row, v, true)
			}
			annotate(row.Children)
		}
	}
	for i := range view.Workspaces {
		w := &view.Workspaces[i]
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
	for _, v := range views {
		if v.ReplyID == "" || d.sessionIndexed(v.ReplyID) || railViewHasRow(view, v.ReplyID) {
			continue
		}
		appendMigrationRailRow(view, v.Root, migrationRowForView(v))
	}
}
