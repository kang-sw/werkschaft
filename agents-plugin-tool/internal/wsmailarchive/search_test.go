package wsmailarchive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// searchMessage builds one archivable envelope whose FTS-bearing fields can
// each carry a distinct token, so per-column coverage is provable.
func searchMessage(plugin, workspace, folder, id string, sortKey int64, sortKeyText string) Message {
	m := testMessage(Owner{PluginID: plugin, WorkspaceExtID: workspace, ExtMsgID: id}, folder, "plain subject")
	m.SortKey = sortKey
	m.SortKeyText = sortKeyText
	m.SenderName = "plain sender"
	m.SenderEmail = "plain@example.invalid"
	m.RecipientsText = "plain-reader@example.invalid"
	m.PlainFallback = "plain body"
	m.TextMD = "plain body"
	m.Attachments = []AttachmentRef{{Filename: "plain.txt", MIME: "text/plain", SizeBytes: 1}}
	return m
}

func putSearchMessage(t *testing.T, s *Store, m Message) {
	t.Helper()
	if err := s.PutMessage(context.Background(), m); err != nil {
		t.Fatalf("PutMessage %s/%s: %v", m.PluginID, m.ExtMsgID, err)
	}
}

func searchIDs(hits []Message) []string {
	ids := []string{}
	for _, h := range hits {
		ids = append(ids, h.PluginID+"/"+h.WorkspaceExtID+"/"+h.FolderExtID+"/"+h.ExtMsgID)
	}
	return ids
}

func TestStoreSearchFTSColumns(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	m := searchMessage("p1", "w1", "inbox", "m1", 100, "00000000000000000100:00000000000000000001")
	m.Subject = "quixotic quarterly"
	m.SenderName = "Ursula Sendername"
	m.SenderEmail = "ursula@corp.invalid"
	m.RecipientsText = "victor@corp.invalid, wendy@corp.invalid"
	m.PlainFallback = "the xenial body paragraph"
	m.Attachments = []AttachmentRef{{Filename: "zephyr-report.pdf", MIME: "application/pdf", SizeBytes: 3}}
	putSearchMessage(t, s, m)

	for _, term := range []string{"quixotic", "Ursula", "ursula@corp", "victor@corp", "xenial", "zephyr"} {
		page, err := s.Search(ctx, SearchQuery{Query: term, Limit: 10})
		if err != nil {
			t.Fatalf("Search %q: %v", term, err)
		}
		if len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "m1" {
			t.Fatalf("Search %q hits=%+v, want m1 only", term, page.Hits)
		}
		if page.Hits[0].BodyHTMLSanitized != "" {
			t.Fatalf("search must not materialise the sanitized body, got %q", page.Hits[0].BodyHTMLSanitized)
		}
	}
	// Space-separated words are an AND of phrases on the same row.
	page, err := s.Search(ctx, SearchQuery{Query: "quixotic xenial", Limit: 10})
	if err != nil || len(page.Hits) != 1 {
		t.Fatalf("AND search hits=%+v err=%v", page.Hits, err)
	}
	page, err = s.Search(ctx, SearchQuery{Query: "quixotic absentword", Limit: 10})
	if err != nil || len(page.Hits) != 0 || page.NextCursor != "" {
		t.Fatalf("AND-miss search hits=%+v err=%v", page.Hits, err)
	}
	// Empty query matches nothing (never an error, never everything).
	page, err = s.Search(ctx, SearchQuery{Query: "  ", Limit: 10})
	if err != nil || len(page.Hits) != 0 {
		t.Fatalf("empty search hits=%+v err=%v", page.Hits, err)
	}
}

func TestStoreSearchGrantTuplesDenyEmptyAndFilterBeforeLimit(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	allowed := searchMessage("p1", "w1", "inbox", "allowed", 100, "00000000000000000100:00000000000000000001")
	allowed.PlainFallback = "needle allowed body"
	putSearchMessage(t, s, allowed)
	denied := searchMessage("p1", "w1", "secret", "denied", 200, "00000000000000000200:00000000000000000001")
	denied.PlainFallback = "needle denied body"
	putSearchMessage(t, s, denied)

	// Explicit grant set: the denied folder's (newer) hit is filtered in
	// SQL before LIMIT, so the allowed hit fills the single slot.
	page, err := s.Search(ctx, SearchQuery{
		Folders: []Folder{{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}},
		Query:   "needle", Limit: 1,
	})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "allowed" || page.NextCursor != "" {
		t.Fatalf("granted search hits=%+v cursor=%q err=%v", page.Hits, page.NextCursor, err)
	}
	// Deny empty grants: a non-nil empty grant set (and a set of only
	// incomplete tuples) matches nothing, even though rows exist.
	for _, folders := range [][]Folder{{}, {{PluginID: "p1"}}} {
		page, err = s.Search(ctx, SearchQuery{Folders: folders, Query: "needle", Limit: 10})
		if err != nil || len(page.Hits) != 0 || page.NextCursor != "" {
			t.Fatalf("empty-grant search hits=%+v err=%v", page.Hits, err)
		}
	}
	// Filter fields narrow within the grant set.
	page, err = s.Search(ctx, SearchQuery{
		Folders: []Folder{
			{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"},
			{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "secret"},
		},
		FolderExtID: "secret",
		Query:       "needle", Limit: 10,
	})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "denied" {
		t.Fatalf("filtered search hits=%+v err=%v", page.Hits, err)
	}
	// Nil Folders is the trusted-owner unscoped form (still FTS+LIMIT bounded).
	page, err = s.Search(ctx, SearchQuery{Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 2 {
		t.Fatalf("unscoped owner search hits=%+v err=%v", page.Hits, err)
	}
}

func TestStoreSearchCursorUsesExactSortTextWithSeqTiebreak(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	// Same integer ts, seq 002 vs 010: exact-text order puts seq 010 first
	// even though its ext_msg_id sorts last; integer-only ordering (with
	// ext_msg_id tiebreak) would reverse them.
	newer := searchMessage("p1", "w1", "inbox", "aaa", 100, "00000000000000000100:00000000000000000010")
	newer.PlainFallback = "needle seq ten"
	putSearchMessage(t, s, newer)
	older := searchMessage("p1", "w1", "inbox", "zzz", 100, "00000000000000000100:00000000000000000002")
	older.PlainFallback = "needle seq two"
	putSearchMessage(t, s, older)
	// Same sort text and ext_msg_id in another plugin: plugin_id DESC breaks
	// the tie across stores, so the cursor must carry all five components.
	other := searchMessage("p2", "w1", "inbox", "aaa", 100, "00000000000000000100:00000000000000000010")
	other.PlainFallback = "needle other plugin"
	putSearchMessage(t, s, other)

	want := []string{"p2/w1/inbox/aaa", "p1/w1/inbox/aaa", "p1/w1/inbox/zzz"}
	got := []string{}
	cursor := ""
	for i := 0; i < 5; i++ {
		page, err := s.Search(ctx, SearchQuery{Query: "needle", Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		if len(page.Hits) != 1 {
			t.Fatalf("page %d hits=%+v cursor=%q", i, page.Hits, page.NextCursor)
		}
		hit := page.Hits[0]
		got = append(got, hit.PluginID+"/"+hit.WorkspaceExtID+"/"+hit.FolderExtID+"/"+hit.ExtMsgID)
		if page.NextCursor == "" {
			if i != len(want)-1 {
				t.Fatalf("cursor ended early at page %d, got=%v want=%v", i, got, want)
			}
			break
		}
		var tuple []string
		if err := json.Unmarshal([]byte(page.NextCursor), &tuple); err != nil {
			t.Fatalf("cursor %q: %v", page.NextCursor, err)
		}
		wantTuple := []string{hit.CanonicalSortKeyText(), hit.ExtMsgID, hit.PluginID, hit.WorkspaceExtID, hit.FolderExtID}
		if strings.Join(tuple, "\x00") != strings.Join(wantTuple, "\x00") {
			t.Fatalf("cursor tuple=%v want=%v", tuple, wantTuple)
		}
		cursor = page.NextCursor
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("paginated order=%v want=%v", got, want)
	}
}

func TestStoreSearchRetentionAndDraftExclusion(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	m := searchMessage("p1", "w1", "inbox", "kept", 100, "00000000000000000100:00000000000000000001")
	m.PlainFallback = "needle retained after server purge"
	putSearchMessage(t, s, m)
	if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", "kept", "inbox", time.Unix(1700000000, 0).UTC()); err != nil {
		t.Fatalf("MarkMessageServerDeleted: %v", err)
	}
	drafty := searchMessage("p1", "w1", "drafts", "draftfolder", 300, "00000000000000000300:00000000000000000001")
	drafty.FolderRole = "drafts"
	drafty.PlainFallback = "needle in drafts folder"
	putSearchMessage(t, s, drafty)
	if _, err := s.CreateDraft(ctx, Draft{
		PluginID: "p1", WorkspaceExtID: "w1", Subject: "needle draft subject", Body: "needle draft body",
	}); err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}

	page, err := s.Search(ctx, SearchQuery{Query: "needle", Limit: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	ids := searchIDs(page.Hits)
	if len(ids) != 1 || ids[0] != "p1/w1/inbox/kept" {
		t.Fatalf("hits=%v, want only the retained deleted-on-server mail (no drafts)", ids)
	}
	if page.Hits[0].ServerState != ServerStateDeleted {
		t.Fatalf("retained hit state=%q, want %q", page.Hits[0].ServerState, ServerStateDeleted)
	}
}

func TestStoreSearchInvalidCursor(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	putSearchMessage(t, s, searchMessage("p1", "w1", "inbox", "m1", 100, "00000000000000000100:00000000000000000001"))
	for _, cursor := range []string{
		"not-json",
		`["only","three","items"]`,
		`[1,2,3,4,5]`,
		`["a",null,"c","d","e"]`,
	} {
		_, err := s.Search(ctx, SearchQuery{Query: "plain", Cursor: cursor, Limit: 1})
		if !errors.Is(err, ErrInvalidSearchCursor) {
			t.Fatalf("cursor %q err=%v, want ErrInvalidSearchCursor", cursor, err)
		}
	}
}

// A grant set wider than SQLite's expression-depth limit must still match:
// the last tuple's hit is returned and a denied folder (newest of all) never
// leaks in to fill the page.
func TestStoreSearchManyGrantTuples(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const grantCount = 1100
	folders := make([]Folder, 0, grantCount)
	for i := 0; i < grantCount; i++ {
		folders = append(folders, Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: fmt.Sprintf("folder-%04d", i)})
	}
	first := searchMessage("p1", "w1", "folder-0000", "first", 100, "00000000000000000100:00000000000000000001")
	first.PlainFallback = "needle first granted"
	putSearchMessage(t, s, first)
	last := searchMessage("p1", "w1", "folder-1099", "last", 200, "00000000000000000200:00000000000000000001")
	last.PlainFallback = "needle last granted"
	putSearchMessage(t, s, last)
	denied := searchMessage("p1", "w1", "folder-denied", "denied", 300, "00000000000000000300:00000000000000000001")
	denied.PlainFallback = "needle denied folder"
	putSearchMessage(t, s, denied)

	page, err := s.Search(ctx, SearchQuery{Folders: folders, Query: "needle", Limit: 10})
	if err != nil {
		t.Fatalf("Search with %d grant tuples: %v", grantCount, err)
	}
	got := searchIDs(page.Hits)
	want := []string{"p1/w1/folder-1099/last", "p1/w1/folder-0000/first"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("hits=%v want=%v (last granted tuple must match, denied must not)", got, want)
	}
	if page.NextCursor != "" {
		t.Fatalf("cursor=%q, want none", page.NextCursor)
	}
}

// Grants and filters match IDs byte-exact: a grant (or filter) for
// " folder" must not widen to folder "folder", and vice versa.
func TestStoreSearchSpacedFolderGrantExact(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	spaced := searchMessage("p1", "w1", " inbox", "space-mail", 100, "00000000000000000100:00000000000000000001")
	spaced.PlainFallback = "needle spaced body"
	putSearchMessage(t, s, spaced)
	plain := searchMessage("p1", "w1", "inbox", "plain-mail", 200, "00000000000000000200:00000000000000000001")
	plain.PlainFallback = "needle plain body"
	putSearchMessage(t, s, plain)

	for _, tc := range []struct{ grant, wantID string }{
		{" inbox", "space-mail"},
		{"inbox", "plain-mail"},
	} {
		page, err := s.Search(ctx, SearchQuery{
			Folders: []Folder{{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: tc.grant}},
			Query:   "needle", Limit: 10,
		})
		if err != nil || len(page.Hits) != 1 || page.Hits[0].ExtMsgID != tc.wantID || page.Hits[0].FolderExtID != tc.grant {
			t.Fatalf("grant %q hits=%+v err=%v, want only %s", tc.grant, page.Hits, err, tc.wantID)
		}
	}
	// Scalar filters are byte-exact too: a spaced plugin filter matches
	// no row instead of being trimmed onto p1.
	page, err := s.Search(ctx, SearchQuery{PluginID: " p1", Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 0 {
		t.Fatalf("spaced-plugin filter hits=%+v err=%v, want none", page.Hits, err)
	}
	page, err = s.Search(ctx, SearchQuery{FolderExtID: " inbox", Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "space-mail" {
		t.Fatalf("spaced-folder filter hits=%+v err=%v, want space-mail only", page.Hits, err)
	}
}
