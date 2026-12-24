package wsmailarchive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

// threadTestMessage builds one deterministic envelope: sort position and
// sent_at derive from sortMS so date ordering is unambiguous.
func threadTestMessage(id, folder string, sortMS int64) Message {
	return Message{
		PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: id,
		FolderExtID: folder, FolderRole: folder,
		SortKey: sortMS, SortKeyText: fmt.Sprintf("%020d:%020d", sortMS, 0),
		SentAt:     formatArchiveTime(time.UnixMilli(sortMS).UTC()),
		SenderName: "Sender " + id, SenderEmail: "sender-" + id + "@example.invalid",
		Subject: "Subject " + id, PlainFallback: "plain " + id, TextMD: "plain " + id,
		SizeBytes: 10,
	}
}

func putThreadMessage(t *testing.T, s *Store, m Message) Message {
	t.Helper()
	if err := s.PutMessage(context.Background(), m); err != nil {
		t.Fatalf("PutMessage %s: %v", m.ExtMsgID, err)
	}
	return m
}

func refsJSON(ids ...string) string {
	encoded, _ := json.Marshal(ids)
	return `{"references":` + string(encoded) + `}`
}

func threadIDs(page ThreadPage) []string {
	out := make([]string, 0, len(page.Threads))
	for _, summary := range page.Threads {
		out = append(out, summary.ThreadID)
	}
	return out
}

func listThreadIDs(t *testing.T, s *Store, q ThreadQuery) []string {
	t.Helper()
	page, err := s.ListThreads(context.Background(), q)
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	return threadIDs(page)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFolderCountsSeparateDraftScope(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	putThreadMessage(t, s, func() Message {
		m := threadTestMessage("m1", "inbox", 1000)
		m.IsUnread = true
		return m
	}())
	putThreadMessage(t, s, threadTestMessage("m2", "inbox", 2000))
	deleted := threadTestMessage("m3", "inbox", 3000)
	deleted.IsUnread = true
	deleted.ServerDeletedAt = "2024-01-01T00:00:00.000000000Z"
	putThreadMessage(t, s, deleted)
	putThreadMessage(t, s, threadTestMessage("other-folder", "archive", 4000))

	if _, err := s.CreateDraft(ctx, Draft{PluginID: "p1", WorkspaceExtID: "w1", Subject: "local"}); err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}
	if _, err := s.CreateDraft(ctx, Draft{PluginID: "p1", WorkspaceExtID: "w-other", Subject: "elsewhere"}); err != nil {
		t.Fatalf("CreateDraft other workspace: %v", err)
	}

	counts, err := s.FolderCounts(ctx, Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"})
	if err != nil {
		t.Fatalf("FolderCounts: %v", err)
	}
	// Total includes the retained deleted-on-server copy; DraftCount is
	// the separate mail_drafts scope count for this plugin/workspace.
	if counts.TotalCount != 3 || counts.UnreadCount != 2 || counts.DraftCount != 1 {
		t.Fatalf("counts = %+v, want total=3 unread=2 drafts=1", counts)
	}
	archive, err := s.FolderCounts(ctx, Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "archive"})
	if err != nil || archive.TotalCount != 1 || archive.UnreadCount != 0 || archive.DraftCount != 1 {
		t.Fatalf("archive counts = %+v, %v", archive, err)
	}
	if _, err := s.FolderCounts(ctx, Folder{PluginID: "p1", WorkspaceExtID: "w1"}); !errors.Is(err, ErrInvalidThreadQuery) {
		t.Fatalf("FolderCounts without folder err = %v, want ErrInvalidThreadQuery", err)
	}
}

func TestThreadListThreadRootGroupingAndSummaryFields(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	root := threadTestMessage("root", "inbox", 1000)
	root.ThreadRootID = "thread-1"
	root.IsUnread = true
	reply := threadTestMessage("reply", "inbox", 2000)
	reply.ThreadRootID = "thread-1"
	reply.InReplyTo = "root"
	reply.SizeBytes = 20
	reply.Attachments = []AttachmentRef{{Filename: "a.txt", SizeBytes: 20}}
	latest := threadTestMessage("latest", "inbox", 3000)
	latest.ThreadRootID = "thread-1"
	latest.InReplyTo = "reply"
	latest.SizeBytes = 5
	putThreadMessage(t, s, root)
	putThreadMessage(t, s, reply)
	putThreadMessage(t, s, latest)

	// Same stored root in another folder is a different folder listing.
	sameRootElsewhere := threadTestMessage("elsewhere", "archive", 4000)
	sameRootElsewhere.ThreadRootID = "thread-1"
	putThreadMessage(t, s, sameRootElsewhere)

	page, err := s.ListThreads(ctx, ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"})
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	if len(page.Threads) != 1 {
		t.Fatalf("threads = %+v, want one thread-1 summary", page.Threads)
	}
	summary := page.Threads[0]
	if summary.ThreadID != "thread-1" || summary.MessageCount != 3 || summary.UnreadCount != 1 ||
		summary.TotalSizeBytes != 35 || !summary.HasAttachments ||
		summary.LatestSortKeyText != latest.SortKeyText || summary.Subject != latest.Subject ||
		summary.SenderEmail != latest.SenderEmail {
		t.Fatalf("summary = %+v", summary)
	}
	if page.NextCursor != "" {
		t.Fatalf("single page NextCursor = %q, want empty", page.NextCursor)
	}
}

func TestThreadListFallbackChainMultiFolderAndReferences(t *testing.T) {
	s := openTestStore(t)
	q := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}

	// Chain without thread_root_id: a <- b (in archive folder) <- c.
	// The inbox summary groups a and c through the archived-elsewhere b.
	putThreadMessage(t, s, threadTestMessage("a", "inbox", 1000))
	b := threadTestMessage("b", "archive", 2000)
	b.InReplyTo = "a"
	putThreadMessage(t, s, b)
	c := threadTestMessage("c", "inbox", 3000)
	c.InReplyTo = "b"
	putThreadMessage(t, s, c)

	// References-only reply: no in_reply_to, References [a, b] -> via b.
	d := threadTestMessage("d", "inbox", 4000)
	d.MailMetaJSON = refsJSON("a", "b")
	putThreadMessage(t, s, d)

	// Explicit parent missing, earlier References entry present:
	// in_reply_to=ghost-last (not archived), References [c, ghost-last].
	e := threadTestMessage("e", "inbox", 5000)
	e.InReplyTo = "ghost-last"
	e.MailMetaJSON = refsJSON("c", "ghost-last")
	putThreadMessage(t, s, e)

	page, err := s.ListThreads(context.Background(), q)
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	if len(page.Threads) != 1 || page.Threads[0].ThreadID != "a" || page.Threads[0].MessageCount != 4 {
		t.Fatalf("threads = %+v, want single thread a with 4 inbox messages", page.Threads)
	}
}

func TestThreadListCyclesMissingParentsAndNoSubjectGrouping(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	x := threadTestMessage("cyc-a", "inbox", 1000)
	x.InReplyTo = "cyc-b"
	y := threadTestMessage("cyc-b", "inbox", 2000)
	y.InReplyTo = "cyc-a"
	z := threadTestMessage("cyc-c", "inbox", 3000)
	z.InReplyTo = "cyc-a"
	putThreadMessage(t, s, x)
	putThreadMessage(t, s, y)
	putThreadMessage(t, s, z)

	p1 := threadTestMessage("orphan-1", "inbox", 4000)
	p1.InReplyTo = "ghost"
	p2 := threadTestMessage("orphan-2", "inbox", 5000)
	p2.InReplyTo = "ghost"
	putThreadMessage(t, s, p1)
	putThreadMessage(t, s, p2)

	// Identical subjects must never group without linkage.
	s1 := threadTestMessage("weekly-1", "inbox", 6000)
	s1.Subject = "Weekly report"
	s2 := threadTestMessage("weekly-2", "inbox", 7000)
	s2.Subject = "Weekly report"
	putThreadMessage(t, s, s1)
	putThreadMessage(t, s, s2)

	page, err := s.ListThreads(ctx, ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox", Limit: 100})
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	byID := map[string]ThreadSummary{}
	for _, summary := range page.Threads {
		byID[summary.ThreadID] = summary
	}
	if len(page.Threads) != 4 {
		t.Fatalf("threads = %+v, want cycle + ghost + weekly-1 + weekly-2", page.Threads)
	}
	if cycle := byID["cyc-a"]; cycle.MessageCount != 3 {
		t.Fatalf("cycle summary = %+v, want root cyc-a with 3 messages", cycle)
	}
	if ghost := byID["ghost"]; ghost.MessageCount != 2 {
		t.Fatalf("ghost summary = %+v, want root ghost with 2 messages", ghost)
	}
	if byID["weekly-1"].MessageCount != 1 || byID["weekly-2"].MessageCount != 1 {
		t.Fatalf("subject grouping leaked: %+v / %+v", byID["weekly-1"], byID["weekly-2"])
	}
}

func TestThreadListFilters(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	hit := threadTestMessage("hit", "inbox", 1000)
	hit.SenderName = "Alice Liddell"
	hit.SenderEmail = "alice@corp.example.invalid"
	hit.Subject = "Quarterly Needle"
	hit.PlainFallback = "contains the needleword"
	hit.IsUnread = true
	hit.IsStarred = true
	hit.Attachments = []AttachmentRef{{Filename: "report.pdf", SizeBytes: 10}}
	putThreadMessage(t, s, hit)

	miss := threadTestMessage("miss", "inbox", 2000)
	miss.SenderName = "Bob Builder"
	miss.SenderEmail = "bob@corp.example.invalid"
	miss.Subject = "Other thing"
	putThreadMessage(t, s, miss)

	deleted := threadTestMessage("gone", "inbox", 3000)
	deleted.SenderEmail = "alice@corp.example.invalid"
	deleted.Subject = "Quarterly Needle (old)"
	deleted.ServerDeletedAt = "2024-01-01T00:00:00.000000000Z"
	putThreadMessage(t, s, deleted)

	base := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	cases := []struct {
		name   string
		mutate func(q *ThreadQuery)
		want   []string
	}{
		{"query fts", func(q *ThreadQuery) { q.Query = "needleword" }, []string{"hit"}},
		{"sender substring case-insensitive", func(q *ThreadQuery) { q.Sender = "ALICE@CORP" }, []string{"gone", "hit"}},
		{"subject substring", func(q *ThreadQuery) { q.Subject = "quarterly needle" }, []string{"gone", "hit"}},
		{"unread only", func(q *ThreadQuery) { q.UnreadOnly = true }, []string{"hit"}},
		{"starred only", func(q *ThreadQuery) { q.StarredOnly = true }, []string{"hit"}},
		{"has attachment", func(q *ThreadQuery) { q.HasAttachment = true }, []string{"hit"}},
		{"server_state live", func(q *ThreadQuery) { q.ServerState = "live" }, []string{"miss", "hit"}},
		{"server_state deleted", func(q *ThreadQuery) { q.ServerState = "deleted_on_server" }, []string{"gone"}},
		{"ai_allowed without opt-in denies", func(q *ThreadQuery) { q.AIAllowedOnly = true }, []string{}},
		{"ai_allowed with opt-in passes", func(q *ThreadQuery) {
			q.AIAllowedOnly = true
			q.FolderAgentOptIn = true
		}, []string{"gone", "miss", "hit"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := base
			tc.mutate(&q)
			got := listThreadIDs(t, s, q)
			if !equalStrings(got, tc.want) {
				t.Fatalf("threads = %v, want %v", got, tc.want)
			}
		})
	}

	bad := base
	bad.ServerState = "archived"
	if _, err := s.ListThreads(ctx, bad); !errors.Is(err, ErrInvalidThreadQuery) {
		t.Fatalf("bad server_state err = %v, want ErrInvalidThreadQuery", err)
	}
	_ = ctx
}

func TestThreadListSortAndCursor(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// t-old: latest 1000, size 30. t-mid: latest 2000, size 10.
	// t-new: latest 3000, size 20 (two messages).
	old := threadTestMessage("old-1", "inbox", 1000)
	old.ThreadRootID = "t-old"
	old.SizeBytes = 30
	putThreadMessage(t, s, old)
	mid := threadTestMessage("mid-1", "inbox", 2000)
	mid.ThreadRootID = "t-mid"
	mid.SizeBytes = 10
	putThreadMessage(t, s, mid)
	newA := threadTestMessage("new-1", "inbox", 2500)
	newA.ThreadRootID = "t-new"
	newA.SizeBytes = 10
	newB := threadTestMessage("new-2", "inbox", 3000)
	newB.ThreadRootID = "t-new"
	newB.SizeBytes = 10
	putThreadMessage(t, s, newA)
	putThreadMessage(t, s, newB)

	base := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox", Limit: 2}

	// Date desc paging: [t-new, t-mid] then [t-old], no overlap.
	page, err := s.ListThreads(ctx, base)
	if err != nil {
		t.Fatalf("ListThreads date desc: %v", err)
	}
	if got := threadIDs(page); !equalStrings(got, []string{"t-new", "t-mid"}) || page.NextCursor == "" {
		t.Fatalf("date desc page1 = %v cursor=%q", got, page.NextCursor)
	}
	next := base
	next.Cursor = page.NextCursor
	page2, err := s.ListThreads(ctx, next)
	if err != nil {
		t.Fatalf("ListThreads date desc page2: %v", err)
	}
	if got := threadIDs(page2); !equalStrings(got, []string{"t-old"}) || page2.NextCursor != "" {
		t.Fatalf("date desc page2 = %v cursor=%q", got, page2.NextCursor)
	}

	// Date asc reverses.
	asc := base
	asc.SortDir = "asc"
	asc.Limit = 10
	if got := listThreadIDs(t, s, asc); !equalStrings(got, []string{"t-old", "t-mid", "t-new"}) {
		t.Fatalf("date asc = %v", got)
	}

	// Size asc: t-mid(10) < t-new(20) < t-old(30); cursor resumes cleanly.
	size := base
	size.SortBy = "size"
	size.SortDir = "asc"
	sizePage, err := s.ListThreads(ctx, size)
	if err != nil {
		t.Fatalf("ListThreads size asc: %v", err)
	}
	if got := threadIDs(sizePage); !equalStrings(got, []string{"t-mid", "t-new"}) || sizePage.NextCursor == "" {
		t.Fatalf("size asc page1 = %v cursor=%q", got, sizePage.NextCursor)
	}
	sizeNext := size
	sizeNext.Cursor = sizePage.NextCursor
	sizePage2, err := s.ListThreads(ctx, sizeNext)
	if err != nil {
		t.Fatalf("ListThreads size asc page2: %v", err)
	}
	if got := threadIDs(sizePage2); !equalStrings(got, []string{"t-old"}) {
		t.Fatalf("size asc page2 = %v", got)
	}

	// A date cursor reused under size sort is invalid, as is garbage.
	wrongSort := base
	wrongSort.SortBy = "size"
	wrongSort.Cursor = page.NextCursor
	if _, err := s.ListThreads(ctx, wrongSort); !errors.Is(err, ErrInvalidThreadCursor) {
		t.Fatalf("cross-sort cursor err = %v, want ErrInvalidThreadCursor", err)
	}
	garbage := base
	garbage.Cursor = "not-a-cursor"
	if _, err := s.ListThreads(ctx, garbage); !errors.Is(err, ErrInvalidThreadCursor) {
		t.Fatalf("garbage cursor err = %v, want ErrInvalidThreadCursor", err)
	}
}

func TestThreadDetailWithinScopeSorted(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Thread t1 in inbox: c3(read, latest) <- c2(unread) <- c1 root shape
	// exercised through thread_root_id on two rows and a chain onto one.
	c1 := threadTestMessage("c1", "inbox", 1000)
	c1.ThreadRootID = "t1"
	c1.BodyHTMLSanitized = "<p>first</p>"
	c2 := threadTestMessage("c2", "inbox", 2000)
	c2.InReplyTo = "c1"
	c2.IsUnread = true
	c3 := threadTestMessage("c3", "inbox", 3000)
	c3.ThreadRootID = "t1"
	c3.InReplyTo = "c2"
	putThreadMessage(t, s, c1)
	putThreadMessage(t, s, c2)
	putThreadMessage(t, s, c3)

	// Same stored root in another folder must not leak into inbox detail.
	other := threadTestMessage("c9", "archive", 1500)
	other.ThreadRootID = "t1"
	putThreadMessage(t, s, other)

	q := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	msgs, err := s.GetThreadMessages(ctx, q, "t1")
	if err != nil {
		t.Fatalf("GetThreadMessages: %v", err)
	}
	var ids []string
	for _, m := range msgs {
		ids = append(ids, m.ExtMsgID)
	}
	if !equalStrings(ids, []string{"c1", "c2", "c3"}) {
		t.Fatalf("detail ids = %v, want oldest-first c1,c2,c3", ids)
	}
	if msgs[0].BodyHTMLSanitized != "<p>first</p>" {
		t.Fatalf("detail must carry full rows, first = %+v", msgs[0])
	}

	// Same requested filter scope: unread-only detail keeps only c2.
	unreadQ := q
	unreadQ.UnreadOnly = true
	unreadMsgs, err := s.GetThreadMessages(ctx, unreadQ, "t1")
	if err != nil || len(unreadMsgs) != 1 || unreadMsgs[0].ExtMsgID != "c2" {
		t.Fatalf("unread detail = %+v, %v", unreadMsgs, err)
	}

	// Unknown thread: empty, non-nil.
	empty, err := s.GetThreadMessages(ctx, q, "no-such-thread")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("unknown thread detail = %+v, %v", empty, err)
	}
	// AI gate fail-closed on detail too.
	aiQ := q
	aiQ.AIAllowedOnly = true
	denied, err := s.GetThreadMessages(ctx, aiQ, "t1")
	if err != nil || len(denied) != 0 {
		t.Fatalf("ai-denied detail = %+v, %v", denied, err)
	}
}

func TestThreadListScopeIsolationAndOpaqueIDs(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Parent exists only in another workspace: the walk must not cross,
	// so the child roots at the missing-in-scope parent ID itself.
	parentElsewhere := threadTestMessage("parent", "inbox", 1000)
	parentElsewhere.WorkspaceExtID = "w2"
	parentElsewhere.ThreadRootID = "root-w2"
	putThreadMessage(t, s, parentElsewhere)
	child := threadTestMessage("child", "inbox", 2000)
	child.InReplyTo = "parent"
	putThreadMessage(t, s, child)

	// Opaque folder ID with surrounding space is its own folder.
	spaced := threadTestMessage(" spaced-msg ", " inbox", 3000)
	putThreadMessage(t, s, spaced)

	page, err := s.ListThreads(ctx, ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"})
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	if len(page.Threads) != 1 || page.Threads[0].ThreadID != "parent" {
		t.Fatalf("threads = %+v, want single missing-parent thread %q", page.Threads, "parent")
	}
	spacedPage, err := s.ListThreads(ctx, ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: " inbox"})
	if err != nil || len(spacedPage.Threads) != 1 || spacedPage.Threads[0].ThreadID != " spaced-msg " {
		t.Fatalf("spaced folder threads = %+v, %v", spacedPage.Threads, err)
	}
}

func TestSourceFoldersByReplyLookup(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	root := threadTestMessage("root", "inbox", 1000)
	root.ThreadRootID = "rt-1"
	putThreadMessage(t, s, root)
	replySent := threadTestMessage("reply-sent", "sent", 2000)
	replySent.ThreadRootID = "rt-1"
	replySent.InReplyTo = "root"
	putThreadMessage(t, s, replySent)
	plain := threadTestMessage("plain", "archive", 3000)
	putThreadMessage(t, s, plain)

	// Reply to the sent copy inside a stored thread: both folders.
	folders, err := s.SourceFoldersByReply(ctx, "p1", "w1", "reply-sent", "rt-1")
	if err != nil {
		t.Fatalf("SourceFoldersByReply: %v", err)
	}
	if len(folders) != 2 || folders[0].FolderExtID != "inbox" || folders[1].FolderExtID != "sent" {
		t.Fatalf("folders = %+v, want inbox+sent sorted", folders)
	}
	// Parent only.
	folders, err = s.SourceFoldersByReply(ctx, "p1", "w1", "plain", "")
	if err != nil || len(folders) != 1 || folders[0].FolderExtID != "archive" {
		t.Fatalf("parent-only folders = %+v, %v", folders, err)
	}
	// Unknown sources fail closed: neither reference resolves, so an
	// empty folder set would be indistinguishable from a trusted deny.
	if _, err := s.SourceFoldersByReply(ctx, "p1", "w1", "ghost", "ghost-thread"); !errors.Is(err, ErrInvalidThreadQuery) {
		t.Fatalf("ghost refs err = %v, want ErrInvalidThreadQuery", err)
	}
	// Neither reference: caller error.
	if _, err := s.SourceFoldersByReply(ctx, "p1", "w1", "", ""); !errors.Is(err, ErrInvalidThreadQuery) {
		t.Fatalf("empty reply refs err = %v, want ErrInvalidThreadQuery", err)
	}
}

// TestThreadListLargeFolderMixedPaging exercises SQL aggregate/order/
// LIMIT paging over a larger folder mixing singleton (parentless),
// explicit-root, and linked fallback threads: every thread must appear
// exactly once across cursor pages, in both date and size order, with
// fallback members merged into their root's summary.
func TestThreadListLargeFolderMixedPaging(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	const singletons = 240
	for i := 0; i < singletons; i++ {
		id := fmt.Sprintf("s-%03d", i)
		putThreadMessage(t, s, threadTestMessage(id, "inbox", int64(1000+i*1000)))
	}
	// Explicit thread: 3 rows, latest above every singleton.
	for j, id := range []string{"exp-1", "exp-2", "exp-3"} {
		m := threadTestMessage(id, "inbox", int64(241000+j*10))
		m.ThreadRootID = "exp-thread"
		putThreadMessage(t, s, m)
	}
	// Fallback thread: singleton root plus two linked replies in-folder.
	putThreadMessage(t, s, threadTestMessage("fb-root", "inbox", 240500))
	fb1 := threadTestMessage("fb-1", "inbox", 240600)
	fb1.InReplyTo = "fb-root"
	fb1.IsUnread = true
	putThreadMessage(t, s, fb1)
	fb2 := threadTestMessage("fb-2", "inbox", 242000)
	fb2.InReplyTo = "fb-1"
	fb2.MailMetaJSON = refsJSON("fb-root", "fb-1")
	putThreadMessage(t, s, fb2)
	// Unrelated linked orphans naming a missing parent in-folder.
	o1 := threadTestMessage("orphan-1", "inbox", 243000)
	o1.InReplyTo = "ghost-parent"
	putThreadMessage(t, s, o1)

	q := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox", Limit: 7}
	var got []string
	byID := map[string]ThreadSummary{}
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 1000 {
			t.Fatalf("pagination did not terminate after %d threads", len(got))
		}
		pageQ := q
		pageQ.Cursor = cursor
		page, err := s.ListThreads(ctx, pageQ)
		if err != nil {
			t.Fatalf("ListThreads page %d: %v", pages, err)
		}
		for _, summary := range page.Threads {
			if _, dup := byID[summary.ThreadID]; dup {
				t.Fatalf("thread %q returned twice", summary.ThreadID)
			}
			byID[summary.ThreadID] = summary
			got = append(got, summary.ThreadID)
		}
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	// Date desc: ghost-parent (243000) > fb-root (242000) > exp-thread
	// (241020) > s-239 ... s-000; 240 singletons + 3 grouped threads.
	want := []string{"ghost-parent", "fb-root", "exp-thread"}
	for i := singletons - 1; i >= 0; i-- {
		want = append(want, fmt.Sprintf("s-%03d", i))
	}
	if !equalStrings(got, want) {
		t.Fatalf("date desc pages = %v..., want %v... (len got %d want %d)", got[:min(6, len(got))], want[:6], len(got), len(want))
	}
	if fb := byID["fb-root"]; fb.MessageCount != 3 || fb.UnreadCount != 1 || fb.Subject != fb2.Subject {
		t.Fatalf("fallback summary = %+v, want merged 3-message thread rooted at fb-root", fb)
	}
	if exp := byID["exp-thread"]; exp.MessageCount != 3 || exp.Subject != "Subject exp-3" {
		t.Fatalf("explicit summary = %+v", exp)
	}
	if orphan := byID["ghost-parent"]; orphan.MessageCount != 1 {
		t.Fatalf("orphan summary = %+v", orphan)
	}
	fbMsgs, err := s.GetThreadMessages(ctx, ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}, "fb-root")
	if err != nil || len(fbMsgs) != 3 || fbMsgs[0].ExtMsgID != "fb-root" || fbMsgs[2].ExtMsgID != "fb-2" {
		t.Fatalf("fb-root detail = %+v, %v; want root plus linked replies oldest-first", fbMsgs, err)
	}

	// Size asc pages: all size-10 threads by thread ID, then the two
	// size-30 grouped threads (exp-thread < fb-root).
	sizeQ := q
	sizeQ.SortBy = "size"
	sizeQ.SortDir = "asc"
	sizeQ.Limit = 11
	var gotSize []string
	cursor = ""
	for pages := 0; ; pages++ {
		if pages > 1000 {
			t.Fatalf("size pagination did not terminate")
		}
		pageQ := sizeQ
		pageQ.Cursor = cursor
		page, err := s.ListThreads(ctx, pageQ)
		if err != nil {
			t.Fatalf("ListThreads size page %d: %v", pages, err)
		}
		gotSize = append(gotSize, threadIDs(page)...)
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	if len(gotSize) != len(want) || gotSize[len(gotSize)-2] != "exp-thread" || gotSize[len(gotSize)-1] != "fb-root" {
		t.Fatalf("size asc tail = %v (len %d), want exp-thread, fb-root last", gotSize[max(0, len(gotSize)-4):], len(gotSize))
	}
	// The size-10 group orders by thread ID asc: ghost-parent first.
	if gotSize[0] != "ghost-parent" {
		t.Fatalf("size asc head = %v", gotSize[:4])
	}
}

// TestThreadDetailLinkedOnlyAndMissingRoot verifies detail expansion
// follows reverse fallback edges anchored at the requested thread
// (through other-folder intermediates and explicit members) and never
// pulls in unrelated fallback threads sharing the folder, and that a
// missing-parent root resolves as a thread of its own.
func TestThreadDetailLinkedOnlyAndMissingRoot(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Explicit member in inbox; fallback intermediate in archive;
	// fallback leaf back in inbox resolving through both.
	first := threadTestMessage("tgt-1", "inbox", 1000)
	first.ThreadRootID = "tgt"
	putThreadMessage(t, s, first)
	mid := threadTestMessage("tgt-mid", "archive", 2000)
	mid.InReplyTo = "tgt-1"
	putThreadMessage(t, s, mid)
	leaf := threadTestMessage("tgt-2", "inbox", 3000)
	leaf.InReplyTo = "tgt-mid"
	putThreadMessage(t, s, leaf)

	// Unrelated fallback noise in the same folder.
	for i := 0; i < 40; i++ {
		noise := threadTestMessage(fmt.Sprintf("noise-%02d", i), "inbox", int64(5000+i))
		noise.InReplyTo = "noise-root-missing"
		putThreadMessage(t, s, noise)
	}

	q := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	msgs, err := s.GetThreadMessages(ctx, q, "tgt")
	if err != nil {
		t.Fatalf("GetThreadMessages tgt: %v", err)
	}
	var ids []string
	for _, m := range msgs {
		ids = append(ids, m.ExtMsgID)
	}
	if !equalStrings(ids, []string{"tgt-1", "tgt-2"}) {
		t.Fatalf("tgt detail ids = %v, want inbox members only via archive intermediate", ids)
	}

	// Missing-parent root: orphans naming it form the thread; the
	// inbox scope keeps only the inbox orphan.
	msgs, err = s.GetThreadMessages(ctx, q, "noise-root-missing")
	if err != nil || len(msgs) != 40 {
		t.Fatalf("missing-root detail = %d msgs, %v; want 40 inbox orphans", len(msgs), err)
	}
}

// TestThreadListRepresentativeIsRankedLatest pins the ranked-summary
// contract: the representative is the message ranked first by
// (canonical sort key DESC, message ID DESC) — not the row carrying
// the largest sent_at — and LatestSentAt describes that same row even
// when other members were sent later but sort earlier.
func TestThreadListRepresentativeIsRankedLatest(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Same canonical sort key as rep-b but a smaller message ID, and
	// the latest sent_at in the thread: must not become representative.
	repA := threadTestMessage("rep-a", "inbox", 5000)
	repA.ThreadRootID = "rep-thread"
	repA.SentAt = formatArchiveTime(time.UnixMilli(9000).UTC())
	putThreadMessage(t, s, repA)
	// Ranked latest: same sort key, greater ID. Its sent_at is neither
	// the thread maximum nor the minimum.
	repB := threadTestMessage("rep-b", "inbox", 5000)
	repB.ThreadRootID = "rep-thread"
	repB.SentAt = formatArchiveTime(time.UnixMilli(6000).UTC())
	putThreadMessage(t, s, repB)
	// Older sort key, latest sent_at overall: an independent
	// MAX(sent_at) would wrongly surface this row's timestamp.
	repC := threadTestMessage("rep-c", "inbox", 4000)
	repC.ThreadRootID = "rep-thread"
	repC.SentAt = formatArchiveTime(time.UnixMilli(9500).UTC())
	putThreadMessage(t, s, repC)

	page, err := s.ListThreads(ctx, ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"})
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	if len(page.Threads) != 1 {
		t.Fatalf("threads = %+v, want the single rep-thread summary", page.Threads)
	}
	summary := page.Threads[0]
	if summary.ThreadID != "rep-thread" || summary.MessageCount != 3 ||
		summary.Subject != repB.Subject || summary.SenderEmail != repB.SenderEmail ||
		summary.LatestSortKeyText != repB.SortKeyText || summary.LatestSentAt != repB.SentAt {
		t.Fatalf("representative summary = %+v, want rep-b fields (subject %q, sent_at %q)", summary, repB.Subject, repB.SentAt)
	}
}

// TestThreadSummaryLatestStarredAndServerState pins the thread-any
// summary derivation: LatestExtMsgID names the ranked-latest
// (representative) message, IsStarred is MAX over the matching rows so
// a starred middle message stars the thread even when the latest is
// unstarred, and ServerState is deleted_on_server only when every
// matching message is deleted on the server.
func TestThreadSummaryLatestStarredAndServerState(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	deletedAt := "2024-01-01T00:00:00.000000000Z"

	// a2 is the starred middle message; a3 is latest and unstarred.
	a1 := threadTestMessage("a1", "inbox", 1000)
	a1.ThreadRootID = "star-thread"
	putThreadMessage(t, s, a1)
	a2 := threadTestMessage("a2", "inbox", 2000)
	a2.ThreadRootID = "star-thread"
	a2.IsStarred = true
	putThreadMessage(t, s, a2)
	a3 := threadTestMessage("a3", "inbox", 3000)
	a3.ThreadRootID = "star-thread"
	putThreadMessage(t, s, a3)

	// Every matching message deleted on the server.
	d1 := threadTestMessage("d1", "inbox", 4000)
	d1.ThreadRootID = "gone-thread"
	d1.ServerDeletedAt = deletedAt
	putThreadMessage(t, s, d1)
	d2 := threadTestMessage("d2", "inbox", 5000)
	d2.ThreadRootID = "gone-thread"
	d2.IsStarred = true
	d2.ServerDeletedAt = deletedAt
	putThreadMessage(t, s, d2)

	// Mixed: oldest deleted, latest live.
	m1 := threadTestMessage("m1", "inbox", 6000)
	m1.ThreadRootID = "mixed-thread"
	m1.ServerDeletedAt = deletedAt
	putThreadMessage(t, s, m1)
	m2 := threadTestMessage("m2", "inbox", 7000)
	m2.ThreadRootID = "mixed-thread"
	putThreadMessage(t, s, m2)

	page, err := s.ListThreads(ctx, ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox", Limit: 100})
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	byID := map[string]ThreadSummary{}
	for _, summary := range page.Threads {
		byID[summary.ThreadID] = summary
	}
	if len(byID) != 3 {
		t.Fatalf("threads = %+v, want star/gone/mixed", page.Threads)
	}
	star := byID["star-thread"]
	if star.LatestExtMsgID != "a3" || !star.IsStarred || star.ServerState != ServerStateLive {
		t.Fatalf("star summary = %+v, want latest a3, thread-any starred, live", star)
	}
	gone := byID["gone-thread"]
	if gone.LatestExtMsgID != "d2" || !gone.IsStarred || gone.ServerState != ServerStateDeleted {
		t.Fatalf("gone summary = %+v, want latest d2, starred, deleted_on_server", gone)
	}
	mixed := byID["mixed-thread"]
	if mixed.LatestExtMsgID != "m2" || mixed.IsStarred || mixed.ServerState != ServerStateLive {
		t.Fatalf("mixed summary = %+v, want latest m2, unstarred, live (not all deleted)", mixed)
	}

	// With a deleted-only filter the matching set of the mixed thread
	// is its single deleted message, so it reads deleted_on_server.
	page, err = s.ListThreads(ctx, ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox", ServerState: ServerStateDeleted})
	if err != nil {
		t.Fatalf("ListThreads deleted-only: %v", err)
	}
	byID = map[string]ThreadSummary{}
	for _, summary := range page.Threads {
		byID[summary.ThreadID] = summary
	}
	if got := byID["mixed-thread"]; got.MessageCount != 1 || got.LatestExtMsgID != "m1" || got.ServerState != ServerStateDeleted {
		t.Fatalf("deleted-filtered mixed summary = %+v, want m1-only deleted_on_server", got)
	}
	if _, present := byID["star-thread"]; present {
		t.Fatalf("deleted filter leaked the all-live star thread: %+v", page.Threads)
	}
}

// TestThreadFallbackTempMapPreservesDurableNamesake proves every
// fallback-map reference is temp.-qualified: a durable table named
// mail_thread_fallback_map in the archive file survives ListThreads,
// GetThreadMessages and SourceFoldersByReply (each of which drops and
// recreates its temp mapping) with its rows intact, while the scoped
// results stay correct.
func TestThreadFallbackTempMapPreservesDurableNamesake(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.db.ExecContext(ctx, `CREATE TABLE mail_thread_fallback_map (note TEXT NOT NULL)`); err != nil {
		t.Fatalf("create durable namesake: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO mail_thread_fallback_map (note) VALUES ('durable-sentinel')`); err != nil {
		t.Fatalf("seed durable namesake: %v", err)
	}
	assertDurableNamesake := func(stage string) {
		t.Helper()
		var note string
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(note), '') FROM mail_thread_fallback_map`).Scan(&count, &note); err != nil {
			t.Fatalf("%s: durable namesake unreadable (dropped?): %v", stage, err)
		}
		if count != 1 || note != "durable-sentinel" {
			t.Fatalf("%s: durable namesake = %d rows/%q, want the untouched sentinel", stage, count, note)
		}
	}

	putThreadMessage(t, s, threadTestMessage("ns-root", "inbox", 1000))
	reply := threadTestMessage("ns-reply", "inbox", 2000)
	reply.InReplyTo = "ns-root"
	putThreadMessage(t, s, reply)
	explicit := threadTestMessage("ns-explicit", "archive", 3000)
	explicit.ThreadRootID = "ns-root"
	putThreadMessage(t, s, explicit)

	q := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	if got := listThreadIDs(t, s, q); !equalStrings(got, []string{"ns-root"}) {
		t.Fatalf("ListThreads ids = %v, want [ns-root]", got)
	}
	assertDurableNamesake("after ListThreads")

	msgs, err := s.GetThreadMessages(ctx, q, "ns-root")
	if err != nil {
		t.Fatalf("GetThreadMessages: %v", err)
	}
	if len(msgs) != 2 || msgs[0].ExtMsgID != "ns-root" || msgs[1].ExtMsgID != "ns-reply" {
		t.Fatalf("detail = %+v, want inbox ns-root + ns-reply", msgs)
	}
	assertDurableNamesake("after GetThreadMessages")

	wantSourceFolders(t, s, "ns-root", "", []string{"archive", "inbox"})
	assertDurableNamesake("after SourceFoldersByReply")
}

func TestThreadListRecipientAndParticipantFilters(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	seed := func(id, folder string, sortMS int64, fn func(*Message)) {
		m := threadTestMessage(id, folder, sortMS)
		m.SenderName = "Bob Builder"
		m.SenderEmail = "bob@corp.invalid"
		m.SenderExtID = "u-bob"
		if fn != nil {
			fn(&m)
		}
		putThreadMessage(t, s, m)
	}

	seed("struct-to", "inbox", 1000, func(m *Message) {
		m.MailMetaJSON = `{"to":["Alice <Alice@Corp.Invalid>"],"cc":["Carol@Corp.Invalid"]}`
		m.RecipientsText = "Alice <Alice@Corp.Invalid>, Carol@Corp.Invalid"
	})
	seed("struct-cc-only", "inbox", 2000, func(m *Message) {
		m.MailMetaJSON = `{"cc":["Dave@Corp.Invalid"]}`
		m.RecipientsText = "Dave@Corp.Invalid"
	})
	seed("struct-bcc-only", "inbox", 3000, func(m *Message) {
		m.MailMetaJSON = `{"bcc":["Eve@Corp.Invalid"]}`
		m.RecipientsText = "Eve@Corp.Invalid"
	})
	seed("struct-to-with-bcc", "inbox", 4000, func(m *Message) {
		m.MailMetaJSON = `{"to":["Frank@Corp.Invalid"],"bcc":["Ghost@Corp.Invalid"]}`
		m.RecipientsText = "Frank@Corp.Invalid, Ghost@Corp.Invalid"
	})
	seed("struct-cc-with-bcc", "inbox", 4500, func(m *Message) {
		m.MailMetaJSON = `{"cc":["Ivy@Corp.Invalid"],"bcc":["Mallory@Corp.Invalid"]}`
		m.RecipientsText = "Ivy@Corp.Invalid, Mallory@Corp.Invalid"
	})
	seed("legacy-empty-obj", "inbox", 5000, func(m *Message) {
		m.MailMetaJSON = `{}`
		m.RecipientsText = "LegacyOne@Corp.Invalid"
	})
	seed("legacy-missing-to", "inbox", 6000, func(m *Message) {
		m.MailMetaJSON = `{"subject":"No to key"}`
		m.RecipientsText = "LegacyTwo@Corp.Invalid"
	})
	seed("legacy-null-to", "inbox", 7000, func(m *Message) {
		m.MailMetaJSON = `{"to":null}`
		m.RecipientsText = "LegacyThree@Corp.Invalid"
	})
	seed("sender-only", "inbox", 8000, func(m *Message) {
		m.SenderName = "Heidi Sender"
		m.SenderEmail = "heidi@corp.invalid"
		m.SenderExtID = "u-heidi-99"
		m.MailMetaJSON = `{"to":["Zoe@Corp.Invalid"]}`
		m.RecipientsText = "Zoe@Corp.Invalid"
	})
	seed("struct-to-non-string", "inbox", 9000, func(m *Message) {
		m.MailMetaJSON = `{"to":["Grace@Corp.Invalid",123,{"email":"hidden@corp.invalid"},true]}`
		m.RecipientsText = "Grace@Corp.Invalid"
	})
	// Cross-folder row must never appear in inbox queries.
	seed("other-folder", "archive", 9500, func(m *Message) {
		m.MailMetaJSON = `{"to":["Alice@Corp.Invalid"]}`
		m.RecipientsText = "Alice@Corp.Invalid"
	})

	// Multi-message thread where only one message matches Alice (and is unread).
	seed("mt-1", "inbox", 10000, func(m *Message) {
		m.ThreadRootID = "mt"
		m.IsUnread = true
		m.MailMetaJSON = `{"to":["Alice@Corp.Invalid"]}`
		m.RecipientsText = "Alice@Corp.Invalid"
	})
	seed("mt-2", "inbox", 11000, func(m *Message) {
		m.ThreadRootID = "mt"
		m.IsUnread = false
		m.MailMetaJSON = `{"to":["Zoe@Corp.Invalid"]}`
		m.RecipientsText = "Zoe@Corp.Invalid"
	})

	base := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	cases := []struct {
		name   string
		mutate func(q *ThreadQuery)
		want   []string
	}{
		{"to structured mixed case", func(q *ThreadQuery) { q.To = "ALICE@corp" }, []string{"mt", "struct-to"}},
		{"to does not match structured cc-only", func(q *ThreadQuery) { q.To = "dave" }, []string{}},
		{"to does not match structured bcc-only", func(q *ThreadQuery) { q.To = "eve" }, []string{}},
		{"to does not match bcc alongside to", func(q *ThreadQuery) { q.To = "ghost" }, []string{}},
		{"to matches structured to alongside bcc", func(q *ThreadQuery) { q.To = "FRANK" }, []string{"struct-to-with-bcc"}},
		{"to does not match bcc alongside cc", func(q *ThreadQuery) { q.To = "mallory" }, []string{}},
		{"to legacy empty object fallback", func(q *ThreadQuery) { q.To = "legacyone" }, []string{"legacy-empty-obj"}},
		{"to legacy missing to fallback", func(q *ThreadQuery) { q.To = "LEGACYtwo" }, []string{"legacy-missing-to"}},
		{"to legacy null to fallback", func(q *ThreadQuery) { q.To = "legacyTHREE" }, []string{"legacy-null-to"}},
		{"to ignores non-string json_each values", func(q *ThreadQuery) { q.To = "hidden" }, []string{}},
		{"to ignores numeric json_each values", func(q *ThreadQuery) { q.To = "123" }, []string{}},
		{"to ignores boolean json_each values", func(q *ThreadQuery) { q.To = "true" }, []string{}},
		{"to matches string beside non-string values", func(q *ThreadQuery) { q.To = "GRACE" }, []string{"struct-to-non-string"}},
		{"cc structured mixed case", func(q *ThreadQuery) { q.Cc = "CAROL" }, []string{"struct-to"}},
		{"cc structured cc-only", func(q *ThreadQuery) { q.Cc = "dave@corp" }, []string{"struct-cc-only"}},
		{"cc structured cc alongside bcc", func(q *ThreadQuery) { q.Cc = "IVY" }, []string{"struct-cc-with-bcc"}},
		{"cc never matches bcc", func(q *ThreadQuery) { q.Cc = "mallory" }, []string{}},
		{"cc never matches bcc-only", func(q *ThreadQuery) { q.Cc = "eve" }, []string{}},
		{"cc has no legacy fallback empty object", func(q *ThreadQuery) { q.Cc = "legacyone" }, []string{}},
		{"cc has no legacy fallback missing to", func(q *ThreadQuery) { q.Cc = "legacytwo" }, []string{}},
		{"cc has no legacy fallback null to", func(q *ThreadQuery) { q.Cc = "legacythree" }, []string{}},
		{"participant matches sender name", func(q *ThreadQuery) { q.Participant = "HEIDI sender" }, []string{"sender-only"}},
		{"participant matches sender ext id", func(q *ThreadQuery) { q.Participant = "u-HEIDI-99" }, []string{"sender-only"}},
		{"participant matches structured to", func(q *ThreadQuery) { q.Participant = "frank" }, []string{"struct-to-with-bcc"}},
		{"participant matches structured cc", func(q *ThreadQuery) { q.Participant = "DAVE" }, []string{"struct-cc-only"}},
		{"participant matches structured cc beside bcc", func(q *ThreadQuery) { q.Participant = "ivy" }, []string{"struct-cc-with-bcc"}},
		{"participant never matches bcc-only", func(q *ThreadQuery) { q.Participant = "eve" }, []string{}},
		{"participant never matches bcc beside to", func(q *ThreadQuery) { q.Participant = "ghost" }, []string{}},
		{"participant never matches bcc beside cc", func(q *ThreadQuery) { q.Participant = "mallory" }, []string{}},
		{"participant legacy empty object fallback", func(q *ThreadQuery) { q.Participant = "LEGACYONE" }, []string{"legacy-empty-obj"}},
		{"participant legacy missing to fallback", func(q *ThreadQuery) { q.Participant = "legacytwo" }, []string{"legacy-missing-to"}},
		{"participant legacy null to fallback", func(q *ThreadQuery) { q.Participant = "legacythree" }, []string{"legacy-null-to"}},
		{"to combined with unread_only", func(q *ThreadQuery) {
			q.To = "alice"
			q.UnreadOnly = true
		}, []string{"mt"}},
		{"participant combined with subject", func(q *ThreadQuery) {
			q.Participant = "alice"
			q.Subject = "struct-to"
		}, []string{"struct-to"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := base
			tc.mutate(&q)
			got := listThreadIDs(t, s, q)
			if !equalStrings(got, tc.want) {
				t.Fatalf("threads = %v, want %v", got, tc.want)
			}
		})
	}

	// Thread detail must agree with the list predicate on multi-message threads.
	detailQ := base
	detailQ.To = "alice"
	list := listThreadIDs(t, s, detailQ)
	if !equalStrings(list, []string{"mt", "struct-to"}) {
		t.Fatalf("list = %v, want [mt struct-to]", list)
	}
	mtMsgs, err := s.GetThreadMessages(ctx, detailQ, "mt")
	if err != nil || len(mtMsgs) != 1 || mtMsgs[0].ExtMsgID != "mt-1" {
		t.Fatalf("detail mt with to=alice = %+v, %v; want [mt-1]", mtMsgs, err)
	}
	ccQ := base
	ccQ.Cc = "carol"
	ccMsgs, err := s.GetThreadMessages(ctx, ccQ, "struct-to")
	if err != nil || len(ccMsgs) != 1 || ccMsgs[0].ExtMsgID != "struct-to" {
		t.Fatalf("detail struct-to with cc=carol = %+v, %v", ccMsgs, err)
	}
	bccQ := base
	bccQ.Participant = "eve"
	bccMsgs, err := s.GetThreadMessages(ctx, bccQ, "struct-bcc-only")
	if err != nil || len(bccMsgs) != 0 {
		t.Fatalf("detail struct-bcc-only with participant=eve = %+v, %v; want empty", bccMsgs, err)
	}
}
