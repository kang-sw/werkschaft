package wschat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Strict per-source opt-in on the AI surface: list/get/propose/create
// must all fail closed (or exclude, for list) the moment any current
// source folder loses agent_read_opt_in — by revocation or by the
// thread moving — and supplied-but-blank references deny everywhere.

func linkedListIDs(t *testing.T, svc *Service, in ListLinkedMailDraftsInput) []string {
	t.Helper()
	rows, err := svc.ListLinkedMailDrafts(context.Background(), in)
	if err != nil {
		t.Fatalf("ListLinkedMailDrafts: %v", err)
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.DraftID)
	}
	// Summaries stay metadata-only: no body text, no session key.
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), "sess-1") {
		t.Fatalf("AI summary leaked session key: %s", raw)
	}
	return ids
}

func TestMailDraftAIListExcludesRevokedAndMovedSources(t *testing.T) {
	svc, _, cache, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	seedMailDraftSource(t, archive, "inbox")
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", true, false)
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "sent", true, false)
	allowed := []string{mailTestPlugin}

	created, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		InReplyTo: "rep", ReplyThreadID: "rt-1", Body: "ai reply",
	})
	if err != nil {
		t.Fatalf("CreateLinkedMailDraft: %v", err)
	}
	sourced := created.Draft.DraftID
	plain, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		Subject: "plain", Body: "no source",
	})
	if err != nil {
		t.Fatalf("CreateLinkedMailDraft plain: %v", err)
	}
	plainID := plain.Draft.DraftID
	scoped := ListLinkedMailDraftsInput{AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", Limit: 10}
	if ids := linkedListIDs(t, svc, scoped); len(ids) != 2 {
		t.Fatalf("list with grants = %v, want both drafts", ids)
	}

	// Revoke one thread folder (sent): the sourced draft disappears
	// from the list and denies get/propose; the plain draft is safe.
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "sent", false, false)
	if ids := linkedListIDs(t, svc, scoped); len(ids) != 1 || ids[0] != plainID {
		t.Fatalf("list after revoke = %v, want only plain %s", ids, plainID)
	}
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", DraftID: sourced,
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("get after revoke = %v, want denied", err)
	}
	revBefore := revOfOwnerDraft(t, svc, sourced)
	if _, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		DraftID: sourced, ExpectedRevision: revBefore, Body: strPtrForTest("edited"),
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("propose after revoke = %v, want denied", err)
	}
	if rev := revOfOwnerDraft(t, svc, sourced); rev != revBefore {
		t.Fatalf("denied propose bumped revision %d -> %d", revBefore, rev)
	}

	// Re-grant, then move a thread member to an ungranted folder:
	// grants follow the thread's current folders, not the old ones.
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "sent", true, false)
	if _, err := archive.BulkTriage(ctx, wsmailarchive.TriageRequest{
		Action: wsmailarchive.TriageMove, PluginID: mailTestPlugin, WorkspaceExtID: "w",
		ExtMsgIDs: []string{"rep"}, TargetFolderExtID: "archive", TargetFolderRole: "archive",
	}); err != nil {
		t.Fatalf("move rep: %v", err)
	}
	if ids := linkedListIDs(t, svc, scoped); len(ids) != 1 || ids[0] != plainID {
		t.Fatalf("list after move = %v, want only plain", ids)
	}
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, SessionKey: "sess-1", DraftID: sourced,
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("by-id get after move = %v, want denied", err)
	}
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "archive", true, false)
	if ids := linkedListIDs(t, svc, scoped); len(ids) != 2 {
		t.Fatalf("list after granting moved folder = %v, want both", ids)
	}
}

func revOfOwnerDraft(t *testing.T, svc *Service, draftID string) int64 {
	t.Helper()
	got, err := svc.GetMailDraft(context.Background(), mailTestPlugin, "w", draftID)
	if err != nil {
		t.Fatalf("owner get: %v", err)
	}
	return got.Revision
}

func TestMailDraftAIBlankRefsDeniedEverywhere(t *testing.T) {
	svc, _, _, _, _ := mailDraftFixture(t)
	ctx := context.Background()
	allowed := []string{mailTestPlugin}

	// Supplied-but-blank reply reference, linked by the owner.
	blankReply, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", InReplyTo: "   ", Body: "blank ref",
	})
	if err != nil {
		t.Fatalf("CreateMailDraft blank ref: %v", err)
	}
	if _, err := svc.LinkMailDraft(ctx, mailTestPlugin, "w", blankReply.DraftID, blankReply.Revision, "sess-1"); err != nil {
		t.Fatalf("LinkMailDraft: %v", err)
	}
	// Supplied-but-blank source conversation, linked by the owner.
	blankSource, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", SourceConversationExtID: "  ", Body: "blank source",
	})
	if err != nil {
		t.Fatalf("CreateMailDraft blank source: %v", err)
	}
	if _, err := svc.LinkMailDraft(ctx, mailTestPlugin, "w", blankSource.DraftID, blankSource.Revision, "sess-1"); err != nil {
		t.Fatalf("LinkMailDraft blank source: %v", err)
	}

	for _, id := range []string{blankReply.DraftID, blankSource.DraftID} {
		if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
			AllowedPlugins: allowed, SessionKey: "sess-1", DraftID: id,
		}); !errors.Is(err, ErrMailDraftAccessDenied) {
			t.Fatalf("get blank-ref %s = %v, want denied", id, err)
		}
		if _, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
			AllowedPlugins: allowed, SessionKey: "sess-1", DraftID: id, ExpectedRevision: 2, Body: strPtrForTest("x"),
		}); !errors.Is(err, ErrMailDraftAccessDenied) {
			t.Fatalf("propose blank-ref %s = %v, want denied", id, err)
		}
	}
	if ids := linkedListIDs(t, svc, ListLinkedMailDraftsInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", Limit: 10,
	}); len(ids) != 0 {
		t.Fatalf("list with only blank-ref drafts = %v, want empty", ids)
	}

	// Creating with a blank reference denies and writes nothing.
	ownerBefore, err := svc.ListMailDrafts(ctx, mailTestPlugin, "w", 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		InReplyTo: "  ", Body: "x",
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("create blank ref = %v, want denied", err)
	}
	ownerAfter, err := svc.ListMailDrafts(ctx, mailTestPlugin, "w", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ownerAfter) != len(ownerBefore) {
		t.Fatalf("denied create wrote a draft: %d -> %d", len(ownerBefore), len(ownerAfter))
	}
}

func TestMailDraftAIByIDAndOptionalFilters(t *testing.T) {
	svc, _, cache, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	seedMailDraftSource(t, archive, "inbox")
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", true, false)
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "sent", true, false)
	allowed := []string{mailTestPlugin}

	created, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		InReplyTo: "rep", ReplyThreadID: "rt-1", Body: "by id body",
	})
	if err != nil {
		t.Fatalf("CreateLinkedMailDraft: %v", err)
	}
	id := created.Draft.DraftID

	// MCP shape: get by draft_id alone.
	got, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, SessionKey: "sess-1", DraftID: id,
	})
	if err != nil || got.Body != "by id body" || got.PluginID != mailTestPlugin || got.WorkspaceExtID != "w" {
		t.Fatalf("by-id get = %+v err=%v", got, err)
	}
	// Denials are indistinguishable across sessions, missing ids and
	// disallowed plugins: same sentinel, same message.
	_, errForeign := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, SessionKey: "sess-other", DraftID: id,
	})
	_, errMissing := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, SessionKey: "sess-1", DraftID: "nonexistent-draft",
	})
	_, errPlugin := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: []string{"other-plugin"}, SessionKey: "sess-1", DraftID: id,
	})
	for name, e := range map[string]error{"foreign": errForeign, "missing": errMissing, "plugin": errPlugin} {
		if !errors.Is(e, ErrMailDraftAccessDenied) {
			t.Fatalf("%s denial = %v, want ErrMailDraftAccessDenied", name, e)
		}
	}
	if errForeign.Error() != errMissing.Error() || errMissing.Error() != errPlugin.Error() {
		t.Fatalf("denials distinguishable: %q / %q / %q", errForeign, errMissing, errPlugin)
	}
	// A supplied scope filter that mismatches the row denies.
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, WorkspaceID: "w-other", SessionKey: "sess-1", DraftID: id,
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("scope-mismatch get = %v, want denied", err)
	}

	// MCP shape: propose by draft_id alone (empty direct fill).
	proposed, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, SessionKey: "sess-1", DraftID: id, ExpectedRevision: 1,
		Body: strPtrForTest("by id edit"),
	})
	if err != nil || !proposed.DirectFill || proposed.Draft.Body != "by id edit" || proposed.Draft.Revision != 2 {
		t.Fatalf("by-id propose = %+v err=%v", proposed, err)
	}
	if _, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, SessionKey: "sess-other", DraftID: id, ExpectedRevision: 2, Body: strPtrForTest("x"),
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("foreign by-id propose = %v, want denied", err)
	}

	// Optional list filters: a second workspace's linked draft.
	other, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w2", SessionKey: "sess-1",
		Subject: "second ws", Body: "w2 body",
	})
	if err != nil {
		t.Fatalf("CreateLinkedMailDraft w2: %v", err)
	}
	cases := []struct {
		name string
		in   ListLinkedMailDraftsInput
		want []string
	}{
		{"both omitted", ListLinkedMailDraftsInput{AllowedPlugins: allowed, SessionKey: "sess-1", Limit: 10}, []string{id, other.Draft.DraftID}},
		{"workspace only", ListLinkedMailDraftsInput{AllowedPlugins: allowed, WorkspaceID: "w", SessionKey: "sess-1", Limit: 10}, []string{id}},
		{"plugin only", ListLinkedMailDraftsInput{AllowedPlugins: allowed, PluginID: mailTestPlugin, SessionKey: "sess-1", Limit: 10}, []string{id, other.Draft.DraftID}},
		{"scoped", ListLinkedMailDraftsInput{AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w2", SessionKey: "sess-1", Limit: 10}, []string{other.Draft.DraftID}},
	}
	for _, tc := range cases {
		ids := linkedListIDs(t, svc, tc.in)
		gotSet := map[string]bool{}
		for _, gotID := range ids {
			gotSet[gotID] = true
		}
		if len(ids) != len(tc.want) {
			t.Fatalf("%s list = %v, want %v", tc.name, ids, tc.want)
		}
		for _, wantID := range tc.want {
			if !gotSet[wantID] {
				t.Fatalf("%s list = %v, missing %s", tc.name, ids, wantID)
			}
		}
	}
	// Plugin omitted with an empty allowlist denies (fail-closed).
	if _, err := svc.ListLinkedMailDrafts(ctx, ListLinkedMailDraftsInput{SessionKey: "sess-1", Limit: 10}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("plugin-omitted empty-allowlist list = %v, want denied", err)
	}
}

func TestMailDraftAIBeforeCommitLiveRevocation(t *testing.T) {
	// The trusted BeforeCommit hook is the live session-allowlist
	// recheck threaded into the archive commit callback (and, for
	// list/get, at return time). Revoking it mid-flight must deny
	// create/propose/get/list indistinguishably — same sentinel and
	// message as every other denial, with no hook detail leaked and
	// no draft/revision written.
	svc, _, _, _, _ := mailDraftFixture(t)
	ctx := context.Background()
	revoked := false
	var seenPlugins []string
	hook := func(pluginID string) error {
		seenPlugins = append(seenPlugins, pluginID)
		if revoked {
			return errors.New("live allowlist revoked (detail must not leak)")
		}
		return nil
	}
	allowed := []string{mailTestPlugin}

	created, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, BeforeCommit: hook, PluginID: mailTestPlugin,
		WorkspaceID: "w", SessionKey: "sess-1", Body: "live body",
	})
	if err != nil {
		t.Fatalf("create with live hook: %v", err)
	}
	id := created.Draft.DraftID
	if len(seenPlugins) == 0 || seenPlugins[len(seenPlugins)-1] != mailTestPlugin {
		t.Fatalf("hook plugins = %v, want commit with %s", seenPlugins, mailTestPlugin)
	}

	revoked = true
	_, foreignErr := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, SessionKey: "sess-other", DraftID: id,
	})
	denied := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrMailDraftAccessDenied) {
			t.Fatalf("%s after live revoke = %v, want denied", name, err)
		}
		if err.Error() != foreignErr.Error() || strings.Contains(err.Error(), "detail must not leak") {
			t.Fatalf("%s denial distinguishable/leaky: %q vs foreign %q", name, err, foreignErr)
		}
	}
	if _, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, BeforeCommit: hook, PluginID: mailTestPlugin,
		WorkspaceID: "w", SessionKey: "sess-1", Body: "revoked create",
	}); true {
		denied("create", err)
	}
	if _, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, BeforeCommit: hook, SessionKey: "sess-1",
		DraftID: id, ExpectedRevision: 1, Body: strPtrForTest("revoked edit"),
	}); true {
		denied("propose", err)
	}
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, BeforeCommit: hook, SessionKey: "sess-1", DraftID: id,
	}); true {
		denied("get", err)
	}
	if _, err := svc.ListLinkedMailDrafts(ctx, ListLinkedMailDraftsInput{
		AllowedPlugins: allowed, BeforeCommit: hook, PluginID: mailTestPlugin,
		WorkspaceID: "w", SessionKey: "sess-1", Limit: 10,
	}); true {
		denied("list", err)
	}
	if rev := revOfOwnerDraft(t, svc, id); rev != 1 {
		t.Fatalf("revoked operations bumped revision to %d, want 1", rev)
	}
	if rows, err := svc.ListMailDrafts(ctx, mailTestPlugin, "w", 10); err != nil || len(rows) != 1 {
		t.Fatalf("revoked create wrote drafts: %v err=%v, want only the first", rows, err)
	}

	// Restoring the live allowlist restores access at the same revision.
	revoked = false
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, BeforeCommit: hook, SessionKey: "sess-1", DraftID: id,
	}); err != nil {
		t.Fatalf("get after restore: %v", err)
	}
}

func TestMailDraftAICreateDeniedAfterOptOut(t *testing.T) {
	svc, _, cache, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	seedMailDraftSource(t, archive, "inbox")
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", true, false)
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "sent", true, false)
	allowed := []string{mailTestPlugin}

	// Opt-out after the caller's pre-check would have passed: the
	// create must deny and write nothing.
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", false, false)
	if _, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		InReplyTo: "rep", ReplyThreadID: "rt-1", Body: "too late",
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("create after opt-out = %v, want denied", err)
	}
	owner, err := svc.ListMailDrafts(ctx, mailTestPlugin, "w", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(owner) != 0 {
		t.Fatalf("denied create wrote %d drafts, want 0", len(owner))
	}
}
