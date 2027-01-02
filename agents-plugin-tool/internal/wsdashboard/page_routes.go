// Page routes serve the index, session, and shell views.

package wsdashboard

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// handleIndex serves / as an empty-selection session layout. The shell
// owns the rail and Settings; its frame has an empty main panel, not a
// missing-session finding or a silently chosen session.
func (d *Daemon) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if !readMethod(w, r) {
		return
	}
	if !framedRequest(r) {
		d.serveShell(w, r, nil, "/?frame=1")
		return
	}
	lang, pref := requestLang(r)
	view := IndexView{Version: d.endpoint.Version, Lang: lang, LangPref: pref, Theme: requestTheme(r)}
	snap := wsdevassets.Current()
	html, err := renderIndexPageFor(snap, view, nil, nil, localViewer(r), true, requestScriptOrigin(r))
	if err == nil {
		admitShellFrame(w, frameAncestorsSelf)
		writeHTML(w, html)
		return
	}
	fmt.Fprintf(d.log, "dashboard: render index: %v\n", err)
	if writeLiveAssetError(w, r, snap, err, true) {
		return
	}
	http.Error(w, "render failed", http.StatusInternalServerError)
}

// handleSessionRoutes serves everything under /s/: a session page, its SSE
// stream, its image, file view, files, history, audit query (audit_routes.go),
// entry text, closed-topic, topic-history, worktree pool,
// git status, log, and commit, review ledger, attachment, and file browser routes, its
// message, composer-exec, user-commands, exec (the job HUD), cancel, steer, interrupt, system-open, file browser host,
// outside-link mint, git
// refresh, git push, pull, and fetch, worktree cleanup, and display label
// routes, and the shared assets a page loads by relative path.
func (d *Daemon) handleSessionRoutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/s/")
	// The host anchor is not a session, including at the page's redirect
	// path. Refuse before any session handler or method-specific response.
	if replyID, sub, _ := strings.Cut(rest, "/"); replyID == LocalBrowseAnchor &&
		!strings.HasPrefix(sub, "fs/") && sub != "terminals" && !strings.HasPrefix(sub, "terminals/") &&
		sub != "web" && !strings.HasPrefix(sub, "web/") {
		http.NotFound(w, r)
		return
	}
	if replyID, sub, _ := strings.Cut(rest, "/"); sub == "mini-chat" || strings.HasPrefix(sub, "mini-chat/") {
		d.handleMiniChat(w, r, replyID, strings.TrimPrefix(sub, "mini-chat"))
		return
	}
	if replyID, sub, _ := strings.Cut(rest, "/"); sub == "message" || sub == "cancel" || sub == "steer" || sub == "steer-all" || sub == "interrupt" {
		d.handleInboxWrite(w, r, replyID, sub)
		return
	} else if sub == "router" {
		d.handleRouter(w, r, replyID)
		return
	} else if sub == "usage" {
		d.handleSessionUsage(w, r, replyID)
		return
	} else if sub == "board/audit" {
		d.handleBoardAudit(w, r, replyID)
		return
	} else if sub == "board/mermaid-error" || sub == "board/render-error" {
		d.handleBoardFeedback(w, r, replyID, sub == "board/mermaid-error")
		return
	} else if sub == "composer-exec" || strings.HasPrefix(sub, "composer-exec/") {
		d.handleComposerExec(w, r, replyID, strings.TrimPrefix(sub, "composer-exec"))
		return
	} else if strings.HasPrefix(sub, "exec/") {
		d.handleExecJobs(w, r, replyID, strings.TrimPrefix(sub, "exec"))
		return
	} else if sub == "user-commands" || strings.HasPrefix(sub, "user-commands/") {
		d.handleUserCommands(w, r, replyID, strings.TrimPrefix(sub, "user-commands"))
		return
	} else if sub == "cron" || strings.HasPrefix(sub, "cron/") {
		d.handleCron(w, r, replyID, strings.TrimPrefix(sub, "cron"))
		return
	} else if sub == "alarms" || strings.HasPrefix(sub, "alarms/") {
		d.handleUserAlarms(w, r, replyID, strings.TrimPrefix(sub, "alarms"))
		return
	} else if sub == "notes" {
		d.handleNotes(w, r, replyID)
		return
	} else if sub == "open" {
		d.handleSystemOpen(w, r, replyID)
		return
	} else if sub == "terminals" || strings.HasPrefix(sub, "terminals/") {
		d.handleTerminals(w, r, replyID, strings.TrimPrefix(sub, "terminals"))
		return
	} else if sub == "fs/stat" {
		d.handleFSStat(w, r, replyID)
		return
	} else if sub == "fs/act" {
		d.handleFSAct(w, r, replyID)
		return
	} else if sub == "fs/clipboard-copy" {
		d.handleFSClipboardCopy(w, r, replyID)
		return
	} else if sub == "fs/drag-prepare" {
		d.handleFSDragPrepare(w, r, replyID)
		return
	} else if sub == "fs/drag-redeem" {
		d.handleFSDragRedeem(w, r)
		return
	} else if sub == "fs/save" {
		d.handleFSSave(w, r, replyID)
		return
	} else if sub == "fs/preview-markdown" {
		d.handleFSPreviewMarkdown(w, r, replyID)
		return
	} else if sub == "fs/copy" {
		d.handleFSCopy(w, r, replyID)
		return
	} else if sub == "fs/move" {
		d.handleFSMove(w, r, replyID)
		return
	} else if sub == "fs/mkdir" {
		d.handleFSMkdir(w, r, replyID)
		return
	} else if sub == "fs/upload" {
		d.handleFSUpload(w, r, replyID)
		return
	} else if sub == "fs/outside" {
		d.handleFSOutside(w, r, replyID)
		return
	} else if sub == "git" {
		d.handleGitRefresh(w, r, replyID)
		return
	} else if action, ok := strings.CutPrefix(sub, "git/"); ok && gitActions[action] {
		d.handleGitAction(w, r, replyID, action)
		return
	} else if sub == "worktrees/cleanup" {
		d.handleWorktreeCleanup(w, r, replyID)
		return
	} else if sub == "hiring" {
		d.handleHiringFlag(w, r, replyID)
		return
	} else if sub == "label" {
		d.handleSessionLabel(w, r, replyID)
		return
	} else if sub == "bootstrap-prompt/dismiss" {
		d.handleBootstrapDismiss(w, r, replyID)
		return
	} else if sub == "whiteboard-only" {
		d.handleWhiteboardOnly(w, r, replyID)
		return
	} else if sub == "pre-router" {
		d.handlePreRouter(w, r, replyID)
		return
	} else if sub == "board/close" {
		d.handleBoardClose(w, r, replyID)
		return
	} else if sub == "board/holds" {
		d.handleBoardHolds(w, r, replyID)
		return
	} else if sub == "board/hold" {
		d.handleBoardHold(w, r, replyID)
		return
	} else if sub == "board-export" {
		d.handleBoardExport(w, r, replyID)
		return
	} else if sub == "web" || strings.HasPrefix(sub, "web/") {
		d.handleWeb(w, r, replyID, strings.TrimPrefix(sub, "web"))
		return
	}
	// The generic page read gate runs before session dispatch. Preserve this
	// endpoint's method contract even when the handler is not reached.
	if _, sub, _ := strings.Cut(rest, "/"); sub == "board/overview-agents" && r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
	} else if sub == "board/search" && r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
	}
	if !readMethod(w, r) {
		return
	}
	if strings.HasPrefix(rest, "dashboard-") && (strings.HasSuffix(rest, ".js") || strings.HasSuffix(rest, ".css")) {
		snap := wsdevassets.Current()
		a, err := loadDashboardAssetsFor(snap)
		if err != nil {
			if writeLiveAssetError(w, r, snap, err, false) {
				return
			}
			http.Error(w, "assets unavailable", http.StatusInternalServerError)
			return
		}
		file, ok := a.files[rest]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", file.ctype)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write([]byte(file.body))
		return
	}
	if name, _ := wswhiteboard.MermaidAsset(); rest == name {
		serveMermaid(w)
		return
	}
	if name, _ := wswhiteboard.KaTeXAsset(); rest == name {
		serveKaTeX(w)
		return
	}
	if data, ctype, ok := wswhiteboard.FrameAsset(rest); ok {
		serveFrameAsset(w, data, ctype)
		return
	}
	if name, _ := XtermAsset(); rest == name {
		serveXterm(w)
		return
	}
	if name, _ := TermSymbolsAsset(); rest == name {
		serveTermSymbols(w)
		return
	}
	if rest == harnessFontName() {
		serveHarnessFont(w)
		return
	}
	if rest == companionRigStudioAuthorModule || strings.HasPrefix(rest, "companion-rig-studio-author-") {
		serveCompanionRigStudioAuthorModule(w, r, rest)
		return
	}
	if rest == companionClipV2Module || strings.HasPrefix(rest, "companion-clip-v2-") {
		serveCompanionClipV2Module(w, r, rest)
		return
	}
	if rest == companionStateMachineModule || strings.HasPrefix(rest, "companion-state-machine-") {
		serveCompanionStateMachineModule(w, r, rest)
		return
	}
	if strings.HasPrefix(rest, "companion-scene-") {
		serveCompanionSceneModule(w, r, rest)
		return
	}
	if strings.HasPrefix(rest, "companion-stage-window-") {
		if name, data := companionStageWindowAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "textfile-") {
		if name, data := textFileAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "ext-chat-drawer-") {
		if !localViewer(r) {
			http.NotFound(w, r)
			return
		}
		if name, data := extChatDrawerAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "settings-transfer-") {
		if name, data := settingsTransferAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "appearance-fonts-") {
		if name, data := appearanceFontsAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "settings-project-notice-") {
		if name, data := settingsProjectNoticeAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "settings-harness-instructions-") {
		if name, data := settingsHarnessInstructionsAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "wref-hover-") {
		if name, data := wrefHoverAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "topbar-git-diff-") {
		if name, data := topbarGitDiffAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "wbupdate-preview-overflow-") {
		if name, data := wbupdateOverflowAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "context-bar-morph-") {
		if name, data := contextBarAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "session-usage-modal-") {
		if name, data := sessionUsageModalAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "rail-folder-drop-") {
		if name, data := railFolderDropAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "rail-session-migrate-") {
		if name, data := railSessionMigrateAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "rail-history-") {
		if name, data := railHistoryAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "rail-virtual-groups-") {
		if name, data := railVirtualGroupsAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "claude-import-picker-") {
		if name, data := claudeImportPickerAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "gallery-scenery-") {
		if name, data := gallerySceneryAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "board-audit-") {
		if name, data := boardAuditAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "lock-trace-dump-") {
		if name, data := lockTraceAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "board-json-") {
		if name, data := boardJSONAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "remote-chat-") {
		if name, data := remoteChatAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "updates-popover-") {
		if name, data := updatesPopoverAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "user-alert-") {
		if name, data := userAlertAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "insights-page-") {
		if name, data := insightsPageAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "alarm-command-") {
		if name, data := alarmCommandAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "preview-region-capture-") {
		if name, data := previewRegionAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "tasks-panel-") {
		if name, data, err := tasksPanelAssetFor(wsdevassets.Current()); err == nil && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "alert-history-") {
		if name, data := alertHistoryAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if strings.HasPrefix(rest, "ephemeral-audit-") {
		if name, data := ephemeralAuditAsset(); name != "" && name == rest {
			serveCompanionModule(w, data)
			return
		}
	}
	if name, _ := CompanionVrmAsset(); rest == name {
		serveCompanionVrm(w)
		return
	}
	if name, _ := CompanionRigStudioAsset(); rest == name {
		serveCompanionRigStudioRuntime(w)
		return
	}
	// A hashed live module that is cold while the source is held drops out
	// of its route above (its wrapper yields no name); answer the hold as
	// 503 no-store rather than letting it fall through to a 404.
	if !strings.Contains(rest, "/") && strings.HasSuffix(rest, ".mjs") {
		if snap := wsdevassets.Current(); snap.HoldErr() != nil {
			writeLiveAssetError(w, r, snap, snap.HoldErr(), false)
			return
		}
	}
	replyID, sub, slash := strings.Cut(rest, "/")
	switch {
	case !slash:
		d.handleSessionPage(w, r, replyID)
	case sub == "" && ValidReplyID(replyID):
		// The page loads its assets by relative path, so it is served at
		// one URL only.
		http.Redirect(w, r, "/s/"+replyID, http.StatusMovedPermanently)
	case sub == "events":
		d.handleSessionEvents(w, r, replyID)
	case sub == "image":
		d.handleImage(w, r, replyID)
	case sub == "file":
		d.handleFile(w, r, replyID)
	case sub == "files":
		d.handleFiles(w, r, replyID)
	case sub == "history":
		d.handleHistory(w, r, replyID)
	case sub == "fragment":
		d.handleSessionFragment(w, r, replyID)
	case strings.HasPrefix(sub, "audit/"):
		d.handleAudit(w, r, replyID, strings.TrimPrefix(sub, "audit/"))
	case sub == "entry":
		d.handleEntryText(w, r, replyID)
	case sub == "closed":
		d.handleClosedTopics(w, r, replyID)
	case sub == "topic":
		d.handleTopicHistory(w, r, replyID)
	case sub == "board/ref":
		d.handleBoardRef(w, r, replyID)
	case sub == "board/overview-agents":
		d.handleOverviewAgents(w, r, replyID)
	case sub == "board/search":
		d.handleBoardSearch(w, r, replyID)
	case sub == "board/topics":
		d.handleBoardTopics(w, r, replyID)
	case sub == "board.zip":
		d.handleBoardArchive(w, r, replyID)
	case sub == "board/mockup":
		d.handleBoardMockup(w, r, replyID)
	case sub == "tickets/idea":
		d.handleTicketIdeas(w, r, replyID)
	case sub == "tickets/graph":
		d.handleTicketGraph(w, r, replyID)
	case sub == "manuals":
		d.handleManuals(w, r, replyID)
	case sub == "worktrees":
		d.handleWorktrees(w, r, replyID)
	case sub == "review-ledger":
		d.handleReviewLedger(w, r, replyID)
	case sub == "bootstrap-prompt":
		d.handleBootstrapPrompt(w, r, replyID)
	case sub == "git/status":
		d.handleGitStatus(w, r, replyID)
	case sub == "git/log":
		d.handleGitLog(w, r, replyID)
	case strings.HasPrefix(sub, "git/commit/") && strings.HasSuffix(sub, "/diff"):
		d.handleGitCommitDiff(w, r, replyID, strings.TrimSuffix(strings.TrimPrefix(sub, "git/commit/"), "/diff"))
	case strings.HasPrefix(sub, "git/commit/"):
		d.handleGitCommit(w, r, replyID, strings.TrimPrefix(sub, "git/commit/"))
	case sub == "git/worktree/diff":
		d.handleGitWorktreeDiff(w, r, replyID)
	case strings.HasPrefix(sub, "attachment/"):
		d.handleAttachment(w, r, replyID, strings.TrimPrefix(sub, "attachment/"))
	case strings.HasPrefix(sub, "fs/"):
		d.handleFSRoutes(w, r, replyID, strings.TrimPrefix(sub, "fs/"))
	default:
		http.NotFound(w, r)
	}
}

// handleSessionPage serves /s/<reply-id>: the iframe shell, which keeps the
// rail and the top header across session switches and loads each session
// page in a frame of its own, or with ?frame=1 that session page as the
// shell frames it (framedRequest).
func (d *Daemon) handleSessionPage(w http.ResponseWriter, r *http.Request, replyID string) {
	lang, pref := requestLang(r)
	if notice, ok := d.migrationPageState(replyID); ok {
		d.serveMigrationStatePage(w, r, replyID, lang, notice)
		return
	}
	if framedRequest(r) {
		d.serveFramedPage(w, r, replyID, lang)
		return
	}
	reader := d.pagesIn(lang)
	reader.archiveCopy = r.URL.Query().Get("copy") == "archive"
	reader.freshSnapshots = true
	view, _, _, ok, readErr := reader.readSessionWith(replyID, nil, true, true)
	if readErr != nil {
		http.Error(w, "session temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ok {
		d.serveUnknownSession(w, r, replyID, lang)
		return
	}
	view.Lang, view.LangPref, view.Theme = lang, pref, requestTheme(r)
	if d.git != nil && view.Project != "" {
		view.Git = d.git.badge(view.Project)
	}
	frameURL := "/s/" + replyID + "?frame=1"
	if reader.archiveCopy {
		frameURL += "&copy=archive"
	}
	d.serveShell(w, r, &view, frameURL)
}

// serveFramedPage serves the session page as the shell frames it
// (?frame=1): framedPage's read, windowed per request on a clone, so the
// shared render and its hashes stay canonical, whatever ?anchor= names.
func (d *Daemon) serveFramedPage(w http.ResponseWriter, r *http.Request, replyID, lang string) {
	if notice, ok := d.migrationPageState(replyID); ok {
		d.serveMigrationStatePage(w, r, replyID, lang, notice)
		return
	}
	snap := wsdevassets.Current()
	page, pr, status := d.framedPageFor(snap, r, replyID)
	switch status {
	case http.StatusServiceUnavailable:
		http.Error(w, "session temporarily unavailable", status)
		return
	case http.StatusNotFound:
		d.serveUnknownSession(w, r, replyID, lang)
		return
	}
	err := errors.New("session regions failed to render")
	if pr.assetErr != nil {
		err = pr.assetErr
	}
	if pr.regions != nil {
		var splitErr error
		pr, splitErr = pr.windowSplits(r.Context(), requestTiming(r))
		if splitErr != nil {
			http.Error(w, "session temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		page.regions = frameLazyTree(frameWindowRegions(pr.regions, pr.entries, pr.board, r.URL.Query().Get("anchor")), pr.view)
		var html string
		if html, err = renderSessionPageDataFor(snap, page); err == nil {
			admitShellFrame(w, sessionPageCSP(true))
			writeHTML(w, html)
			return
		}
	}
	fmt.Fprintf(d.log, "dashboard: render session %s: %v\n", replyID, err)
	if writeLiveAssetError(w, r, snap, err, true) {
		return
	}
	http.Error(w, "render failed", http.StatusInternalServerError)
}

// serveUnknownSession answers a page request for a session the daemon does
// not know: the page that waits for a well-formed id, else not found.
func (d *Daemon) serveUnknownSession(w http.ResponseWriter, r *http.Request, replyID, lang string) {
	if ValidReplyID(replyID) {
		d.serveFindingSession(w, r, replyID, lang)
		return
	}
	http.Error(w, "unknown session", http.StatusNotFound)
}

// serveShell serves the iframe shell whose first frame loads src: the
// session rail, rendered as its stream renders it (railPageSource), and the
// top header, holding view's head when the shell opens on a session; with
// no view, the root has an empty header and no selected session.
func (d *Daemon) serveShell(w http.ResponseWriter, r *http.Request, view *SessionView, src string) {
	d.serveShellStatus(w, r, view, src, http.StatusOK)
}

func (d *Daemon) serveShellStatus(w http.ResponseWriter, r *http.Request, view *SessionView, src string, status int) {
	snap := wsdevassets.Current()
	lang, pref := requestLang(r)
	page := shellPageData{
		Agents: d.agents != nil,
		Lang:   lang, LangPref: pref, Theme: requestTheme(r), SysOpen: localViewer(r), Src: src,
		Title: "Werkschaft (alpha)", Version: d.endpoint.Version, LAN: d.lanAccessFor(r),
		Companion: d.companion.current().config, Holders: d.holdersOffered(),
		EphemeralCalls: d.ephemeralCallsOffered() && localViewer(r),
		Locks:          localViewer(r),
		RemoteBridge:   d.remoteBridge.Load() != nil,
		MemoCount:      d.GlobalMemoCount(),
	}
	if page.SysOpen {
		page.CompanionRemoteInit = d.CompanionRemoteInit()
	}
	if view != nil {
		page.RID = view.ReplyID
		page.Title = view.Label
		if page.Title == "" {
			page.Title = view.ReplyID
		}
		page.Title += " - Werkschaft (alpha)"
	}
	a, err := loadDashboardAssetsFor(snap)
	var rail, rhseq renderedRegion
	if err == nil {
		page.resolvedAssets = a
		railView := d.railView(d.pagesIn(lang))
		rail, err = renderRailRegionWithAssets(a, railView, lang)
		if err == nil {
			rhseq, err = renderRailSeqRegionWithAssets(a, railView, lang)
		}
	}
	if err == nil {
		page.regions = regionSet{regionRail: rail, railHistorySeqRegion: rhseq}
		var html string
		if html, err = renderShellPageFor(snap, page, view, requestScriptOrigin(r)); err == nil {
			w.Header().Set("Content-Security-Policy", sessionPageCSP(false))
			writeHTMLStatus(w, status, withLiveSourceChip(r, snap, html))
			return
		}
	}
	fmt.Fprintf(d.log, "dashboard: render shell: %v\n", err)
	if writeLiveAssetError(w, r, snap, err, true) {
		return
	}
	http.Error(w, "render failed", http.StatusInternalServerError)
}

// framedRequest reports a request for the page a shell frames (?frame=1).
func framedRequest(r *http.Request) bool { return r.URL.Query().Get("frame") == "1" }

// requestScriptOrigin uses the actual served origin, not forwarded headers.
func requestScriptOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: r.Host}).String()
}
