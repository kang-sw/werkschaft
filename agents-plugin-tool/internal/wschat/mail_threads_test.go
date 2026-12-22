package wschat

import (
	"context"
	"strings"
	"testing"
)

func threadQuery() MailThreadQuery {
	return MailThreadQuery{PluginID: mailTriagePlugin, WorkspaceExtID: mailTriageWS, FolderExtID: "inbox"}
}

func TestMailThreadsGroupingFiltersAndPagination(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()

	a := fx.seed(t, "inbox", "inbox", "a1", 100)
	a.ThreadRootID = "t1"
	a.IsUnread = true
	putArchiveMail(t, fx.archive, a)
	b := fx.seed(t, "inbox", "inbox", "a2", 200)
	b.ThreadRootID = "t1"
	b.IsStarred = true
	putArchiveMail(t, fx.archive, b)
	// Slow path: no thread_root_id, chained to a1 — same deterministic root.
	c := fx.seed(t, "inbox", "inbox", "a3", 300)
	c.InReplyTo = "a1"
	putArchiveMail(t, fx.archive, c)
	d := fx.seed(t, "inbox", "inbox", "b1", 400)
	d.ThreadRootID = "t2"
	d.Subject = "Other subject"
	putArchiveMail(t, fx.archive, d)

	page, err := fx.svc.MailThreads(ctx, threadQuery())
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Threads) != 2 {
		t.Fatalf("threads=%+v, want t1 (3 msgs) and t2 (1 msg)", page.Threads)
	}
	byID := map[string]MailThreadSummary{}
	for _, th := range page.Threads {
		byID[th.ThreadID] = th
	}
	if got := byID["t1"]; got.MessageCount != 3 || got.UnreadCount != 1 {
		t.Fatalf("t1 summary=%+v", got)
	}
	// Thread-any derivation: a3 is the ranked-latest (representative)
	// message, a2 (middle) carries the star, and no message is deleted.
	if got := byID["t1"]; got.LatestExtMsgID != "a3" || !got.IsStarred || got.ServerState != "live" {
		t.Fatalf("t1 latest/star/state=%+v, want a3/starred/live", got)
	}
	if got := byID["t2"]; got.LatestExtMsgID != "b1" || got.IsStarred || got.ServerState != "live" {
		t.Fatalf("t2 latest/star/state=%+v, want b1/unstarred/live", got)
	}
	if got := byID["t2"]; got.MessageCount != 1 {
		t.Fatalf("t2 summary=%+v", got)
	}

	q := threadQuery()
	q.UnreadOnly = true
	page, err = fx.svc.MailThreads(ctx, q)
	if err != nil || len(page.Threads) != 1 || page.Threads[0].ThreadID != "t1" {
		t.Fatalf("unread_only page=%+v err=%v", page, err)
	}
	q = threadQuery()
	q.StarredOnly = true
	page, err = fx.svc.MailThreads(ctx, q)
	if err != nil || len(page.Threads) != 1 || page.Threads[0].ThreadID != "t1" {
		t.Fatalf("starred_only page=%+v err=%v", page, err)
	}
	q = threadQuery()
	q.Subject = "other"
	page, err = fx.svc.MailThreads(ctx, q)
	if err != nil || len(page.Threads) != 1 || page.Threads[0].ThreadID != "t2" {
		t.Fatalf("subject page=%+v err=%v", page, err)
	}

	// Cursor pagination walks both threads without overlap.
	q = threadQuery()
	q.Limit = 1
	first, err := fx.svc.MailThreads(ctx, q)
	if err != nil || len(first.Threads) != 1 || first.NextCursor == "" {
		t.Fatalf("first page=%+v err=%v", first, err)
	}
	q.Cursor = first.NextCursor
	second, err := fx.svc.MailThreads(ctx, q)
	if err != nil || len(second.Threads) != 1 {
		t.Fatalf("second page=%+v err=%v", second, err)
	}
	if second.Threads[0].ThreadID == first.Threads[0].ThreadID {
		t.Fatalf("pagination overlapped on %s", first.Threads[0].ThreadID)
	}
}

// TestMailThreadSummaryStorageStateDerivation covers the mixed
// server-state cases at the service projection: all-deleted reads
// deleted_on_server, a deleted+live mix reads live.
func TestMailThreadSummaryStorageStateDerivation(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()

	g1 := fx.seed(t, "inbox", "inbox", "g1", 100)
	g1.ThreadRootID = "gone"
	g1.ServerDeletedAt = "2023-11-15T00:00:00.000000000Z"
	putArchiveMail(t, fx.archive, g1)
	g2 := fx.seed(t, "inbox", "inbox", "g2", 200)
	g2.ThreadRootID = "gone"
	g2.ServerDeletedAt = "2023-11-15T00:00:00.000000000Z"
	putArchiveMail(t, fx.archive, g2)

	m1 := fx.seed(t, "inbox", "inbox", "x1", 300)
	m1.ThreadRootID = "mixed"
	m1.ServerDeletedAt = "2023-11-15T00:00:00.000000000Z"
	putArchiveMail(t, fx.archive, m1)
	m2 := fx.seed(t, "inbox", "inbox", "x2", 400)
	m2.ThreadRootID = "mixed"
	putArchiveMail(t, fx.archive, m2)

	page, err := fx.svc.MailThreads(ctx, threadQuery())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]MailThreadSummary{}
	for _, th := range page.Threads {
		byID[th.ThreadID] = th
	}
	if got := byID["gone"]; got.LatestExtMsgID != "g2" || got.ServerState != "deleted_on_server" {
		t.Fatalf("gone summary=%+v, want latest g2 deleted_on_server", got)
	}
	if got := byID["mixed"]; got.LatestExtMsgID != "x2" || got.ServerState != "live" {
		t.Fatalf("mixed summary=%+v, want latest x2 live", got)
	}
}

func TestMailThreadsAIAllowedFailClosed(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "m1", 100)

	q := threadQuery()
	q.AIAllowedOnly = true
	page, err := fx.svc.MailThreads(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Threads) != 0 {
		t.Fatalf("AI-allowed without opt-in leaked threads: %+v", page.Threads)
	}
	authorizedTestPrefs(t, fx.cache, mailTriagePlugin, mailTriageWS, "inbox", true, false)
	page, err = fx.svc.MailThreads(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Threads) != 1 {
		t.Fatalf("AI-allowed with opt-in threads=%+v", page.Threads)
	}
}

func TestMailThreadDetailSafeProjection(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()

	old := fx.seed(t, "inbox", "inbox", "old1", 100)
	old.ThreadRootID = "t-old"
	old.BodyHTMLSanitized = ""
	// Pre-sanitizer row: raw HTML retained in the payload, stale flags in
	// the payload disagree with the authoritative columns (both false).
	old.MailMetaJSON = `{"subject":"old","to":["r@example.invalid"],"is_starred":true,"is_unread":true,"body_html":"<p>hi</p><script>alert(1)</script><img src=\"https://tracker.example.invalid/p.png\" alt=\"px\">"}`
	old.IsStarred = false
	old.IsUnread = false
	putArchiveMail(t, fx.archive, old)

	safe := fx.seed(t, "inbox", "inbox", "new1", 200)
	safe.ThreadRootID = "t-old"
	safe.BodyHTMLSanitized = `<p>ok</p><img data-blocked-src="https://tracker.example.invalid/p.png" data-blocked-image-id="blocked-1" alt="px">`
	safe.BlockedImagesJSON = `[{"id":"blocked-1","original_url":"https://tracker.example.invalid/p.png","alt":"px"}]`
	putArchiveMail(t, fx.archive, safe)

	detail, err := fx.svc.MailThread(ctx, threadQuery(), "t-old")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Messages) != 2 {
		t.Fatalf("messages=%+v", detail.Messages)
	}
	first := detail.Messages[0]
	if first.ExtMsgID != "old1" {
		t.Fatalf("oldest-first order broken: %+v", detail.Messages)
	}
	html := first.BodyHTMLSanitized
	if strings.Contains(html, "<script") || strings.Contains(html, "alert(1)") {
		t.Fatalf("raw script survived sanitization: %s", html)
	}
	if strings.Contains(html, "<img src=") || strings.Contains(html, ` src="https://tracker`) {
		t.Fatalf("external img src survived: %s", html)
	}
	if !strings.Contains(html, "data-blocked-src=") {
		t.Fatalf("blocked placeholder missing: %s", html)
	}
	if len(first.BlockedImages) != 1 || first.BlockedImages[0].OriginalURL != "https://tracker.example.invalid/p.png" {
		t.Fatalf("blocked images=%+v", first.BlockedImages)
	}
	if first.MailMeta == nil || first.MailMeta.BodyHTML != "" || first.MailMeta.IsStarred || first.MailMeta.IsUnread {
		t.Fatalf("stale/raw meta leaked: %+v", first.MailMeta)
	}
	second := detail.Messages[1]
	if !strings.Contains(second.BodyHTMLSanitized, "data-blocked-src=") || len(second.BlockedImages) != 1 {
		t.Fatalf("sanitized column mangled: %+v", second)
	}
	// Unknown thread is an empty detail, not an error.
	detail, err = fx.svc.MailThread(ctx, threadQuery(), "no-such-thread")
	if err != nil || len(detail.Messages) != 0 {
		t.Fatalf("unknown thread detail=%+v err=%v", detail, err)
	}
	if _, err := fx.svc.MailThread(ctx, threadQuery(), " "); err == nil {
		t.Fatal("expected blank thread_id rejection")
	}
}

func TestMailThreadsInvalidQueryAndServerState(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	gone := fx.seed(t, "inbox", "inbox", "gone", 100)
	gone.ThreadRootID = "t-gone"
	gone.ServerDeletedAt = "2023-11-15T00:00:00.000000000Z"
	putArchiveMail(t, fx.archive, gone)
	live := fx.seed(t, "inbox", "inbox", "live1", 200)
	live.ThreadRootID = "t-live"
	putArchiveMail(t, fx.archive, live)

	q := threadQuery()
	q.ServerState = "live"
	page, err := fx.svc.MailThreads(ctx, q)
	if err != nil || len(page.Threads) != 1 || page.Threads[0].ThreadID != "t-live" {
		t.Fatalf("live-only page=%+v err=%v", page, err)
	}
	q.ServerState = "deleted_on_server"
	page, err = fx.svc.MailThreads(ctx, q)
	if err != nil || len(page.Threads) != 1 || page.Threads[0].ThreadID != "t-gone" {
		t.Fatalf("deleted-only page=%+v err=%v", page, err)
	}
	for _, bad := range []MailThreadQuery{
		{PluginID: mailTriagePlugin, WorkspaceExtID: mailTriageWS}, // no folder
		{PluginID: mailTriagePlugin, WorkspaceExtID: mailTriageWS, FolderExtID: "inbox", ServerState: "bogus"},
		{PluginID: mailTriagePlugin, WorkspaceExtID: mailTriageWS, FolderExtID: "inbox", SortBy: "bogus"},
		{PluginID: mailTriagePlugin, WorkspaceExtID: mailTriageWS, FolderExtID: "inbox", SortDir: "sideways"},
	} {
		if _, err := fx.svc.MailThreads(ctx, bad); err == nil {
			t.Fatalf("expected rejection for %+v", bad)
		}
	}
}
