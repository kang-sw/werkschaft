package wsmailarchive

import (
	"context"
	"errors"
	"testing"
)

// TestBlockedImageMaterializeSanitizedPairsBatchAndGuards proves the
// guarded batch materialization: exact-owner rows whose stored
// mail_meta_json/blocked_images_json still match and whose
// body_html_sanitized is still empty are updated in one transaction;
// cross-owner, duplicate-stale, and replayed items report false without
// touching the stored pair, meta, updated_at, or size.
func TestBlockedImageMaterializeSanitizedPairsBatchAndGuards(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	putLegacy := func(id, meta string) {
		t.Helper()
		m := threadTestMessage(id, "inbox", 1000)
		m.BodyHTMLSanitized = ""
		m.MailMetaJSON = meta
		m.BlockedImagesJSON = "[]"
		putThreadMessage(t, s, m)
	}
	meta1 := `{"body_html":"<p>a</p>"}`
	meta2 := `{"body_html":"<p>b</p>"}`
	putLegacy("m1", meta1)
	putLegacy("m2", meta2)

	get := func(id string) Message {
		t.Helper()
		m, found, err := s.GetMessage(ctx, "p1", "w1", id)
		if err != nil || !found {
			t.Fatalf("GetMessage(%s) found=%v err=%v", id, found, err)
		}
		return m
	}
	before1, before2 := get("m1"), get("m2")

	owner1 := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	owner2 := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m2"}
	pair1 := SanitizedPairMaterialization{
		Owner:                     owner1,
		ExpectedMailMetaJSON:      before1.MailMetaJSON,
		ExpectedBlockedImagesJSON: before1.BlockedImagesJSON,
		BodyHTMLSanitized:         `<p>a</p><img data-blocked-image-id="img-1">`,
		BlockedImagesJSON:         `[{"id":"img-1","original_url":"https://a.example.invalid/1.png"}]`,
	}
	pair2 := SanitizedPairMaterialization{
		Owner:                     owner2,
		ExpectedMailMetaJSON:      before2.MailMetaJSON,
		ExpectedBlockedImagesJSON: before2.BlockedImagesJSON,
		BodyHTMLSanitized:         `<p>b</p><img data-blocked-image-id="img-1">`,
		BlockedImagesJSON:         `[{"id":"img-1","original_url":"https://b.example.invalid/2.png"}]`,
	}
	cross := pair1
	cross.Owner = Owner{PluginID: "p1", WorkspaceExtID: "other", ExtMsgID: "m1"}

	batch := []SanitizedPairMaterialization{pair1, cross, pair2, pair1}
	persisted, err := s.MaterializeSanitizedPairs(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	want := []bool{true, false, true, false}
	if len(persisted) != len(want) {
		t.Fatalf("persisted=%v, want %v", persisted, want)
	}
	for i := range want {
		if persisted[i] != want[i] {
			t.Fatalf("persisted=%v, want %v", persisted, want)
		}
	}

	after1, after2 := get("m1"), get("m2")
	if after1.BodyHTMLSanitized != pair1.BodyHTMLSanitized || after1.BlockedImagesJSON != pair1.BlockedImagesJSON {
		t.Fatalf("m1 pair=%q/%q, want %q/%q", after1.BodyHTMLSanitized, after1.BlockedImagesJSON, pair1.BodyHTMLSanitized, pair1.BlockedImagesJSON)
	}
	if after2.BodyHTMLSanitized != pair2.BodyHTMLSanitized || after2.BlockedImagesJSON != pair2.BlockedImagesJSON {
		t.Fatalf("m2 pair=%q/%q", after2.BodyHTMLSanitized, after2.BlockedImagesJSON)
	}
	if after1.MailMetaJSON != before1.MailMetaJSON || after1.UpdatedAt != before1.UpdatedAt || after1.SizeBytes != before1.SizeBytes {
		t.Fatalf("m1 untouched fields changed: before=%+v after=%+v", before1, after1)
	}
	if after2.MailMetaJSON != before2.MailMetaJSON || after2.UpdatedAt != before2.UpdatedAt || after2.SizeBytes != before2.SizeBytes {
		t.Fatalf("m2 untouched fields changed: before=%+v after=%+v", before2, after2)
	}

	if url, found, err := s.BlockedImageURL(ctx, owner1, "img-1"); err != nil || !found || url != "https://a.example.invalid/1.png" {
		t.Fatalf("BlockedImageURL m1/img-1 = %q found=%v err=%v", url, found, err)
	}
	if url, found, err := s.BlockedImageURL(ctx, cross.Owner, "img-1"); err != nil || found || url != "" {
		t.Fatalf("BlockedImageURL cross-owner = %q found=%v err=%v", url, found, err)
	}

	// Replaying the same batch is stale on every item and changes nothing.
	persisted, err = s.MaterializeSanitizedPairs(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	for i, ok := range persisted {
		if ok {
			t.Fatalf("replay persisted[%d]=true, want all false: %v", i, persisted)
		}
	}
	if got := get("m1"); got.BodyHTMLSanitized != pair1.BodyHTMLSanitized || got.BlockedImagesJSON != pair1.BlockedImagesJSON || got.UpdatedAt != before1.UpdatedAt {
		t.Fatalf("replay changed m1: %+v", got)
	}

	if _, err := s.MaterializeSanitizedPairs(ctx, []SanitizedPairMaterialization{{
		Owner:                     Owner{PluginID: "p1", WorkspaceExtID: "w1", DraftID: "d1"},
		BodyHTMLSanitized:         "<p>x</p>",
		BlockedImagesJSON:         "[]",
		ExpectedMailMetaJSON:      meta1,
		ExpectedBlockedImagesJSON: "[]",
	}}); !errors.Is(err, ErrInvalidOwner) {
		t.Fatalf("draft owner err=%v, want ErrInvalidOwner", err)
	}
	if _, err := s.MaterializeSanitizedPairs(ctx, []SanitizedPairMaterialization{{
		Owner:                     owner1,
		BodyHTMLSanitized:         "<p>x</p>",
		BlockedImagesJSON:         "not-json",
		ExpectedMailMetaJSON:      meta1,
		ExpectedBlockedImagesJSON: pair1.BlockedImagesJSON,
	}}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("invalid blocked JSON err=%v, want ErrInvalidMessage", err)
	}
}
