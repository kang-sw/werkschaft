package wsmailarchive

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// oldAttachmentRef mirrors the pre-ContentID typed ref an older binary's
// trim re-marshals: no content_id field, so encoding drops every token.
type oldAttachmentRef struct {
	Filename     string `json:"filename"`
	MIME         string `json:"mime"`
	SizeBytes    int64  `json:"size_bytes"`
	SHA256       string `json:"sha256,omitempty"`
	ExtRef       string `json:"ext_ref,omitempty"`
	URL          string `json:"url,omitempty"`
	ExternalLink bool   `json:"external_link,omitempty"`
	BlobID       string `json:"blob_id,omitempty"`
}

func resolveCIDRefsForTest(refs []AttachmentRef, ref string) string {
	for _, r := range refs {
		if r.ContentID != "" && r.ContentID == ref && r.SHA256 != "" {
			return r.SHA256
		}
	}
	seen := map[string]bool{}
	for _, r := range refs {
		if r.ContentID != "" && r.SHA256 != "" && strings.EqualFold(r.ContentID, ref) {
			seen[r.SHA256] = true
		}
	}
	if len(seen) == 1 {
		for sha := range seen {
			return sha
		}
	}
	return ""
}

func contentIDsOf(refs []AttachmentRef) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.ContentID
	}
	return out
}

func mirrorOf(t *testing.T, metaJSON string) map[string]string {
	t.Helper()
	var meta struct {
		InlineCIDs map[string]string `json:"inline_cids"`
	}
	if err := json.Unmarshal([]byte(metaJSON), &meta); err != nil {
		t.Fatalf("mail_meta_json=%q: %v", metaJSON, err)
	}
	return meta.InlineCIDs
}

// oldTrimRewrite simulates an older binary's trim: attachments_json is
// re-marshaled through the ContentID-less typed ref keeping only keepIdx
// entries, while mail_meta_json is left byte-identical.
func oldTrimRewrite(t *testing.T, s *Store, owner Owner, keepIdx ...int) {
	t.Helper()
	ctx := context.Background()
	var attachmentsJSON, metaJSON string
	if err := s.db.QueryRowContext(ctx,
		`SELECT attachments_json, mail_meta_json FROM mail_archive_messages
		 WHERE plugin_id=? AND workspace_ext_id=? AND ext_msg_id=?`,
		owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID).Scan(&attachmentsJSON, &metaJSON); err != nil {
		t.Fatalf("read stored row: %v", err)
	}
	var all []oldAttachmentRef
	if err := json.Unmarshal([]byte(attachmentsJSON), &all); err != nil {
		t.Fatalf("decode stored attachments_json=%s: %v", attachmentsJSON, err)
	}
	kept := make([]oldAttachmentRef, 0, len(keepIdx))
	for _, idx := range keepIdx {
		kept = append(kept, all[idx])
	}
	rewritten, err := json.Marshal(kept)
	if err != nil {
		t.Fatalf("marshal old refs: %v", err)
	}
	if strings.Contains(string(rewritten), "content_id") {
		t.Fatalf("old rewrite unexpectedly carries content_id: %s", rewritten)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE mail_archive_messages SET attachments_json=? WHERE plugin_id=? AND workspace_ext_id=? AND ext_msg_id=?`,
		string(rewritten), owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID); err != nil {
		t.Fatalf("old trim rewrite: %v", err)
	}
	var metaAfter string
	if err := s.db.QueryRowContext(ctx,
		`SELECT mail_meta_json FROM mail_archive_messages WHERE plugin_id=? AND workspace_ext_id=? AND ext_msg_id=?`,
		owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID).Scan(&metaAfter); err != nil {
		t.Fatalf("re-read meta: %v", err)
	}
	if metaAfter != metaJSON {
		t.Fatalf("old trim rewrite touched mail_meta_json %q -> %q", metaJSON, metaAfter)
	}
}

func putCIDMessage(t *testing.T, s *Store, owner Owner, refs []AttachmentRef) Message {
	t.Helper()
	msg := testMessage(owner, "inbox", "cid subject "+owner.ExtMsgID)
	msg.Attachments = refs
	msg.MailMetaJSON = `{"subject":"cid subject"}`
	if err := s.PutMessage(context.Background(), msg); err != nil {
		t.Fatalf("PutMessage(%s): %v", owner.ExtMsgID, err)
	}
	return msg
}

func cidRef(filename string, blob Blob, cid string) AttachmentRef {
	return AttachmentRef{Filename: filename, MIME: "image/png", SizeBytes: blob.SizeBytes, SHA256: blob.SHA256, ContentID: cid}
}

func TestCIDInvalidTokenSilentDropAtPut(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-invalid"}
	blob := mustPutBlob(t, s, owner, []byte("cid-payload"))
	putCIDMessage(t, s, owner, []AttachmentRef{
		cidRef("a.png", blob, "<cid:ok@x>"),             // both strip orders, either order ok
		cidRef("b.png", blob, strings.Repeat("a", 257)), // oversized: dropped
		cidRef("c.png", blob, "bad token"),              // invalid char: dropped
		cidRef("d.png", blob, "ok@x"),                   // exact duplicate: dropped
		{Filename: "ext.zip", URL: "https://example.com/x.zip", ExternalLink: true, ContentID: "ext@x"}, // no sha: dropped
	})
	got, found := mustGetMessage(t, s, "p1", "w1", "m-invalid")
	if !found {
		t.Fatal("message not found")
	}
	want := []string{"ok@x", "", "", "", ""}
	for i, ref := range got.Attachments {
		if ref.ContentID != want[i] {
			t.Fatalf("attachment[%d] cid=%q, want %q (%+v)", i, ref.ContentID, want[i], got.Attachments)
		}
	}
	mirror := mirrorOf(t, got.MailMetaJSON)
	if len(mirror) != 1 || mirror["ok@x"] != blob.SHA256 {
		t.Fatalf("inline_cids=%v, want only ok@x->%s", mirror, blob.SHA256)
	}
}

func TestCIDTrimRealStripPreservesSurvivor(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-trim"}
	small := mustPutBlob(t, s, owner, makePayload(10))
	big := mustPutBlob(t, s, owner, makePayload(3000))
	putTrimMessage(t, s, owner, "inbox", "2023-01-01T00:00:00.000000000Z", []AttachmentRef{
		cidRef("small.png", small, "small@x"),
		cidRef("big.png", big, "big@x"),
	}, small.SizeBytes+big.SizeBytes)

	before, _ := mustGetMessage(t, s, "p1", "w1", "m-trim")
	if got := contentIDsOf(before.Attachments); len(got) != 2 || got[0] != "small@x" || got[1] != "big@x" {
		t.Fatalf("before trim cids=%v", got)
	}

	real := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox"},
		AttachmentsOverBytes: 1000, DryRun: false,
	})
	if real.DeletedMessages != 0 {
		t.Fatalf("trim deleted envelope: %+v", real)
	}
	got, found := mustGetMessage(t, s, "p1", "w1", "m-trim")
	if !found || len(got.Attachments) != 1 || got.Attachments[0].Filename != "small.png" {
		t.Fatalf("after trim attachments=%+v found=%v", got.Attachments, found)
	}
	if got.Attachments[0].ContentID != "small@x" || got.Attachments[0].SHA256 != small.SHA256 {
		t.Fatalf("survivor ref=%+v, want small@x/%s", got.Attachments[0], small.SHA256)
	}
	if sha := resolveCIDRefsForTest(got.Attachments, "small@x"); sha != small.SHA256 {
		t.Fatalf("resolve small@x=%q, want %s", sha, small.SHA256)
	}
	if sha := resolveCIDRefsForTest(got.Attachments, "big@x"); sha != "" {
		t.Fatalf("resolve stripped big@x=%q, want inert", sha)
	}
	if mirror := mirrorOf(t, got.MailMetaJSON); mirror["small@x"] != small.SHA256 {
		t.Fatalf("survivor mirror lost after trim: %v meta=%s", mirror, got.MailMetaJSON)
	}
}

func TestCIDOldTrimRewriteRecoveryLexicographic(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-old"}
	blobA := mustPutBlob(t, s, owner, []byte("payload-a"))
	blobB := mustPutBlob(t, s, owner, []byte("payload-b"))
	blobC := mustPutBlob(t, s, owner, []byte("payload-c"))
	blobD := mustPutBlob(t, s, owner, []byte("payload-d"))
	putCIDMessage(t, s, owner, []AttachmentRef{
		cidRef("zebra.png", blobA, "zebra@x"),
		cidRef("alpha.png", blobA, "alpha@x"), // same sha, second token
		cidRef("logo-b.png", blobB, "Logo"),
		cidRef("logo-c.png", blobC, "LOGO"), // case-colliding, different sha
		cidRef("logo-d.png", blobD, "Logo"), // exact dup of Logo: settled dropped at Put
	})

	before, _ := mustGetMessage(t, s, "p1", "w1", "m-old")
	if got := contentIDsOf(before.Attachments); strings.Join(got, ",") != "zebra@x,alpha@x,Logo,LOGO," {
		t.Fatalf("before old trim cids=%v", got)
	}
	queries := []string{"alpha@x", "zebra@x", "ALPHA@X", "Logo", "LOGO", "logo"}
	beforeResolve := map[string]string{}
	for _, q := range queries {
		beforeResolve[q] = resolveCIDRefsForTest(before.Attachments, q)
	}
	if beforeResolve["logo"] != "" || beforeResolve["Logo"] != blobB.SHA256 || beforeResolve["LOGO"] != blobC.SHA256 {
		t.Fatalf("before resolutions=%v, want logo inert, Logo->B, LOGO->C", beforeResolve)
	}

	oldTrimRewrite(t, s, owner, 0, 1, 2, 3, 4)

	// Per Decision 3: same-sha tokens are reassigned in lexicographic order
	// to the lacking refs in attachment order (alpha lands on ref 0), while
	// every cid: resolution is unchanged. Repeat projections must be stable.
	wantCIDs := []string{"alpha@x", "zebra@x", "Logo", "LOGO", ""}
	for repeat := 0; repeat < 3; repeat++ {
		got, found := mustGetMessage(t, s, "p1", "w1", "m-old")
		if !found {
			t.Fatal("message lost after old trim rewrite")
		}
		if cids := contentIDsOf(got.Attachments); strings.Join(cids, ",") != strings.Join(wantCIDs, ",") {
			t.Fatalf("repeat %d recovered cids=%v, want %v", repeat, cids, wantCIDs)
		}
		for _, q := range queries {
			if after := resolveCIDRefsForTest(got.Attachments, q); after != beforeResolve[q] {
				t.Fatalf("repeat %d resolve(%q)=%q, before=%q", repeat, q, after, beforeResolve[q])
			}
		}
		if got.Attachments[4].ContentID != "" {
			t.Fatalf("repeat %d exact-duplicate ref revived: %+v", repeat, got.Attachments[4])
		}
	}

	// Recovery is deterministic across repeated pure passes (map order free).
	meta := mustGetMessageRawMeta(t, s, owner)
	for pass := 0; pass < 5; pass++ {
		refs := []AttachmentRef{
			cidRef("zebra.png", blobA, ""), cidRef("alpha.png", blobA, ""),
			cidRef("logo-b.png", blobB, ""), cidRef("logo-c.png", blobC, ""),
			cidRef("logo-d.png", blobD, ""),
		}
		refs = recoverInlineCIDs(meta, refs)
		if cids := contentIDsOf(refs); strings.Join(cids, ",") != strings.Join(wantCIDs, ",") {
			t.Fatalf("pass %d recovered=%v, want %v", pass, cids, wantCIDs)
		}
	}
}

func mustGetMessageRawMeta(t *testing.T, s *Store, owner Owner) string {
	t.Helper()
	var meta string
	if err := s.db.QueryRowContext(context.Background(),
		`SELECT mail_meta_json FROM mail_archive_messages WHERE plugin_id=? AND workspace_ext_id=? AND ext_msg_id=?`,
		owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID).Scan(&meta); err != nil {
		t.Fatalf("read meta: %v", err)
	}
	return meta
}

func TestCIDOldTrimPartialRecovery(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-partial"}
	blobA := mustPutBlob(t, s, owner, []byte("partial-a"))
	blobB := mustPutBlob(t, s, owner, []byte("partial-b"))
	putCIDMessage(t, s, owner, []AttachmentRef{
		cidRef("beta.png", blobA, "beta@x"),
		cidRef("alpha.png", blobA, "alpha@x"),
		cidRef("solo.png", blobB, "solo@x"),
	})

	// Old trim strips ref 0 (beta) and rewrites survivors without tokens.
	oldTrimRewrite(t, s, owner, 1, 2)

	for repeat := 0; repeat < 2; repeat++ {
		got, found := mustGetMessage(t, s, "p1", "w1", "m-partial")
		if !found || len(got.Attachments) != 2 {
			t.Fatalf("repeat %d attachments=%+v found=%v", repeat, got.Attachments, found)
		}
		// The sole surviving A ref takes the lexicographically first A token.
		if cids := contentIDsOf(got.Attachments); strings.Join(cids, ",") != "alpha@x,solo@x" {
			t.Fatalf("repeat %d partial cids=%v, want [alpha@x solo@x]", repeat, cids)
		}
		if sha := resolveCIDRefsForTest(got.Attachments, "alpha@x"); sha != blobA.SHA256 {
			t.Fatalf("repeat %d resolve alpha@x=%q, want A", repeat, sha)
		}
		if sha := resolveCIDRefsForTest(got.Attachments, "solo@x"); sha != blobB.SHA256 {
			t.Fatalf("repeat %d resolve solo@x=%q, want B", repeat, sha)
		}
		if sha := resolveCIDRefsForTest(got.Attachments, "beta@x"); sha != "" {
			t.Fatalf("repeat %d stripped beta@x resolved to %q, want inert", repeat, sha)
		}
	}
}

func TestCIDDeletedRetentionPreservesContentID(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-del"}
	blob := mustPutBlob(t, s, owner, []byte("keep-cid"))
	live := testMessage(owner, "inbox", "Keep subject")
	live.Attachments = []AttachmentRef{cidRef("keep.png", blob, "keep@x")}
	live.MailMetaJSON = `{"subject":"Keep subject"}`
	if err := s.PutMessage(ctx, live); err != nil {
		t.Fatalf("PutMessage live: %v", err)
	}

	deleted := Message{
		PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-del", FolderExtID: "inbox",
		SortKey: live.SortKey, SortKeyText: live.SortKeyText,
		ServerDeletedAt: "2026-12-21T02:00:00.000000000Z",
	}
	if err := s.PutMessage(ctx, deleted); err != nil {
		t.Fatalf("PutMessage deleted: %v", err)
	}
	got, found := mustGetMessage(t, s, "p1", "w1", "m-del")
	if !found || got.ServerState != ServerStateDeleted {
		t.Fatalf("deleted envelope=%+v found=%v", got, found)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].ContentID != "keep@x" || got.Attachments[0].SHA256 != blob.SHA256 {
		t.Fatalf("deleted retention lost CID: %+v", got.Attachments)
	}
	if mirror := mirrorOf(t, got.MailMetaJSON); mirror["keep@x"] != blob.SHA256 {
		t.Fatalf("deleted retention lost mirror: %v meta=%s", mirror, got.MailMetaJSON)
	}

	// Recovery still works on the retained deleted row after an old rewrite.
	oldTrimRewrite(t, s, owner, 0)
	got, _ = mustGetMessage(t, s, "p1", "w1", "m-del")
	if len(got.Attachments) != 1 || got.Attachments[0].ContentID != "keep@x" {
		t.Fatalf("deleted+oldtrim recovered=%+v, want keep@x", got.Attachments)
	}
}
