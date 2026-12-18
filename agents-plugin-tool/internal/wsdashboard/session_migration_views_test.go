package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func migrationIndexAdd(d *Daemon, replyID, project string) {
	d.index.mu.Lock()
	d.index.putEntryLocked(replyID, &indexEntry{session: Session{
		Registration: Registration{ReplyID: replyID, Project: project, Hosted: true},
		Live:         true,
		Rev:          1,
	}})
	d.index.mu.Unlock()
}

func migrationRenderRail(t *testing.T, view RailView) string {
	t.Helper()
	region, err := renderRailRegion(view, "en")
	if err != nil {
		t.Fatal(err)
	}
	return string(region.HTML)
}

func migrationRowHTML(html, rid string) (string, bool) {
	marker := `data-rid="` + rid + `"`
	i := strings.Index(html, marker)
	if i < 0 {
		return "", false
	}
	rest := html[i:]
	if j := strings.Index(rest, `<div class="rs`); j >= 0 {
		rest = rest[:j]
	}
	return rest, true
}

func migrationPageGet(t *testing.T, url string) (int, http.Header, string) {
	t.Helper()
	client := testClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.CloseIdleConnections()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, resp.Header, b.String()
}

func TestSessionMigrationViewsRailOverlayCompletion(t *testing.T) {
	root := t.TempDir()
	bridge := &fakeSessionMigrationJobs{}
	d := migrationDashboard(t, bridge, storedWorkspace{Path: root})
	baseView := func() RailView {
		return RailView{Workspaces: []RailWorkspace{{Path: root, Name: "work", Sessions: []RailRow{{
			ReplyID: "lead", Label: "Lead", Live: true, Lifecycle: SessionActiveOn, Hosted: true,
		}}}}}
	}
	view := baseView()
	bridge.setViews(SessionMigrationView{JobID: "job-1", SourceReplyID: "lead", ReplyID: "dest", Root: root, Label: "Lead 2", Status: MigrationPreparing, Mode: MigrationClone})
	d.overlaySessionMigrations(&view)
	if len(view.Workspaces[0].Sessions) != 2 {
		t.Fatalf("preparing overlay rows = %+v", view.Workspaces[0].Sessions)
	}
	row := view.Workspaces[0].Sessions[1]
	if row.ReplyID != "dest" || row.Label != "Lead 2" || row.MigrationStatus != MigrationPreparing || row.MigrationJobID != "job-1" || row.MigrationSource != "lead" || row.MigrationDestination != "dest" || row.MigrationMode != MigrationClone || row.MigrationKey != "rail.mig.preparing" || !row.MigrationActive || row.MigrationForSource || !row.MigrationReserved {
		t.Fatalf("preparing row = %+v", row)
	}
	html := migrationRenderRail(t, view)
	for _, want := range []string{
		`data-rid="dest"`, `data-migration-status="preparing"`, `data-migration-job="job-1"`,
		`data-migration-source="lead"`, `data-migration-destination="dest"`, `data-migration-url="/s/dest"`,
		`data-migration-mode="clone"`, `data-migration-key="rail.mig.preparing"`, `data-migration-active="1"`,
		wsi18n.T("en", "rail.mig.preparing"),
	} {
		if !strings.Contains(html, want) {
			t.Errorf("preparing rail lacks %q:\n%s", want, html)
		}
	}
	if notice, ok := d.migrationPageState("dest"); !ok || notice.Status != MigrationPreparing || !notice.Active || notice.Placeholder || notice.StatusKey != "rail.mig.preparing" {
		t.Fatalf("preparing page state = %+v ok=%v", notice, ok)
	}
	if notice := d.migrationNoticeForReply("dest"); notice == nil || notice.Status != MigrationPreparing || !notice.Active {
		t.Fatalf("preparing reply notice = %+v", notice)
	}

	// Summarizing transition on the same sibling row.
	view = baseView()
	bridge.setViews(SessionMigrationView{JobID: "job-1", SourceReplyID: "lead", ReplyID: "dest", Root: root, Label: "Lead 2", Status: MigrationSummarizing, Mode: MigrationClone})
	d.overlaySessionMigrations(&view)
	if row = view.Workspaces[0].Sessions[1]; row.MigrationStatus != MigrationSummarizing || row.MigrationKey != "rail.mig.summarizing" || !row.MigrationActive {
		t.Fatalf("summarizing row = %+v", row)
	}
	html = migrationRenderRail(t, view)
	if !strings.Contains(html, `data-migration-key="rail.mig.summarizing"`) || !strings.Contains(html, wsi18n.T("en", "rail.mig.summarizing")) {
		t.Fatalf("summarizing rail missing status:\n%s", html)
	}

	// Completed before the destination is indexed: interim row and page remain.
	view = baseView()
	bridge.setViews(SessionMigrationView{JobID: "job-1", SourceReplyID: "lead", ReplyID: "dest", Root: root, Label: "Lead 2", Status: MigrationCompleted, Mode: MigrationClone, UpdatedAt: time.Now().UnixMilli()})
	d.overlaySessionMigrations(&view)
	if row = view.Workspaces[0].Sessions[1]; row.MigrationStatus != MigrationCompleted || row.MigrationKey != "rail.mig.completed" || row.MigrationActive {
		t.Fatalf("completed interim row = %+v", row)
	}
	html = migrationRenderRail(t, view)
	if !strings.Contains(html, `data-migration-key="rail.mig.completed"`) || !strings.Contains(html, wsi18n.T("en", "rail.mig.completed")) {
		t.Fatalf("completed interim rail missing status:\n%s", html)
	}
	if _, ok := d.migrationPageState("dest"); !ok {
		t.Fatal("unindexed completed destination lost its page state")
	}
	if d.migrationNoticeForReply("dest") == nil {
		t.Fatal("unindexed completed destination lost its notice")
	}

	// Once indexed, the completed destination is a normal sibling row with no
	// status chip and no duplicate synthetic row.
	migrationIndexAdd(d, "dest", root)
	view = baseView()
	view.Workspaces[0].Sessions = append(view.Workspaces[0].Sessions, RailRow{ReplyID: "dest", Label: "Lead 2", Live: true, Lifecycle: SessionActiveOn, Hosted: true})
	d.overlaySessionMigrations(&view)
	if len(view.Workspaces[0].Sessions) != 2 {
		t.Fatalf("indexed completed overlay duplicated rows: %+v", view.Workspaces[0].Sessions)
	}
	row = view.Workspaces[0].Sessions[1]
	if row.MigrationStatus != MigrationCompleted || row.MigrationDestination != "dest" || row.MigrationKey != "" || row.MigrationFallback || row.MigrationReserved {
		t.Fatalf("indexed completed row = %+v", row)
	}
	html = migrationRenderRail(t, view)
	destRow, ok := migrationRowHTML(html, "dest")
	if !ok || strings.Contains(destRow, "data-migration-key") || strings.Contains(destRow, `class="chip migst"`) {
		t.Fatalf("indexed completed row kept a chip:\n%s", destRow)
	}
	if strings.Count(html, `data-rid="dest"`) != 1 {
		t.Fatalf("indexed completed destination rendered more than once:\n%s", html)
	}
	if _, ok := d.migrationPageState("dest"); ok {
		t.Fatal("indexed completed destination still served a migration state page")
	}
	if d.migrationNoticeForReply("dest") != nil {
		t.Fatal("indexed completed destination kept a reply notice")
	}
	view = baseView()
	d.overlaySessionMigrations(&view)
	if len(view.Workspaces[0].Sessions) != 1 {
		t.Fatalf("indexed completed destination synthesized a row: %+v", view.Workspaces[0].Sessions)
	}

	// Mechanical fallback is visible on the interim row and page notice.
	view = baseView()
	bridge.setViews(SessionMigrationView{JobID: "job-fb", SourceReplyID: "lead", ReplyID: "fbdest", Root: root, Label: "Lead 3", Status: MigrationCompleted, Mode: MigrationClone, Fallback: true, UpdatedAt: time.Now().UnixMilli()})
	d.overlaySessionMigrations(&view)
	if row = view.Workspaces[0].Sessions[1]; row.ReplyID != "fbdest" || !row.MigrationFallback || row.MigrationKey != "rail.mig.completed" {
		t.Fatalf("fallback row = %+v", row)
	}
	html = migrationRenderRail(t, view)
	fbRow, ok := migrationRowHTML(html, "fbdest")
	if !ok || !strings.Contains(fbRow, `data-migration-fallback="1"`) {
		t.Fatalf("fallback row missing attribute:\n%s", fbRow)
	}
	notice, ok := d.migrationPageState("fbdest")
	if !ok || !notice.Fallback || notice.Status != MigrationCompleted || notice.StatusKey != "rail.mig.completed" {
		t.Fatalf("fallback page state = %+v ok=%v", notice, ok)
	}
}

func TestSessionMigrationViewsTerminalNotices(t *testing.T) {
	root := t.TempDir()
	bridge := &fakeSessionMigrationJobs{}
	d := migrationDashboard(t, bridge, storedWorkspace{Path: root})
	baseView := func() RailView {
		return RailView{Workspaces: []RailWorkspace{{Path: root, Name: "work", Sessions: []RailRow{{
			ReplyID: "lead", Label: "Lead", Live: true, Lifecycle: SessionActiveOn, Hosted: true,
		}}}}}
	}
	now := time.Now().UnixMilli()
	view := baseView()
	bridge.setViews(
		SessionMigrationView{JobID: "job-fail", SourceReplyID: "lead", ReplyID: "faildest", Root: root, Status: MigrationFailed, Mode: MigrationClone, UpdatedAt: now},
		SessionMigrationView{JobID: "job-cancel", SourceReplyID: "lead", ReplyID: "canceldest", Root: root, Status: MigrationCanceled, Mode: MigrationMove, UpdatedAt: now},
	)
	d.overlaySessionMigrations(&view)
	if len(view.Workspaces[0].Sessions) != 1 {
		t.Fatalf("failed/canceled views synthesized rail rows: %+v", view.Workspaces[0].Sessions)
	}
	if len(view.MigrationAborts) != 2 {
		t.Fatalf("abort notices = %+v", view.MigrationAborts)
	}
	for i, want := range []struct {
		status, key, job, dest, mode string
	}{
		{MigrationFailed, "rail.mig.failed", "job-fail", "faildest", string(MigrationClone)},
		{MigrationCanceled, "rail.mig.canceled", "job-cancel", "canceldest", string(MigrationMove)},
	} {
		notice := view.MigrationAborts[i]
		if notice.Status != want.status || notice.StatusKey != want.key || notice.JobID != want.job || notice.ReplyID != want.dest || string(notice.Mode) != want.mode || notice.Active || notice.ForSource {
			t.Fatalf("abort notice %d = %+v", i, notice)
		}
	}
	html := migrationRenderRail(t, view)
	for _, want := range []string{
		`<span hidden data-migration-abort`,
		`data-migration-job="job-fail"`, `data-migration-destination="faildest"`, `data-migration-source="lead"`, `data-migration-mode="clone"`, `data-migration-status="failed"`,
		`data-migration-job="job-cancel"`, `data-migration-destination="canceldest"`, `data-migration-mode="move"`, `data-migration-status="canceled"`,
		wsi18n.T("en", "rail.mig.failed"), wsi18n.T("en", "rail.mig.canceled"),
	} {
		if !strings.Contains(html, want) {
			t.Errorf("abort rail lacks %q:\n%s", want, html)
		}
	}
	for _, absent := range []string{`data-rid="faildest"`, `data-rid="canceldest"`} {
		if strings.Contains(html, absent) {
			t.Errorf("abort rail unexpectedly has %q:\n%s", absent, html)
		}
	}
	if notice, ok := d.migrationPageState("faildest"); !ok || notice.Status != MigrationFailed || notice.StatusKey != "rail.mig.failed" || notice.Active {
		t.Fatalf("failed page state = %+v ok=%v", notice, ok)
	}
	if notice, ok := d.migrationPageState("canceldest"); !ok || notice.Status != MigrationCanceled || notice.StatusKey != "rail.mig.canceled" || notice.Active {
		t.Fatalf("canceled page state = %+v ok=%v", notice, ok)
	}

	// Terminal notices are bounded to five minutes; active states and
	// timestamp-less fixtures stay visible.
	fresh := time.Now().Add(-4 * time.Minute).UnixMilli()
	stale := time.Now().Add(-6 * time.Minute).UnixMilli()
	for _, tc := range []struct {
		name string
		v    SessionMigrationView
		want bool
	}{
		{"active stale timestamp", SessionMigrationView{Status: MigrationPreparing, UpdatedAt: stale}, true},
		{"terminal zero timestamp", SessionMigrationView{Status: MigrationFailed}, true},
		{"terminal fresh", SessionMigrationView{Status: MigrationFailed, UpdatedAt: fresh}, true},
		{"failed stale", SessionMigrationView{Status: MigrationFailed, UpdatedAt: stale}, false},
		{"canceled stale", SessionMigrationView{Status: MigrationCanceled, UpdatedAt: stale}, false},
		{"completed stale", SessionMigrationView{Status: MigrationCompleted, UpdatedAt: stale}, false},
	} {
		if got := migrationViewFresh(tc.v, time.Now()); got != tc.want {
			t.Errorf("%s: migrationViewFresh = %v, want %v", tc.name, got, tc.want)
		}
	}
	view = baseView()
	bridge.setViews(
		SessionMigrationView{JobID: "job-old-fail", SourceReplyID: "lead", ReplyID: "oldfail", Root: root, Status: MigrationFailed, Mode: MigrationClone, UpdatedAt: stale},
		SessionMigrationView{JobID: "job-old-done", SourceReplyID: "lead", ReplyID: "olddone", Root: root, Status: MigrationCompleted, Mode: MigrationClone, UpdatedAt: stale},
	)
	d.overlaySessionMigrations(&view)
	if len(view.MigrationAborts) != 0 || len(view.Workspaces[0].Sessions) != 1 {
		t.Fatalf("stale terminal views persisted: aborts=%+v rows=%+v", view.MigrationAborts, view.Workspaces[0].Sessions)
	}
	if _, ok := d.migrationPageState("oldfail"); ok {
		t.Fatal("stale failed page state persisted")
	}
	if _, ok := d.migrationPageState("olddone"); ok {
		t.Fatal("stale completed page state persisted")
	}
	if d.migrationNoticeForReply("oldfail") != nil || d.migrationNoticeForReply("olddone") != nil {
		t.Fatal("stale terminal reply notice persisted")
	}

	// Fresh Move source completion stays visible and carries the destination.
	view = baseView()
	bridge.setViews(SessionMigrationView{JobID: "job-move", SourceReplyID: "lead", ReplyID: "movedest", Root: root, Label: "Moved", Status: MigrationCompleted, Mode: MigrationMove, UpdatedAt: fresh})
	d.overlaySessionMigrations(&view)
	row := view.Workspaces[0].Sessions[0]
	if row.MigrationStatus != MigrationCompleted || row.MigrationKey != "rail.mig.moved" || !row.MigrationForSource || row.MigrationDestination != "movedest" || row.MigrationActive || row.MigrationReserved {
		t.Fatalf("move source row = %+v", row)
	}
	if notice, ok := d.migrationPageState("lead"); !ok || !notice.ForSource || !notice.Moved || notice.ReplyID != "movedest" || notice.StatusKey != "rail.mig.moved" {
		t.Fatalf("move source page state = %+v ok=%v", notice, ok)
	}
	view = baseView()
	bridge.setViews(SessionMigrationView{JobID: "job-move", SourceReplyID: "lead", ReplyID: "movedest", Root: root, Status: MigrationCompleted, Mode: MigrationMove, UpdatedAt: stale})
	d.overlaySessionMigrations(&view)
	if row := view.Workspaces[0].Sessions[0]; row.MigrationStatus != "" || row.MigrationKey != "" {
		t.Fatalf("stale move source row kept notice: %+v", row)
	}
	if _, ok := d.migrationPageState("lead"); ok {
		t.Fatal("stale move source page state persisted")
	}
}

func TestSessionMigrationViewsPageShellFrameRefresh(t *testing.T) {
	bridge := &fakeSessionMigrationJobs{}
	f := startPageFixture(t, func(o *DaemonOptions) { o.SessionMigration = bridge })
	view := SessionMigrationView{JobID: "job-1", SourceReplyID: "livesession", ReplyID: "migdest", Root: f.project, Label: "Live 2", Status: MigrationPreparing, Mode: MigrationClone}
	bridge.setViews(view)
	if f.d.sessionIndexed("migdest") {
		t.Fatal("destination unexpectedly indexed before registration")
	}

	// Old clients open the immediate URL: the unframed response is the shell
	// whose frame is the migration-state placeholder, not the finding page.
	code, header, shell := migrationPageGet(t, f.base+"/s/migdest")
	if code != http.StatusOK || header.Get("Location") != "" {
		t.Fatalf("unframed migration page = %d location=%q", code, header.Get("Location"))
	}
	for _, want := range []string{
		`data-mode="shell"`, `src="/s/migdest?frame=1"`, `data-rid="migdest"`,
		`data-migration-status="preparing"`, `data-migration-key="rail.mig.preparing"`, `data-migration-active="1"`,
	} {
		if !strings.Contains(shell, want) {
			t.Errorf("unframed shell lacks %q", want)
		}
	}
	if strings.Contains(shell, `id="finding"`) || strings.Contains(shell, `data-migration-placeholder="1"`) {
		t.Fatal("unframed shell rendered a finding or placeholder document")
	}

	frameURL := f.base + "/s/migdest?frame=1"
	code, header, frame := migrationPageGet(t, frameURL)
	if code != http.StatusOK || header.Get("Location") != "" {
		t.Fatalf("framed migration page = %d location=%q", code, header.Get("Location"))
	}
	for _, want := range []string{
		`id="migration-state"`, `data-migration-placeholder="1"`, `data-migration-status="preparing"`,
		`data-migration-key="rail.mig.preparing"><span class="chip migst">`,
		`data-migration-job="job-1"`, `data-migration-source="livesession"`, `data-migration-destination="migdest"`,
		`data-migration-mode="clone"`, `data-migration-active="1"`,
		wsi18n.T("en", "rail.mig.preparing"),
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("framed placeholder lacks %q", want)
		}
	}
	if strings.Contains(frame, `id="finding"`) {
		t.Fatal("framed migration page fell through to the finding page")
	}

	// Refresh during a paused fold (summarizing, destination still unregistered).
	view.Status = MigrationSummarizing
	bridge.setViews(view)
	code, header, frame = migrationPageGet(t, frameURL)
	if code != http.StatusOK || header.Get("Location") != "" {
		t.Fatalf("refreshed framed page = %d location=%q", code, header.Get("Location"))
	}
	for _, want := range []string{
		`data-migration-placeholder="1"`, `data-migration-status="summarizing"`,
		wsi18n.T("en", "rail.mig.summarizing"),
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("refreshed placeholder lacks %q", want)
		}
	}
	if f.d.sessionIndexed("migdest") {
		t.Fatal("refresh registered the destination")
	}
	code, _, shell = migrationPageGet(t, f.base+"/s/migdest")
	if code != http.StatusOK || !strings.Contains(shell, `data-migration-key="rail.mig.summarizing"`) {
		t.Fatalf("refreshed shell did not carry summarizing row: code=%d", code)
	}

	// Terminal failure, cancellation and mechanical fallback states.
	now := time.Now().UnixMilli()
	for _, tc := range []struct {
		name, status, text string
		fallback           bool
	}{
		{"failed", MigrationFailed, wsi18n.T("en", "rail.mig.failed"), false},
		{"canceled", MigrationCanceled, wsi18n.T("en", "rail.mig.canceled"), false},
		{"fallback", MigrationCompleted, wsi18n.T("en", "rail.mig.fallback"), true},
	} {
		terminal := view
		terminal.Status, terminal.Fallback, terminal.UpdatedAt = tc.status, tc.fallback, now
		bridge.setViews(terminal)
		code, header, frame = migrationPageGet(t, frameURL)
		if code != http.StatusOK || header.Get("Location") != "" {
			t.Fatalf("%s page = %d location=%q", tc.name, code, header.Get("Location"))
		}
		for _, want := range []string{`data-migration-placeholder="1"`, `data-migration-status="` + tc.status + `"`, tc.text} {
			if !strings.Contains(frame, want) {
				t.Errorf("%s page lacks %q", tc.name, want)
			}
		}
		if tc.fallback && !strings.Contains(frame, `data-migration-fallback="1"`) {
			t.Errorf("%s page lacks fallback marker", tc.name)
		}
	}
	stale := view
	stale.Status, stale.UpdatedAt = MigrationFailed, time.Now().Add(-6*time.Minute).UnixMilli()
	bridge.setViews(stale)
	code, _, frame = migrationPageGet(t, frameURL)
	if code != http.StatusNotFound || !strings.Contains(frame, `id="finding"`) || strings.Contains(frame, `id="migration-state"`) {
		t.Fatalf("stale failed page = %d, want finding page: %.200s", code, frame)
	}
}

func TestSessionMigrationViewsMoveSourceCompletionLink(t *testing.T) {
	bridge := &fakeSessionMigrationJobs{}
	f := startPageFixture(t, func(o *DaemonOptions) { o.SessionMigration = bridge })
	now := time.Now().UnixMilli()
	bridge.setViews(SessionMigrationView{JobID: "job-move", SourceReplyID: "livesession", ReplyID: "migdest", Root: f.project, Label: "Moved", Status: MigrationCompleted, Mode: MigrationMove, UpdatedAt: now})
	code, header, page := migrationPageGet(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK || header.Get("Location") != "" {
		t.Fatalf("viewed Move source page = %d location=%q", code, header.Get("Location"))
	}
	for _, want := range []string{
		`id="migration-state"`, `data-migration-for-source="1"`,
		`data-migration-status="completed"`, `<a class="migopen" href="/s/migdest">`,
		wsi18n.T("en", "rail.mig.moved"), wsi18n.T("en", "rail.mig.open"),
	} {
		if !strings.Contains(page, want) {
			t.Errorf("viewed Move source page lacks %q", want)
		}
	}

	// After retirement the source is no longer indexed; the same URL still
	// renders completion in place with the destination link.
	bridge.setViews(SessionMigrationView{JobID: "job-retired", SourceReplyID: "retiredlead", ReplyID: "migdest2", Root: f.project, Label: "Retired", Status: MigrationCompleted, Mode: MigrationMove, UpdatedAt: now})
	code, header, page = migrationPageGet(t, f.base+"/s/retiredlead?frame=1")
	if code != http.StatusOK || header.Get("Location") != "" {
		t.Fatalf("retired Move source page = %d location=%q", code, header.Get("Location"))
	}
	for _, want := range []string{
		`id="migration-state"`, `data-migration-placeholder="1"`, `data-migration-for-source="1"`,
		`data-migration-status="completed"`,
		`<a class="migopen" href="/s/migdest2">`, wsi18n.T("en", "rail.mig.moved"), wsi18n.T("en", "rail.mig.open"),
	} {
		if !strings.Contains(page, want) {
			t.Errorf("retired Move source page lacks %q", want)
		}
	}
	if strings.Contains(page, `id="finding"`) {
		t.Fatal("retired Move source fell through to the finding page")
	}
	code, header, shell := migrationPageGet(t, f.base+"/s/retiredlead")
	if code != http.StatusOK || header.Get("Location") != "" || !strings.Contains(shell, `src="/s/retiredlead?frame=1"`) {
		t.Fatalf("retired Move source shell = %d location=%q", code, header.Get("Location"))
	}
}

func TestSessionMigrationViewsRestoredOnRestart(t *testing.T) {
	bridge := &fakeSessionMigrationJobs{}
	f := startPageFixture(t, func(o *DaemonOptions) { o.SessionMigration = bridge })
	view := SessionMigrationView{JobID: "job-restart", SourceReplyID: "livesession", ReplyID: "migdest", Root: f.project, Label: "Live 2", Status: MigrationSummarizing, Mode: MigrationClone}
	bridge.setViews(view)
	code, _, frame := migrationPageGet(t, f.base+"/s/migdest?frame=1")
	if code != http.StatusOK || !strings.Contains(frame, `data-migration-status="summarizing"`) || !strings.Contains(frame, `data-migration-placeholder="1"`) {
		t.Fatalf("before restart page = %d", code)
	}
	rail := f.d.railView(f.d.pagesIn("en"))
	if !railViewHasRow(&rail, "migdest") {
		t.Fatal("before restart rail lacks preparing row")
	}

	f.d.Close()
	waitDone(t, f.d)

	restarted := &fakeSessionMigrationJobs{}
	restarted.setViews(view)
	d2 := startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.SessionMigration = restarted
	})
	base2 := endpointURL(d2.Endpoint(), "")
	wstestutil.Wait(t, "restarted daemon index loaded", func() (bool, string) {
		_, live := d2.Index().Session("livesession")
		_, board := d2.Index().Session("boardsession")
		return d2.Index().Loaded() && live && board, "sessions not indexed yet"
	})
	code, header, frame := migrationPageGet(t, base2+"/s/migdest?frame=1")
	if code != http.StatusOK || header.Get("Location") != "" {
		t.Fatalf("restarted page = %d location=%q", code, header.Get("Location"))
	}
	for _, want := range []string{
		`id="migration-state"`, `data-migration-placeholder="1"`, `data-migration-status="summarizing"`,
		`data-migration-job="job-restart"`, `data-migration-source="livesession"`, `data-migration-destination="migdest"`,
		wsi18n.T("en", "rail.mig.summarizing"),
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("restarted page lacks %q", want)
		}
	}
	rail = d2.railView(d2.pagesIn("en"))
	if !railViewHasRow(&rail, "migdest") {
		t.Fatal("restarted rail lacks preparing row")
	}
	found := false
	for i := range rail.Workspaces {
		for _, row := range rail.Workspaces[i].Sessions {
			if row.ReplyID == "migdest" {
				found = row.MigrationStatus == MigrationSummarizing && row.MigrationKey == "rail.mig.summarizing" && row.MigrationJobID == "job-restart"
			}
		}
	}
	if !found {
		t.Fatalf("restarted rail row lost migration state: %+v", rail.Workspaces)
	}
}

func TestSessionMigrationViewsPresentationOnlyOverlay(t *testing.T) {
	bridge := &fakeSessionMigrationJobs{}
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) { o.SessionMigration = bridge })
	if _, err := f.d.workspaces.add(f.project, false); err != nil {
		t.Fatal(err)
	}
	bridge.setViews(SessionMigrationView{JobID: "job-overlay", SourceReplyID: "livesession", ReplyID: "migdest", Root: f.project, Label: "Live 2", Status: MigrationPreparing, Mode: MigrationClone})
	base := f.d.railBaseView(f.d.pages())
	if railViewHasRow(&base, "migdest") {
		t.Fatal("railBaseView exposed presentation-only preparing row")
	}
	ordered := f.d.railOrderedView(f.d.pages())
	if railViewHasRow(&ordered, "migdest") {
		t.Fatal("railOrderedView exposed presentation-only preparing row")
	}
	if facts := railVirtualFactsOf(ordered, f.d.workspaces != nil); facts.known("migdest") || facts.kind("migdest") != railVirtualUnknown {
		t.Fatalf("reserved destination facts = %v known=%v, want unknown", facts.kind("migdest"), facts.known("migdest"))
	}
	rail := f.d.railView(f.d.pagesIn("en"))
	found := false
	for i := range rail.Workspaces {
		for _, row := range rail.Workspaces[i].Sessions {
			if row.ReplyID == "migdest" {
				found = row.MigrationReserved && row.MigrationStatus == MigrationPreparing && !row.VirtualEligible && row.VirtualGroup == ""
			}
		}
	}
	if !found {
		t.Fatalf("railView missing unassigned preparing row: %+v", rail.Workspaces)
	}
}

type migrationSSE struct {
	mu     sync.Mutex
	events []sseEvent
	cursor int
	closed bool
	done   chan struct{}
}

func openMigrationSSE(t *testing.T, url string) *migrationSSE {
	t.Helper()
	c := &migrationSSE{done: make(chan struct{})}
	t.Cleanup(func() { wstestutil.WaitSignal(t, "migration SSE collector joined", c.done) })
	events := openSSE(t, url)
	go func() {
		defer close(c.done)
		for ev := range events {
			c.mu.Lock()
			c.events = append(c.events, ev)
			c.mu.Unlock()
		}
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
	}()
	return c
}

func (c *migrationSSE) waitFor(t *testing.T, what string, match func(sseEvent) bool) sseEvent {
	t.Helper()
	var found sseEvent
	wstestutil.Wait(t, what, func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := c.cursor; i < len(c.events); i++ {
			if match(c.events[i]) {
				found = c.events[i]
				c.cursor = i + 1
				return true, ""
			}
		}
		return false, fmt.Sprintf("events=%d closed=%v", len(c.events), c.closed)
	})
	return found
}

func migrationRailRegion(ev sseEvent) (string, bool) {
	if ev.name != "region" {
		return "", false
	}
	var re regionEvent
	if err := json.Unmarshal([]byte(ev.data), &re); err != nil || re.Name != regionRail {
		return "", false
	}
	return re.HTML, true
}

func TestSessionMigrationRailSSEWakeStamp(t *testing.T) {
	bridge := &fakeSessionMigrationJobs{}
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) { o.SessionMigration = bridge })
	if code, _, raw := postJSON(t, f.base+workspaceAddRoute, f.base, pathBody(t, "path", f.project)); code != http.StatusOK {
		t.Fatalf("add workspace = %d %s", code, raw)
	}
	bridge.setReady(SessionMigrationReadiness{SourceRoot: f.project, Eligible: true, CloneReady: true})

	var readsMu sync.Mutex
	reads := map[string]int{}
	f.d.railInputs.mu.Lock()
	f.d.railInputs.onRead = func(id string) {
		readsMu.Lock()
		reads[id]++
		readsMu.Unlock()
	}
	f.d.railInputs.mu.Unlock()
	readCounts := func() map[string]int {
		readsMu.Lock()
		defer readsMu.Unlock()
		out := map[string]int{}
		for k, v := range reads {
			out[k] = v
		}
		return out
	}
	readingsEqual := func(want map[string]int) bool {
		got := readCounts()
		for _, id := range []string{"livesession", "boardsession"} {
			if got[id] != want[id] {
				return false
			}
		}
		return true
	}

	stream := openMigrationSSE(t, f.base+"/rail/events")
	stream.waitFor(t, "initial rail render", func(ev sseEvent) bool {
		html, ok := migrationRailRegion(ev)
		return ok && strings.Contains(html, `data-rid="livesession"`)
	})
	beforeReads := readCounts()
	beforeGen := f.d.migrationGen.Load()
	pages := f.d.pagesIn("en")
	beforeIndex, indexOK := pages.indexStamp()
	if !indexOK {
		t.Fatal("initial index stamp invalid")
	}
	railSrc := f.d.railSource(pages, "en", "")
	beforeStamp, ok := railSrc.stamp(refreshInputs{})
	if !ok {
		t.Fatal("initial rail stamp invalid")
	}
	sessionRenders := f.d.stats.SessionRenders.Load()

	// Admission wakes the shared rail with the rendered preparing sibling row.
	bridge.setResult(SessionMigrationResult{ReplyID: "migdest", Mode: MigrationClone, Root: f.project, JobID: "job-sse", Status: MigrationPreparing})
	bridge.setAdmitViews(SessionMigrationView{JobID: "job-sse", SourceReplyID: "livesession", ReplyID: "migdest", Root: f.project, Label: "Live 2", Status: MigrationPreparing, Mode: MigrationClone})
	body, err := json.Marshal(migrationBody{ReplyID: "livesession", Mode: MigrationClone, TargetRoot: f.project})
	if err != nil {
		t.Fatal(err)
	}
	code, _, raw := postJSON(t, f.base+sessionMigrationRoute, f.base, string(body))
	if code != http.StatusOK {
		t.Fatalf("admission = %d %s", code, raw)
	}
	stream.waitFor(t, "rail preparing row", func(ev sseEvent) bool {
		html, ok := migrationRailRegion(ev)
		if !ok {
			return false
		}
		row, ok := migrationRowHTML(html, "migdest")
		return ok && strings.Contains(row, `data-migration-status="preparing"`) && strings.Contains(row, `data-migration-key="rail.mig.preparing"`) && strings.Contains(row, `data-migration-active="1"`) && strings.Contains(row, `data-migration-url="/s/migdest"`)
	})
	afterGen := f.d.migrationGen.Load()
	afterStamp, ok := railSrc.stamp(refreshInputs{})
	if !ok || afterGen <= beforeGen || afterStamp == beforeStamp {
		t.Fatalf("migration wake did not advance gen/stamp: gen %d->%d ok=%v stamp %q->%q", beforeGen, afterGen, ok, beforeStamp, afterStamp)
	}
	if afterIndex, ok := pages.indexStamp(); !ok || afterIndex != beforeIndex {
		t.Fatalf("migration wake changed unrelated index stamp: %q->%q ok=%v", beforeIndex, afterIndex, ok)
	}
	if !readingsEqual(beforeReads) {
		t.Fatalf("migration wake reread unrelated session inputs: before=%v after=%v", beforeReads, readCounts())
	}
	if got := f.d.stats.SessionRenders.Load(); got != sessionRenders {
		t.Fatalf("migration wake rendered %d session pages, want none", got-sessionRenders)
	}

	// Summarizing transition travels through the installed wake callback.
	bridge.setViews(SessionMigrationView{JobID: "job-sse", SourceReplyID: "livesession", ReplyID: "migdest", Root: f.project, Label: "Live 2", Status: MigrationSummarizing, Mode: MigrationClone})
	bridge.wakeNow()
	stream.waitFor(t, "rail summarizing row", func(ev sseEvent) bool {
		html, ok := migrationRailRegion(ev)
		if !ok {
			return false
		}
		row, ok := migrationRowHTML(html, "migdest")
		return ok && strings.Contains(row, `data-migration-status="summarizing"`) && strings.Contains(row, `data-migration-key="rail.mig.summarizing"`) && strings.Contains(row, wsi18n.T("en", "rail.mig.summarizing"))
	})
	if !readingsEqual(beforeReads) {
		t.Fatalf("summarizing wake reread unrelated session inputs: before=%v after=%v", beforeReads, readCounts())
	}

	// Completed before indexing shows the interim Ready chip.
	bridge.setViews(SessionMigrationView{JobID: "job-sse", SourceReplyID: "livesession", ReplyID: "migdest", Root: f.project, Label: "Live 2", Status: MigrationCompleted, Mode: MigrationClone, UpdatedAt: time.Now().UnixMilli()})
	bridge.wakeNow()
	stream.waitFor(t, "rail completed interim row", func(ev sseEvent) bool {
		html, ok := migrationRailRegion(ev)
		if !ok {
			return false
		}
		row, ok := migrationRowHTML(html, "migdest")
		return ok && strings.Contains(row, `data-migration-status="completed"`) && strings.Contains(row, `data-migration-key="rail.mig.completed"`)
	})

	// Indexing the completed destination once removes the chip and never
	// duplicates the row.
	register(t, f.dir, "migdest", f.project, time.Now())
	f.src.setPage("migdest", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "destination board")})
	f.d.Index().Refresh()
	wstestutil.Wait(t, "destination indexed once", func() (bool, string) {
		_, ok := f.d.Index().Session("migdest")
		return ok, "destination not indexed yet"
	})
	bridge.wakeNow()
	stream.waitFor(t, "rail indexed completed row without chip", func(ev sseEvent) bool {
		html, ok := migrationRailRegion(ev)
		if !ok {
			return false
		}
		if strings.Count(html, `data-rid="migdest"`) != 1 {
			return false
		}
		row, ok := migrationRowHTML(html, "migdest")
		if !ok || strings.Contains(row, "data-migration-key") || strings.Contains(row, `class="chip migst"`) {
			return false
		}
		return strings.Contains(row, `data-migration-status="completed"`) && strings.Contains(row, `data-migration-destination="migdest"`)
	})
	if !readingsEqual(beforeReads) {
		t.Fatalf("indexed completion reread unrelated session inputs: before=%v after=%v", beforeReads, readCounts())
	}
}
