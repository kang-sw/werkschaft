package wsmailarchive

import (
	"context"
	"errors"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

func getThreadMessage(t *testing.T, s *Store, pluginID, workspaceID, extMsgID string) Message {
	t.Helper()
	m, found, err := s.GetMessage(context.Background(), pluginID, workspaceID, extMsgID)
	if err != nil || !found {
		t.Fatalf("GetMessage %s/%s/%s found=%v err=%v", pluginID, workspaceID, extMsgID, found, err)
	}
	return m
}

func TestTriageMarkReadStarScopeAndLiveOnly(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	unread := threadTestMessage("u1", "inbox", 1000)
	unread.IsUnread = true
	read := threadTestMessage("r1", "inbox", 2000)
	putThreadMessage(t, s, unread)
	putThreadMessage(t, s, read)
	otherWS := threadTestMessage("u1", "inbox", 3000)
	otherWS.WorkspaceExtID = "w2"
	otherWS.IsUnread = true
	putThreadMessage(t, s, otherWS)
	deleted := threadTestMessage("d1", "inbox", 4000)
	deleted.IsUnread = true
	deleted.ServerDeletedAt = "2024-01-01T00:00:00.000000000Z"
	putThreadMessage(t, s, deleted)

	// Mark-read (explicit unread=false): already-read r1 is requested
	// but not rewritten; deleted_on_server d1 is not live and untouched.
	res, err := s.BulkTriage(ctx, TriageRequest{
		Action: TriageMarkRead, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"u1", "r1", "d1", "u1"}, Unread: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("BulkTriage mark_read: %v", err)
	}
	if res.Affected != 1 || res.Requested != 3 {
		t.Fatalf("mark_read result = %+v, want affected=1 requested=3 (deduped)", res)
	}
	if got := getThreadMessage(t, s, "p1", "w1", "u1"); got.IsUnread {
		t.Fatalf("u1 still unread: %+v", got)
	}
	if got := getThreadMessage(t, s, "p1", "w2", "u1"); !got.IsUnread {
		t.Fatalf("other-workspace u1 must stay unread: %+v", got)
	}
	if got := getThreadMessage(t, s, "p1", "w1", "d1"); !got.IsUnread || got.ServerState != ServerStateDeleted {
		t.Fatalf("deleted row must be untouched by triage: %+v", got)
	}

	// Folder-scoped star: u1 is in inbox, so an archive-scoped request misses.
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageStar, PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "archive",
		ExtMsgIDs: []string{"u1"}, Starred: boolPtr(true),
	})
	if err != nil || res.Affected != 0 {
		t.Fatalf("folder-scoped star = %+v, %v, want 0 affected", res, err)
	}
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageStar, PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox",
		ExtMsgIDs: []string{"u1"}, Starred: boolPtr(true),
	})
	if err != nil || res.Affected != 1 {
		t.Fatalf("star = %+v, %v", res, err)
	}
	if got := getThreadMessage(t, s, "p1", "w1", "u1"); !got.IsStarred {
		t.Fatalf("u1 not starred: %+v", got)
	}
	// Explicit starred=false un-stars.
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageStar, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"u1"}, Starred: boolPtr(false),
	})
	if err != nil || res.Affected != 1 || getThreadMessage(t, s, "p1", "w1", "u1").IsStarred {
		t.Fatalf("unstar = %+v, %v", res, err)
	}
	// Re-marking unread with unread=true is the inverse toggle.
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageMarkRead, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"r1"}, Unread: boolPtr(true),
	})
	if err != nil || res.Affected != 1 || !getThreadMessage(t, s, "p1", "w1", "r1").IsUnread {
		t.Fatalf("mark unread = %+v, %v", res, err)
	}
}

func TestTriageMoveSoftDeleteSpamRoles(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	m := threadTestMessage("mv", "inbox", 1000)
	m.BodyHTMLSanitized = "<p>keep me</p>"
	m.TextMD = "keep me"
	m.Attachments = []AttachmentRef{{Filename: "a.txt", SizeBytes: 10}}
	putThreadMessage(t, s, m)
	before := getThreadMessage(t, s, "p1", "w1", "mv")

	assertPayloadKept := func(step string) {
		got := getThreadMessage(t, s, "p1", "w1", "mv")
		if got.ExtMsgID != "mv" || got.BodyHTMLSanitized != before.BodyHTMLSanitized ||
			got.TextMD != before.TextMD || len(got.Attachments) != 1 || got.ArchivedAt != before.ArchivedAt {
			t.Fatalf("%s: payload/identity changed: %+v", step, got)
		}
	}

	// Move to a project folder with its role.
	res, err := s.BulkTriage(ctx, TriageRequest{
		Action: TriageMove, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"mv"}, TargetFolderExtID: "proj-a", TargetFolderRole: "archive",
	})
	if err != nil || res.Affected != 1 {
		t.Fatalf("move = %+v, %v", res, err)
	}
	got := getThreadMessage(t, s, "p1", "w1", "mv")
	if got.FolderExtID != "proj-a" || got.FolderRole != "archive" || got.ServerState != ServerStateLive {
		t.Fatalf("moved = %+v", got)
	}
	assertPayloadKept("move")
	// Replaying the identical move rewrites nothing.
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageMove, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"mv"}, TargetFolderExtID: "proj-a", TargetFolderRole: "archive",
	})
	if err != nil || res.Affected != 0 {
		t.Fatalf("move replay = %+v, %v, want 0", res, err)
	}
	// Direct moves may not claim the trash/junk roles.
	for _, role := range []string{"trash", "junk"} {
		if _, err := s.BulkTriage(ctx, TriageRequest{
			Action: TriageMove, PluginID: "p1", WorkspaceExtID: "w1",
			ExtMsgIDs: []string{"mv"}, TargetFolderExtID: "somewhere", TargetFolderRole: role,
		}); !errors.Is(err, ErrInvalidTriageRequest) {
			t.Fatalf("move to role %q err = %v, want ErrInvalidTriageRequest", role, err)
		}
	}

	// Soft delete: live Trash folder, role trash, server state stays live.
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageDelete, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"mv"}, Permanent: boolPtr(false), TrashFolderExtID: "trash-1",
	})
	if err != nil || res.Affected != 1 {
		t.Fatalf("soft delete = %+v, %v", res, err)
	}
	got = getThreadMessage(t, s, "p1", "w1", "mv")
	if got.FolderExtID != "trash-1" || got.FolderRole != "trash" || got.ServerState != ServerStateLive {
		t.Fatalf("soft-deleted = %+v, want live trash-1/trash", got)
	}
	assertPayloadKept("soft delete")

	// Spam: junk folder + role. Un-spam: explicit move back to inbox.
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageSpam, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"mv"}, IsSpam: boolPtr(true), JunkFolderExtID: "junk-1",
	})
	if err != nil || res.Affected != 1 {
		t.Fatalf("spam = %+v, %v", res, err)
	}
	got = getThreadMessage(t, s, "p1", "w1", "mv")
	if got.FolderExtID != "junk-1" || got.FolderRole != "junk" || got.ServerState != ServerStateLive {
		t.Fatalf("spammed = %+v, want live junk-1/junk", got)
	}
	assertPayloadKept("spam")

	if _, err := s.BulkTriage(ctx, TriageRequest{
		Action: TriageSpam, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"mv"}, IsSpam: boolPtr(false),
		TargetFolderExtID: "junk-1", TargetFolderRole: "junk",
	}); !errors.Is(err, ErrInvalidTriageRequest) {
		t.Fatalf("un-spam to junk err = %v, want ErrInvalidTriageRequest", err)
	}
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageSpam, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"mv"}, IsSpam: boolPtr(false),
		TargetFolderExtID: "inbox", TargetFolderRole: "inbox",
	})
	if err != nil || res.Affected != 1 {
		t.Fatalf("un-spam = %+v, %v", res, err)
	}
	got = getThreadMessage(t, s, "p1", "w1", "mv")
	if got.FolderExtID != "inbox" || got.FolderRole != "inbox" {
		t.Fatalf("un-spammed = %+v", got)
	}
	assertPayloadKept("un-spam")
}

func TestTriagePermanentDeleteConfirmedRetention(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	m := threadTestMessage("pd", "inbox", 1000)
	m.TextMD = "retain this body"
	putThreadMessage(t, s, m)

	// Unconfirmed permanent delete is rejected with no change.
	if _, err := s.BulkTriage(ctx, TriageRequest{
		Action: TriageDelete, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"pd"}, Permanent: boolPtr(true),
	}); !errors.Is(err, ErrInvalidTriageRequest) {
		t.Fatalf("unconfirmed permanent err = %v, want ErrInvalidTriageRequest", err)
	}
	if got := getThreadMessage(t, s, "p1", "w1", "pd"); got.ServerState != ServerStateLive {
		t.Fatalf("unconfirmed permanent changed state: %+v", got)
	}

	res, err := s.BulkTriage(ctx, TriageRequest{
		Action: TriageDelete, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"pd"}, Permanent: boolPtr(true), Confirmed: true,
	})
	if err != nil || res.Affected != 1 {
		t.Fatalf("permanent = %+v, %v", res, err)
	}
	got := getThreadMessage(t, s, "p1", "w1", "pd")
	if got.ServerState != ServerStateDeleted || got.ServerDeletedAt == "" ||
		got.TextMD != "retain this body" || got.FolderExtID != "inbox" {
		t.Fatalf("permanently marked = %+v, want retained deleted_on_server copy", got)
	}
	// Replay: no live row left to transition.
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageDelete, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"pd"}, Permanent: boolPtr(true), Confirmed: true,
	})
	if err != nil || res.Affected != 0 {
		t.Fatalf("permanent replay = %+v, %v, want 0", res, err)
	}
}

func TestTriageEmptyFolderRolesOnly(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	trashLive := threadTestMessage("t1", "trash-1", 1000)
	trashLive.FolderRole = "trash"
	putThreadMessage(t, s, trashLive)
	trashGone := threadTestMessage("t2", "trash-1", 2000)
	trashGone.FolderRole = "trash"
	trashGone.ServerDeletedAt = "2024-01-01T00:00:00.000000000Z"
	putThreadMessage(t, s, trashGone)
	inbox := threadTestMessage("i1", "inbox", 3000)
	putThreadMessage(t, s, inbox)
	mixedRole := threadTestMessage("mx", "mixed", 4000)
	mixedRole.FolderRole = "inbox"
	putThreadMessage(t, s, mixedRole)

	empty := func(folder string, confirmed bool) (TriageResult, error) {
		return s.EmptyFolder(ctx, EmptyFolderRequest{
			PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: folder, Confirmed: confirmed,
		})
	}

	// Confirmation is mandatory.
	if _, err := empty("trash-1", false); !errors.Is(err, ErrInvalidTriageRequest) {
		t.Fatalf("unconfirmed empty err = %v, want ErrInvalidTriageRequest", err)
	}
	// Non-trash/junk folders refuse atomically.
	if _, err := empty("inbox", true); !errors.Is(err, ErrFolderNotTrashOrJunk) {
		t.Fatalf("empty inbox err = %v, want ErrFolderNotTrashOrJunk", err)
	}
	if _, err := empty("mixed", true); !errors.Is(err, ErrFolderNotTrashOrJunk) {
		t.Fatalf("empty mixed err = %v, want ErrFolderNotTrashOrJunk", err)
	}
	if got := getThreadMessage(t, s, "p1", "w1", "i1"); got.ServerState != ServerStateLive {
		t.Fatalf("refused empty changed inbox row: %+v", got)
	}

	// Trash empties its one live row; the already-deleted row is untouched
	// and payloads are retained.
	res, err := empty("trash-1", true)
	if err != nil || res.Affected != 1 || res.Requested != 1 {
		t.Fatalf("empty trash = %+v, %v", res, err)
	}
	got := getThreadMessage(t, s, "p1", "w1", "t1")
	if got.ServerState != ServerStateDeleted || got.ServerDeletedAt == "" ||
		got.FolderExtID != "trash-1" || got.TextMD == "" {
		t.Fatalf("emptied row = %+v, want retained deleted_on_server in trash-1", got)
	}
	// Idempotent replay.
	res, err = empty("trash-1", true)
	if err != nil || res.Affected != 0 || res.Requested != 0 {
		t.Fatalf("empty replay = %+v, %v, want 0/0", res, err)
	}
	// Junk folders empty the same way.
	junk := threadTestMessage("j1", "junk-1", 5000)
	junk.FolderRole = "junk"
	putThreadMessage(t, s, junk)
	res, err = empty("junk-1", true)
	if err != nil || res.Affected != 1 {
		t.Fatalf("empty junk = %+v, %v", res, err)
	}
}

func TestTriageValidation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	putThreadMessage(t, s, threadTestMessage("v1", "inbox", 1000))

	cases := []struct {
		name string
		req  TriageRequest
	}{
		{"no scope", TriageRequest{Action: TriageStar, ExtMsgIDs: []string{"v1"}, Starred: boolPtr(true)}},
		{"no ids", TriageRequest{Action: TriageStar, PluginID: "p1", WorkspaceExtID: "w1", Starred: boolPtr(true)}},
		{"blank id", TriageRequest{Action: TriageStar, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{" "}, Starred: boolPtr(true)}},
		{"unknown action", TriageRequest{Action: "explode", PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"v1"}}},
		{"mark_read without unread", TriageRequest{Action: TriageMarkRead, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"v1"}}},
		{"ambiguous pointers", TriageRequest{Action: TriageStar, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"v1"}, Starred: boolPtr(true), Unread: boolPtr(true)}},
		{"move without target", TriageRequest{Action: TriageMove, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"v1"}}},
		{"soft delete without trash", TriageRequest{Action: TriageDelete, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"v1"}, Permanent: boolPtr(false)}},
		{"spam without junk", TriageRequest{Action: TriageSpam, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"v1"}, IsSpam: boolPtr(true)}},
		{"stray destination", TriageRequest{Action: TriageStar, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"v1"}, Starred: boolPtr(true), TargetFolderExtID: "x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.BulkTriage(ctx, tc.req); !errors.Is(err, ErrInvalidTriageRequest) {
				t.Fatalf("err = %v, want ErrInvalidTriageRequest", err)
			}
		})
	}
	if got := getThreadMessage(t, s, "p1", "w1", "v1"); got.IsStarred || got.IsUnread {
		t.Fatalf("invalid requests changed the row: %+v", got)
	}
}

func TestTriageReviveDeletedClaimsTombstonedRowBackLive(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Two rows tombstoned in their source folder (the post-RPC sync
	// delivered the source tombstone before the destination echo).
	plain := threadTestMessage("d1", "inbox", 1000)
	plain.ServerDeletedAt = "2024-01-01T00:00:00.000000000Z"
	putThreadMessage(t, s, plain)
	revived := threadTestMessage("d2", "inbox", 2000)
	revived.ServerDeletedAt = "2024-01-01T00:00:00.000000000Z"
	putThreadMessage(t, s, revived)

	// Without ReviveDeleted the deleted row is still untouched.
	res, err := s.BulkTriage(ctx, TriageRequest{
		Action: TriageMove, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"d1"}, TargetFolderExtID: "proj", TargetFolderRole: "",
	})
	if err != nil || res.Affected != 0 {
		t.Fatalf("plain move of deleted row = %+v, %v, want 0 affected", res, err)
	}
	if got := getThreadMessage(t, s, "p1", "w1", "d1"); got.ServerState != ServerStateDeleted || got.FolderExtID != "inbox" {
		t.Fatalf("plain move touched deleted row: %+v", got)
	}

	// With ReviveDeleted the row is claimed back live in the target.
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageMove, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"d2"}, TargetFolderExtID: "proj", TargetFolderRole: "",
		ReviveDeleted: true,
	})
	if err != nil || res.Affected != 1 {
		t.Fatalf("revive move = %+v, %v, want 1 affected", res, err)
	}
	if got := getThreadMessage(t, s, "p1", "w1", "d2"); got.FolderExtID != "proj" || got.ServerState != ServerStateLive || got.ServerDeletedAt != "" {
		t.Fatalf("revived row = %+v, want live in proj with deletion cleared", got)
	}
	// Idempotent replay: already live in the target, no rewrite.
	res, err = s.BulkTriage(ctx, TriageRequest{
		Action: TriageMove, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"d2"}, TargetFolderExtID: "proj", TargetFolderRole: "",
		ReviveDeleted: true,
	})
	if err != nil || res.Affected != 0 {
		t.Fatalf("revive replay = %+v, %v, want 0", res, err)
	}

	// ReviveDeleted is rejected where it would resurrect wrongly:
	// toggles and permanent delete never revive.
	for name, req := range map[string]TriageRequest{
		"mark_read": {Action: TriageMarkRead, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"d1"}, Unread: boolPtr(true), ReviveDeleted: true},
		"star":      {Action: TriageStar, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"d1"}, Starred: boolPtr(true), ReviveDeleted: true},
		"permanent": {Action: TriageDelete, PluginID: "p1", WorkspaceExtID: "w1", ExtMsgIDs: []string{"d1"}, Permanent: boolPtr(true), Confirmed: true, ReviveDeleted: true},
	} {
		if _, err := s.BulkTriage(ctx, req); !errors.Is(err, ErrInvalidTriageRequest) {
			t.Fatalf("%s with revive_deleted err=%v, want ErrInvalidTriageRequest", name, err)
		}
	}
}

func TestTriageEmptyFolderLimitIDsRetainsUnlistedRows(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	for i, id := range []string{"a", "b", "c"} {
		m := threadTestMessage(id, "trash-1", int64(1000*(i+1)))
		m.FolderRole = "trash"
		putThreadMessage(t, s, m)
	}

	// Only the snapshotted IDs empty; the unlisted row (a
	// post-action arrival) stays live.
	res, err := s.EmptyFolder(ctx, EmptyFolderRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "trash-1", Confirmed: true,
		LimitToIDs: true, LimitIDs: []string{"a", "b", "a"},
	})
	if err != nil || res.Affected != 2 || res.Requested != 2 {
		t.Fatalf("limited empty = %+v, %v, want affected=requested=2", res, err)
	}
	for _, id := range []string{"a", "b"} {
		if got := getThreadMessage(t, s, "p1", "w1", id); got.ServerState != ServerStateDeleted {
			t.Fatalf("limited row %s server_state=%q, want deleted_on_server", id, got.ServerState)
		}
	}
	if got := getThreadMessage(t, s, "p1", "w1", "c"); got.ServerState != ServerStateLive {
		t.Fatalf("unlisted row server_state=%q, want live retained", got.ServerState)
	}

	// An empty limit set is an idempotent no-op, not unlimited.
	res, err = s.EmptyFolder(ctx, EmptyFolderRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "trash-1", Confirmed: true,
		LimitToIDs: true, LimitIDs: []string{},
	})
	if err != nil || res.Affected != 0 || res.Requested != 0 {
		t.Fatalf("empty-limit empty = %+v, %v, want 0/0", res, err)
	}
	if got := getThreadMessage(t, s, "p1", "w1", "c"); got.ServerState != ServerStateLive {
		t.Fatalf("empty-limit emptied unlisted row: %+v", got)
	}

	// A blank limit ID is invalid and changes nothing.
	if _, err := s.EmptyFolder(ctx, EmptyFolderRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "trash-1", Confirmed: true,
		LimitToIDs: true, LimitIDs: []string{" "},
	}); !errors.Is(err, ErrInvalidTriageRequest) {
		t.Fatalf("blank limit id err=%v, want ErrInvalidTriageRequest", err)
	}
}
