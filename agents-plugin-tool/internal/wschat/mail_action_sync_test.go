package wschat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Stale archived roles must never authorize a remote folder action:
// only an exact, visible, non-tombstoned cache mail_folder counts.
func TestMailActionStaleArchiveRoleNeverAuthorizes(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "m1", 100)
	// Archive-only folder: retained rows carry role trash, but there
	// is no current cache conversation for "ghost".
	fx.seed(t, "ghost", "trash", "g1", 200)

	cases := []struct {
		name   string
		method string
		params MailActionParams
	}{
		{"empty archive-only folder", MethodMailFolderEmpty, MailActionParams{WorkspaceID: mailTriageWS, FolderExtID: "ghost"}},
		{"move to archive-only folder", MethodMailMove, MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}, TargetFolderExtID: "ghost"}},
		{"spam to archive-only role named as target", MethodMailSpam, MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}, IsSpam: boolPtr(true), TargetFolderExtID: "ghost"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx.rt.calls = nil
			if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, tc.method, tc.params); err == nil {
				t.Fatal("expected stale-role authorization rejection")
			}
			if len(fx.mailCalls()) != 0 {
				t.Fatalf("adapter RPC issued on stale folder role: %v", fx.mailCalls())
			}
		})
	}
	if got := fx.get(t, "g1"); got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("archive-only row touched by denied actions: %+v", got)
	}
	if got := fx.get(t, "m1"); got.FolderExtID != "inbox" || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("m1 touched by denied actions: %+v", got)
	}

	// A tombstoned cache folder is equally unauthorized, even though
	// its retained archive rows still say trash.
	mailSearchFolder(t, fx.cache, mailTriagePlugin, mailTriageWS, "oldtrash", "trash")
	fx.seed(t, "oldtrash", "trash", "g2", 300)
	testSQL(t, fx.cache, `UPDATE chat_conversations SET tombstone=1 WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id='oldtrash'`, mailTriagePlugin, mailTriageWS)
	fx.rt.calls = nil
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailFolderEmpty, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "oldtrash",
	}); err == nil {
		t.Fatal("expected tombstoned-folder empty rejection")
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("adapter RPC issued for tombstoned folder: %v", fx.mailCalls())
	}
	if got := fx.get(t, "g2"); got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("tombstoned-folder row emptied by denied action: %+v", got)
	}

	// Role-defaulted destinations (soft delete without an explicit
	// trash target) resolve through visible folders only: with the
	// sole trash folder tombstoned, the default no longer resolves
	// from archived rows.
	testSQL(t, fx.cache, `UPDATE chat_conversations SET tombstone=1 WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id='trash'`, mailTriagePlugin, mailTriageWS)
	fx.rt.calls = nil
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailDelete, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}, Permanent: boolPtr(false),
	}); err == nil {
		t.Fatal("expected soft-delete rejection without a visible trash folder")
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("adapter RPC issued without visible trash folder: %v", fx.mailCalls())
	}
}

func TestMailActionMethodNotFoundDegradesOnlyThatAction(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "m1", 100)
	fx.seed(t, "inbox", "inbox", "m2", 200)
	fx.rt.snap.InstanceID = "inst-1"
	fx.rt.handle = func(method string, in, out any) error {
		if method == MethodMailStar {
			return &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "no such method"}
		}
		return nil
	}
	star := MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}, Starred: boolPtr(true)}
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailStar, star); !errors.Is(err, ErrMailActionUnsupported) {
		t.Fatalf("star err=%v, want ErrMailActionUnsupported", err)
	}
	starCalls := 0
	for _, c := range fx.rt.calls {
		if c == MethodMailStar {
			starCalls++
		}
	}
	if starCalls != 1 {
		t.Fatalf("star RPC dispatched %d times, want 1", starCalls)
	}

	// The folder listing now degrades exactly mail/star, on every
	// folder row, while the mail_triage token flag stays set.
	folders, err := fx.svc.MailFolders(ctx, mailTriagePlugin, mailTriageWS)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) == 0 {
		t.Fatal("no folders listed")
	}
	for _, f := range folders {
		if len(f.UnsupportedActions) != 1 || !f.UnsupportedActions[MethodMailStar] {
			t.Fatalf("folder %s unsupported=%v, want exactly mail/star", f.FolderExtID, f.UnsupportedActions)
		}
		if !f.MailTriage {
			t.Fatalf("mail_triage token flag wrongly cleared: %+v", f)
		}
	}

	// The degraded action is not re-dispatched to this instance…
	fx.rt.calls = nil
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailStar, star); !errors.Is(err, ErrMailActionUnsupported) {
		t.Fatalf("second star err=%v, want ErrMailActionUnsupported", err)
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("degraded star re-dispatched: %v", fx.mailCalls())
	}
	// …but other actions on the same adapter still work.
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailMarkRead, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m2"}, Unread: boolPtr(true),
	}); err != nil {
		t.Fatalf("mark_read after star degradation: %v", err)
	}

	// A new adapter instance (restart) resets the degraded flag and
	// the action is probed again.
	fx.rt.snap.InstanceID = "inst-2"
	fx.rt.handle = nil
	folders, err = fx.svc.MailFolders(ctx, mailTriagePlugin, mailTriageWS)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if len(f.UnsupportedActions) != 0 {
			t.Fatalf("folder %s unsupported=%v after restart, want none", f.FolderExtID, f.UnsupportedActions)
		}
	}
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailStar, star); err != nil {
		t.Fatalf("star after instance restart: %v", err)
	}
	if got := fx.get(t, "m1"); !got.IsStarred {
		t.Fatal("star after restart did not mirror into archive")
	}
}

// When the post-RPC sync delivers the SOURCE folder's tombstone
// before any destination echo, the row sits deleted_on_server in the
// old folder. The successful remote move must still claim it back
// live into the destination — no stale deleted badge.
func TestMailActionMoveRevivesSourceTombstoneBeforeDestinationEcho(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "m1", 100)
	fx.seed(t, "inbox", "inbox", "m2", 200)

	fx.rt.handle = func(method string, in, out any) error {
		if method == wsext.MethodSyncNow {
			// Source-folder tombstones land; no destination echo.
			for _, id := range []string{"m1", "m2"} {
				if err := fx.archive.MarkMessageServerDeleted(ctx, mailTriagePlugin, mailTriageWS, id, "inbox", time.UnixMilli(1000).UTC()); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailMove, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "inbox", ExtMsgIDs: []string{"m1"}, TargetFolderExtID: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m1"); got.FolderExtID != "proj" || got.ServerState != wsmailarchive.ServerStateLive || got.ServerDeletedAt != "" {
		t.Fatalf("moved-after-tombstone row = %+v, want live in proj", got)
	}

	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailDelete, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "inbox", ExtMsgIDs: []string{"m2"}, Permanent: boolPtr(false),
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m2"); got.FolderExtID != "trash" || got.FolderRole != "trash" || got.ServerState != wsmailarchive.ServerStateLive || got.ServerDeletedAt != "" {
		t.Fatalf("soft-deleted-after-tombstone row = %+v, want live in trash", got)
	}
}

// A folder_empty mirror empties only the live rows snapshotted
// before the RPC: a row the post-action sync brings into the folder
// afterwards (post-action arrival) must stay live.
func TestMailActionFolderEmptyRetainsPostActionArrivals(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "trash", "trash", "t1", 100)

	fx.rt.handle = func(method string, in, out any) error {
		if method == wsext.MethodSyncNow {
			late := mailSearchArchiveMessage(mailTriagePlugin, mailTriageWS, "trash", "trash", "late", 200, 1, "needle late")
			putArchiveMail(t, fx.archive, late)
		}
		return nil
	}
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailFolderEmpty, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "trash",
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "t1"); got.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("pre-action trash row server_state=%q, want deleted_on_server", got.ServerState)
	}
	if got := fx.get(t, "late"); got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("post-action arrival server_state=%q, want live retained", got.ServerState)
	}
}

// The server-assigned destination wins over the requested target for
// the archive mirror and the returned result.
func TestMailActionMoveHonorsServerAssignedDestination(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "m1", 100)
	fx.rt.handle = func(method string, in, out any) error {
		if method == MethodMailMove {
			return reply(out, MailActionResult{FolderExtID: "trash"})
		}
		return nil
	}
	res, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailMove, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}, TargetFolderExtID: "proj",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.FolderExtID != "trash" {
		t.Fatalf("result folder=%q, want server-assigned trash", res.FolderExtID)
	}
	if got := fx.get(t, "m1"); got.FolderExtID != "trash" || got.FolderRole != "trash" || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("archive mirror = %+v, want live in server-assigned trash", got)
	}
}

// Moving mail out of an agent-opted-in folder into a denied folder
// must not leave the stale cache projection readable under the old
// folder's grant, while the retained archive copy stays available
// to the human owner under its new folder.
func TestMailActionMoveToDeniedFolderRetiresSourceProjection(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	authorizedTestPrefs(t, fx.cache, mailTriagePlugin, mailTriageWS, "inbox", true, false)
	authorizedTestPrefs(t, fx.cache, mailTriagePlugin, mailTriageWS, "proj", false, false)
	mailSearchLegacy(t, fx.cache, mailTriagePlugin, mailTriageWS, "inbox", "m1", 100, 1, "needle deniedmove")
	putArchiveMail(t, fx.archive, mailSearchArchiveMessage(mailTriagePlugin, mailTriageWS, "inbox", "inbox", "m1", 100, 1, "needle deniedmove"))

	before, err := fx.svc.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{mailTriagePlugin}, Query: "deniedmove", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	foundBefore := false
	for _, h := range before.Hits {
		if h.ExtMsgID == "m1" {
			foundBefore = true
		}
	}
	if !foundBefore {
		t.Fatalf("pre-move authorized search missed m1: %+v", before.Hits)
	}

	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailMove, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "inbox", ExtMsgIDs: []string{"m1"}, TargetFolderExtID: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m1"); got.FolderExtID != "proj" || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("archive after denied move = %+v, want live in proj (retained)", got)
	}

	after, err := fx.svc.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{mailTriagePlugin}, Query: "deniedmove", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range after.Hits {
		if h.ExtMsgID == "m1" {
			t.Fatalf("moved mail still exposed under old opted-in folder: %+v", h)
		}
	}

	// The human owner still finds the retained archive copy, now
	// under the destination folder rather than the retired source.
	human, err := fx.svc.Search(ctx, SearchQuery{Query: "deniedmove", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	foundHuman := false
	for _, h := range human.Hits {
		if h.ExtMsgID == "m1" {
			foundHuman = true
			if h.ConversationExtID != "proj" {
				t.Fatalf("human hit conversation=%q, want proj (source projection retired)", h.ConversationExtID)
			}
		}
	}
	if !foundHuman {
		t.Fatalf("human search lost retained archive copy after move: %+v", human.Hits)
	}
}
