package wschat

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

type mailTriageFixture struct {
	svc     *Service
	rt      *serviceRuntime
	cache   *wsext.CacheStore
	archive *wsmailarchive.Store
}

const mailTriagePlugin = "plugin-a"
const mailTriageWS = "w"

func newMailTriageFixture(t *testing.T) *mailTriageFixture {
	t.Helper()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	rt := &serviceRuntime{snap: wsext.PluginSnapshot{Enabled: true, Running: true, Capabilities: CapabilityNames()}}
	svc := NewService(cache, rt, nil, Options{
		Now:         func() time.Time { return time.UnixMilli(100) },
		MailArchive: archive,
	})
	fx := &mailTriageFixture{svc: svc, rt: rt, cache: cache, archive: archive}
	for folder, role := range map[string]string{
		"inbox": "inbox", "sent": "sent", "drafts-folder": "drafts",
		"junk": "junk", "trash": "trash", "proj": "",
	} {
		mailSearchFolder(t, cache, mailTriagePlugin, mailTriageWS, folder, role)
	}
	return fx
}

func (fx *mailTriageFixture) seed(t *testing.T, folder, role, id string, ts int64) wsmailarchive.Message {
	t.Helper()
	m := mailSearchArchiveMessage(mailTriagePlugin, mailTriageWS, folder, role, id, ts, 1, "needle "+id)
	putArchiveMail(t, fx.archive, m)
	return m
}

func (fx *mailTriageFixture) get(t *testing.T, id string) wsmailarchive.Message {
	t.Helper()
	m, found, err := fx.archive.GetMessage(context.Background(), mailTriagePlugin, mailTriageWS, id)
	if err != nil || !found {
		t.Fatalf("GetMessage(%s) found=%v err=%v", id, found, err)
	}
	return m
}

func (fx *mailTriageFixture) mailCalls() []string {
	out := []string{}
	for _, c := range fx.rt.calls {
		if c != wsext.MethodSyncNow {
			out = append(out, c)
		}
	}
	return out
}

func TestMailActionMarkReadStarTogglesSyncArchive(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "m1", 100)
	fx.seed(t, "inbox", "inbox", "m2", 200)

	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailMarkRead, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "inbox", ExtMsgIDs: []string{"m1", "m2", "m1"}, Unread: boolPtr(true),
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m1"); !got.IsUnread {
		t.Fatalf("m1 IsUnread=%v, want true", got.IsUnread)
	}
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailMarkRead, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}, Unread: boolPtr(false),
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m1"); got.IsUnread {
		t.Fatal("m1 still unread after explicit false toggle")
	}
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailStar, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m2"}, Starred: boolPtr(true),
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m2"); !got.IsStarred {
		t.Fatal("m2 not starred")
	}
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailStar, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m2"}, Starred: boolPtr(false),
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m2"); got.IsStarred {
		t.Fatal("m2 still starred after explicit false toggle")
	}
	want := []string{MethodMailMarkRead, MethodMailMarkRead, MethodMailStar, MethodMailStar}
	if got := fx.mailCalls(); !slices.Equal(got, want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
}

func TestMailActionValidationGatesBeforeRPC(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "m1", 100)
	cases := []struct {
		name   string
		method string
		params MailActionParams
	}{
		{"mark_read missing toggle", MethodMailMarkRead, MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}}},
		{"star missing toggle", MethodMailStar, MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}}},
		{"delete missing toggle", MethodMailDelete, MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}}},
		{"spam missing toggle", MethodMailSpam, MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}}},
		{"mark_read stray starred", MethodMailMarkRead, MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}, Unread: boolPtr(true), Starred: boolPtr(true)}},
		{"empty ids", MethodMailStar, MailActionParams{WorkspaceID: mailTriageWS, Starred: boolPtr(true)}},
		{"blank id", MethodMailStar, MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{" "}, Starred: boolPtr(true)}},
		{"missing workspace", MethodMailStar, MailActionParams{ExtMsgIDs: []string{"m1"}, Starred: boolPtr(true)}},
		{"unknown source folder", MethodMailMarkRead, MailActionParams{WorkspaceID: mailTriageWS, FolderExtID: "nope", ExtMsgIDs: []string{"m1"}, Unread: boolPtr(true)}},
		{"unknown method", "mail/bogus", MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}}},
		{"chat method rejected", MethodMsgDelete, MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx.rt.calls = nil
			if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, tc.method, tc.params); err == nil {
				t.Fatal("expected validation error")
			}
			if len(fx.mailCalls()) != 0 {
				t.Fatalf("adapter RPC issued on invalid params: %v", fx.mailCalls())
			}
		})
	}
	if got := fx.get(t, "m1"); got.IsUnread || got.IsStarred {
		t.Fatalf("archive mutated by rejected actions: %+v", got)
	}
}

func TestMailActionCapabilityGateAndMethodNotFoundDegrade(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "m1", 100)
	params := MailActionParams{WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}, Starred: boolPtr(true)}

	// Capability absent: refused locally, no RPC, no archive write.
	fx.rt.snap.Capabilities = slices.DeleteFunc(CapabilityNames(), func(c string) bool { return c == "mail_triage" })
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailStar, params); !errors.Is(err, ErrMailActionUnsupported) {
		t.Fatalf("err=%v, want ErrMailActionUnsupported", err)
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("RPC issued without capability: %v", fx.mailCalls())
	}
	if got := fx.get(t, "m1"); got.IsStarred {
		t.Fatal("archive starred despite capability gate")
	}

	// Capability advertised but adapter answers -32601: same degradation.
	fx.rt.snap.Capabilities = CapabilityNames()
	fx.rt.handle = func(method string, in, out any) error {
		if method == MethodMailStar {
			return &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "no such method"}
		}
		return nil
	}
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailStar, params); !errors.Is(err, ErrMailActionUnsupported) {
		t.Fatalf("err=%v, want ErrMailActionUnsupported", err)
	}
	if got := fx.get(t, "m1"); got.IsStarred {
		t.Fatal("archive starred despite -32601")
	}

	// Folder capability is independent: folder_empty still gated by mail_folders.
	fx.rt.handle = nil
	fx.rt.snap.Capabilities = slices.DeleteFunc(CapabilityNames(), func(c string) bool { return c == "mail_folders" })
	fx.rt.calls = nil
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailFolderEmpty, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "trash",
	}); !errors.Is(err, ErrMailActionUnsupported) {
		t.Fatalf("err=%v, want ErrMailActionUnsupported", err)
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("RPC issued without mail_folders: %v", fx.mailCalls())
	}
}

func TestMailActionMoveMapsTrashJunkAndCustom(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "m1", 100)
	fx.seed(t, "inbox", "inbox", "m2", 200)
	fx.seed(t, "inbox", "inbox", "m3", 300)

	move := func(id, target string) (MailActionResult, error) {
		return fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailMove, MailActionParams{
			WorkspaceID: mailTriageWS, ExtMsgIDs: []string{id}, TargetFolderExtID: target,
		})
	}
	res, err := move("m1", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if res.FolderExtID != "proj" {
		t.Fatalf("result folder=%q, want proj", res.FolderExtID)
	}
	if got := fx.get(t, "m1"); got.FolderExtID != "proj" || got.FolderRole != "" || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("custom move archive=%+v", got)
	}
	if _, err := move("m2", "trash"); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m2"); got.FolderExtID != "trash" || got.FolderRole != "trash" || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("trash move must stay live in Trash: %+v", got)
	}
	if _, err := move("m3", "junk"); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m3"); got.FolderExtID != "junk" || got.FolderRole != "junk" || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("junk move archive=%+v", got)
	}
	// Every move went out as the ordinary mail/move RPC.
	for _, c := range fx.mailCalls() {
		if c != MethodMailMove {
			t.Fatalf("unexpected RPC %q in %v", c, fx.mailCalls())
		}
	}
	// Unknown destination: rejected before any RPC.
	fx.rt.calls = nil
	if _, err := move("m1", "no-such-folder"); err == nil {
		t.Fatal("expected unknown target rejection")
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("RPC issued for unknown target: %v", fx.mailCalls())
	}
	// A folder that only exists in another workspace is out of scope here.
	mailSearchFolder(t, fx.cache, mailTriagePlugin, "other-ws", "foreign", "inbox")
	if _, err := move("m1", "foreign"); err == nil {
		t.Fatal("expected cross-workspace target rejection")
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("RPC issued for foreign target: %v", fx.mailCalls())
	}
}

func TestMailActionMoveFromWrongSourceFolderMissesArchive(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "proj", "", "m1", 100)
	// The row no longer lives in the named source folder; the RPC may
	// succeed remotely but the archive mirror must not clobber the row
	// that has since moved elsewhere.
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailMove, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "inbox", ExtMsgIDs: []string{"m1"}, TargetFolderExtID: "trash",
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "m1"); got.FolderExtID != "proj" {
		t.Fatalf("archive clobbered moved row: %+v", got)
	}
}

func TestMailActionDeleteAndSpamMappings(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "inbox", "inbox", "soft", 100)
	fx.seed(t, "inbox", "inbox", "hard", 200)
	fx.seed(t, "inbox", "inbox", "spammy", 300)
	fx.seed(t, "junk", "junk", "ham", 400)

	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailDelete, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"soft"}, Permanent: boolPtr(false),
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "soft"); got.FolderExtID != "trash" || got.FolderRole != "trash" || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("soft delete must move live to Trash: %+v", got)
	}
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailDelete, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"hard"}, Permanent: boolPtr(true),
	}); err != nil {
		t.Fatal(err)
	}
	got := fx.get(t, "hard")
	if got.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("permanent delete server_state=%q", got.ServerState)
	}
	if got.Subject != "archive subject" {
		t.Fatalf("permanent delete must retain payload, subject=%q", got.Subject)
	}
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailSpam, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"spammy"}, IsSpam: boolPtr(true),
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "spammy"); got.FolderExtID != "junk" || got.FolderRole != "junk" {
		t.Fatalf("spam archive=%+v", got)
	}
	// Reverse spam defaults to the inbox-role folder.
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailSpam, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"ham"}, IsSpam: boolPtr(false),
	}); err != nil {
		t.Fatal(err)
	}
	if got := fx.get(t, "ham"); got.FolderExtID != "inbox" || got.FolderRole != "inbox" {
		t.Fatalf("un-spam archive=%+v", got)
	}
	// Un-spam into junk is contradictory and rejected pre-RPC.
	fx.rt.calls = nil
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailSpam, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"ham"}, IsSpam: boolPtr(false), TargetFolderExtID: "junk",
	}); err == nil {
		t.Fatal("expected un-spam-to-junk rejection")
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("RPC issued for contradictory un-spam: %v", fx.mailCalls())
	}
}

func TestMailActionFolderCreateDeterministic(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()

	fx.rt.handle = func(method string, in, out any) error {
		if method == MethodMailFolderCreate {
			return reply(out, MailActionResult{FolderExtID: "q4-review"})
		}
		return nil
	}
	res, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailFolderCreate, MailActionParams{
		WorkspaceID: mailTriageWS, Name: "Q4 Review",
	})
	if err != nil || res.FolderExtID != "q4-review" {
		t.Fatalf("create result=%+v err=%v", res, err)
	}

	// Reply without an id: the single newly pushed folder matching
	// name+parent is adopted deterministically.
	fx.rt.handle = func(method string, in, out any) error {
		if method == MethodMailFolderCreate {
			chatUpsert(t, fx.cache, mailTriagePlugin, authorizedTestRecord("chat.conversation", mailTriageWS, "", "pushed-folder", map[string]any{
				"kind": "mail_folder", "display_name": "Pushed", "folder_role": "",
			}))
			return reply(out, MailActionResult{})
		}
		return nil
	}
	res, err = fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailFolderCreate, MailActionParams{
		WorkspaceID: mailTriageWS, Name: "Pushed",
	})
	if err != nil || res.FolderExtID != "pushed-folder" {
		t.Fatalf("pushed create result=%+v err=%v", res, err)
	}

	// Blank name and unknown parent never reach the adapter.
	fx.rt.calls = nil
	fx.rt.handle = nil
	for _, p := range []MailActionParams{
		{WorkspaceID: mailTriageWS, Name: "  "},
		{WorkspaceID: mailTriageWS, Name: "X", ParentExtID: "nope"},
	} {
		if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailFolderCreate, p); err == nil {
			t.Fatalf("expected rejection for %+v", p)
		}
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("RPC issued for invalid create: %v", fx.mailCalls())
	}
}

func TestMailActionFolderEmptyTrashJunkOnly(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	fx.seed(t, "trash", "trash", "t1", 100)
	fx.seed(t, "inbox", "inbox", "i1", 200)

	// Denied empty: inbox role is refused before any RPC.
	fx.rt.calls = nil
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailFolderEmpty, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "inbox",
	}); err == nil {
		t.Fatal("expected folder_empty denial for inbox")
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("RPC issued for denied empty: %v", fx.mailCalls())
	}
	if got := fx.get(t, "i1"); got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("inbox row touched by denied empty: %+v", got)
	}

	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailFolderEmpty, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "trash",
	}); err != nil {
		t.Fatal(err)
	}
	got := fx.get(t, "t1")
	if got.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("emptied trash row server_state=%q, want deleted_on_server", got.ServerState)
	}
	if got.Subject == "" {
		t.Fatal("folder_empty must retain the archive payload")
	}
	// Emptying an already-empty junk folder is an idempotent success.
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailFolderEmpty, MailActionParams{
		WorkspaceID: mailTriageWS, FolderExtID: "junk",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMailFoldersCountsFlagsAndOrder(t *testing.T) {
	fx := newMailTriageFixture(t)
	ctx := context.Background()
	m1 := fx.seed(t, "inbox", "inbox", "m1", 100)
	m1.IsUnread = true
	putArchiveMail(t, fx.archive, m1)
	fx.seed(t, "inbox", "inbox", "m2", 200)
	fx.seed(t, "trash", "trash", "m3", 300)

	folders, err := fx.svc.MailFolders(ctx, mailTriagePlugin, mailTriageWS)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]MailFolder{}
	order := []string{}
	for _, f := range folders {
		byID[f.FolderExtID] = f
		order = append(order, f.FolderExtID)
	}
	if got := byID["inbox"]; got.TotalCount != 2 || got.UnreadCount != 1 || got.FolderRole != "inbox" {
		t.Fatalf("inbox folder=%+v", got)
	}
	if got := byID["trash"]; got.TotalCount != 1 || got.FolderRole != "trash" {
		t.Fatalf("trash folder=%+v", got)
	}
	if got := byID["drafts-folder"]; got.DraftCount != 0 {
		t.Fatalf("drafts folder=%+v", got)
	}
	if inbox := byID["inbox"]; !inbox.MailTriage || !inbox.MailFolders || !inbox.MailHTML || !inbox.Mail {
		t.Fatalf("capability flags=%+v", inbox)
	}
	if len(order) == 0 || order[0] != "inbox" {
		t.Fatalf("folder order=%v, want inbox first", order)
	}
	// Removing one capability disables only that flag.
	fx.rt.snap.Capabilities = slices.DeleteFunc(CapabilityNames(), func(c string) bool { return c == "mail_html" })
	folders, err = fx.svc.MailFolders(ctx, mailTriagePlugin, mailTriageWS)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if f.MailHTML {
			t.Fatalf("mail_html flag still set: %+v", f)
		}
		if !f.MailTriage {
			t.Fatalf("mail_triage flag wrongly cleared: %+v", f)
		}
	}
	if _, err := fx.svc.MailFolders(ctx, mailTriagePlugin, ""); err == nil {
		t.Fatal("expected workspace validation error")
	}
}

func TestMailActionCancelledContextDoesNotDispatch(t *testing.T) {
	fx := newMailTriageFixture(t)
	fx.seed(t, "inbox", "inbox", "m1", 100)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fx.svc.MailAction(ctx, mailTriagePlugin, MethodMailStar, MailActionParams{
		WorkspaceID: mailTriageWS, ExtMsgIDs: []string{"m1"}, Starred: boolPtr(true),
	}); err == nil {
		t.Fatal("expected context error")
	}
	if len(fx.mailCalls()) != 0 {
		t.Fatalf("RPC dispatched with cancelled context: %v", fx.mailCalls())
	}
	if got := fx.get(t, "m1"); got.IsStarred {
		t.Fatal("archive mutated despite cancellation")
	}
}
