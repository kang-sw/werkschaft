package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

// resolveCIDForTest mirrors Decision 3 resolution over projected chat
// attachments: exact token first, else case-insensitive only when every
// match names one distinct sha256.
func resolveCIDForTest(atts []Attachment, ref string) string {
	for _, a := range atts {
		if a.ContentID != "" && a.ContentID == ref && a.SHA256 != "" {
			return a.SHA256
		}
	}
	seen := map[string]bool{}
	for _, a := range atts {
		if a.ContentID != "" && a.SHA256 != "" && strings.EqualFold(a.ContentID, ref) {
			seen[a.SHA256] = true
		}
	}
	if len(seen) == 1 {
		for sha := range seen {
			return sha
		}
	}
	return ""
}

func projectedAttachmentsJSON(t *testing.T, env *mailArchiveTestEnv, msgID string) string {
	t.Helper()
	var raw string
	err := env.cache.WithReadTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT attachments_json FROM chat_messages WHERE plugin_id=? AND ext_msg_id=?`,
			mailTestPlugin, msgID).Scan(&raw)
	})
	if err != nil {
		t.Fatalf("projected attachments for %s: %v", msgID, err)
	}
	return raw
}

func archiveAttachment(t *testing.T, env *mailArchiveTestEnv, msgID string, idx int) (extRef, url string, external bool, sha, contentID string) {
	t.Helper()
	got, found, err := env.archive.GetMessage(context.Background(), mailTestPlugin, "w", msgID)
	if err != nil || !found {
		t.Fatalf("GetMessage(%s) found=%v err=%v", msgID, found, err)
	}
	if idx >= len(got.Attachments) {
		t.Fatalf("GetMessage(%s) attachments=%+v, no index %d", msgID, got.Attachments, idx)
	}
	ref := got.Attachments[idx]
	return ref.ExtRef, ref.URL, ref.ExternalLink, ref.SHA256, ref.ContentID
}

func TestExternalLinkAttachmentSchemaViaCacheUpsert(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))

	valid := []struct {
		name       string
		att        map[string]any
		wantURL    string
		wantExtRef string
	}{
		{"bool link url", map[string]any{"external_link": true, "url": "https://example.com/a.zip"}, "https://example.com/a.zip", ""},
		{"bool link external_url", map[string]any{"external_link": true, "external_url": "https://example.com/b.zip"}, "https://example.com/b.zip", ""},
		{"string link only", map[string]any{"external_link": "https://example.com/c.zip"}, "https://example.com/c.zip", ""},
		{"string link url wins", map[string]any{"external_link": "https://str.example/d.zip", "url": "https://url.example/d.zip"}, "https://url.example/d.zip", ""},
		{"legacy full ext_ref only", map[string]any{"ext_ref": "https://files.example.invalid/big.zip", "filename": "big.zip", "mime": "application/zip", "size_bytes": int64(999), "external_link": true}, "https://files.example.invalid/big.zip", "https://files.example.invalid/big.zip"},
		{"legacy fields plus url", map[string]any{"ext_ref": "blob:legacy", "filename": "big.zip", "mime": "application/zip", "size_bytes": int64(999), "external_link": true, "url": "https://example.com/e.zip"}, "https://example.com/e.zip", "blob:legacy"},
		{"link only optional fields typed", map[string]any{"external_link": true, "url": "https://example.com/f.zip", "filename": "f.zip", "mime": "application/zip", "size_bytes": int64(12)}, "https://example.com/f.zip", ""},
		{"link only content_id string", map[string]any{"external_link": true, "url": "https://example.com/g.zip", "content_id": "ext@x"}, "https://example.com/g.zip", ""},
	}
	for i, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			msgID := fmt.Sprintf("ext-valid-%d", i)
			upsertBatch(ctx, t, env.cache, mailTestPlugin,
				mailMessageRecord("inbox", msgID, map[string]any{"attachments": []any{tc.att}}))
			extRef, url, external, sha, _ := archiveAttachment(t, env, msgID, 0)
			if !external || sha != "" || url != tc.wantURL || extRef != tc.wantExtRef {
				t.Fatalf("archive ref ext_ref=%q url=%q external=%v sha=%q, want url=%q ext_ref=%q external link-only",
					extRef, url, external, sha, tc.wantURL, tc.wantExtRef)
			}
			if tc.name == "string link only" {
				// Chat projection canonicalizes string external_link to bool + url.
				raw := projectedAttachmentsJSON(t, env, msgID)
				if !strings.Contains(raw, `"external_link":true`) || strings.Contains(raw, `"external_link":"`) {
					t.Fatalf("projected attachments = %s, want bool external_link", raw)
				}
				var atts []Attachment
				if err := json.Unmarshal([]byte(raw), &atts); err != nil || len(atts) != 1 ||
					!atts[0].ExternalLink || atts[0].URL != "https://example.com/c.zip" {
					t.Fatalf("projected decoded = %+v err=%v raw=%s", atts, err, raw)
				}
			}
		})
	}

	legacy := func() map[string]any {
		return map[string]any{"ext_ref": "blob:x", "filename": "n.txt", "mime": "text/plain", "size_bytes": int64(3)}
	}
	with := func(base map[string]any, k string, v any) map[string]any {
		base[k] = v
		return base
	}
	invalid := []struct {
		name string
		att  map[string]any
		want string
	}{
		{"null content_id", with(legacy(), "content_id", nil), "content_id"},
		{"numeric content_id", with(legacy(), "content_id", 42), "content_id"},
		{"bool content_id", with(legacy(), "content_id", true), "content_id"},
		{"object content_id", with(legacy(), "content_id", map[string]any{"a": 1}), "content_id"},
		{"link only missing url", map[string]any{"external_link": true}, "external_link"},
		{"link javascript url", map[string]any{"external_link": true, "url": "javascript:alert(1)"}, "external_link"},
		{"link file url", map[string]any{"external_link": true, "url": "file:///etc/passwd"}, "external_link"},
		{"link hostless url", map[string]any{"external_link": true, "url": "https://"}, "external_link"},
		{"link hostless port url", map[string]any{"external_link": true, "url": "https://:443/x"}, "external_link"},
		{"string true not relaxing", map[string]any{"external_link": "true"}, ""},
		{"string ftp not relaxing", map[string]any{"external_link": "ftp://example.com/x.zip"}, ""},
		{"regular missing size", map[string]any{"ext_ref": "blob:x", "filename": "n.txt", "mime": "text/plain"}, ""},
		{"regular missing filename", map[string]any{"ext_ref": "blob:x", "mime": "text/plain", "size_bytes": int64(3)}, ""},
		{"regular size string", with(legacy(), "size_bytes", "12"), ""},
		{"external filename numeric", map[string]any{"external_link": true, "url": "https://example.com/a.zip", "filename": 42}, "filename"},
		{"external size string", map[string]any{"external_link": true, "url": "https://example.com/a.zip", "size_bytes": "12"}, "size_bytes"},
		{"external ext_ref null", map[string]any{"external_link": true, "url": "https://example.com/a.zip", "ext_ref": nil}, "ext_ref"},
		{"external url numeric", map[string]any{"external_link": true, "url": 42}, "url"},
		{"regular thumb numeric", with(legacy(), "thumb_ext_ref", 42), "thumb_ext_ref"},
		{"regular blob_id object", with(legacy(), "blob_id", map[string]any{}), "blob_id"},
		{"regular cid plus thumb numeric", with(with(legacy(), "content_id", "ok@x"), "thumb_ext_ref", 42), "thumb_ext_ref"},
	}
	for i, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			msgID := fmt.Sprintf("ext-invalid-%d", i)
			result, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{
				mailMessageRecord("inbox", msgID, map[string]any{"attachments": []any{tc.att}}),
			}})
			if err != nil {
				t.Fatalf("Upsert err = %v, want per-record rejection", err)
			}
			if result.Applied != 0 || len(result.Rejected) != 1 {
				t.Fatalf("result=%+v, want one rejection", result)
			}
			rej := result.Rejected[0]
			if rej.Index != 0 || rej.Code != -32602 { // wsext.JSONRPCInvalidParams
				t.Fatalf("rejection=%+v, want index 0 code -32602", rej)
			}
			if tc.want != "" && !strings.Contains(rej.Message, tc.want) {
				t.Fatalf("rejection message=%q, want containing %q", rej.Message, tc.want)
			}
			if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", msgID); err != nil || found {
				t.Fatalf("rejected message archived found=%v err=%v", found, err)
			}
		})
	}
}

func TestAttachmentCIDIngestNormalizationDedupAndProjection(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))

	stage := func(ref, payload string) (blobID, sha string, size int64) {
		t.Helper()
		meta, err := env.blobs.StageDirect(ctx, mailTestPlugin, ref, "image/png", "img.png", wsext.BlobPurposeFull, []byte(payload))
		if err != nil {
			t.Fatalf("StageDirect(%s): %v", ref, err)
		}
		return meta.BlobID, meta.SHA256, meta.SizeBytes
	}
	bidA, shaA, sizeA := stage("cid:att-a", "payload-a")
	bidB, shaB, sizeB := stage("cid:att-b", "payload-b")
	bidC, shaC, sizeC := stage("cid:att-c", "payload-c")
	bidD, shaD, sizeD := stage("cid:att-d", "payload-d")
	bidE, shaE, sizeE := stage("cid:att-e", "payload-e")
	bidF, shaF, sizeF := stage("cid:att-f", "payload-f")

	blobAtt := func(blobID string, size int64, cid any) map[string]any {
		m := map[string]any{"ext_ref": "blob:" + blobID, "blob_id": blobID, "filename": "img.png", "mime": "image/png", "size_bytes": size}
		if cid != nil {
			m["content_id"] = cid
		}
		return m
	}
	long256 := strings.Repeat("b", 256)
	atts := []any{
		blobAtt(bidA, sizeA, " <CID:Logo@Example.com> "), // normalized, first wins
		blobAtt(bidB, sizeB, "Logo@Example.com"),         // exact dup, different sha: dropped
		blobAtt(bidA, sizeA, "second@x"),                 // same sha, new token: kept
		blobAtt(bidC, sizeC, "LOGO@EXAMPLE.COM"),         // case-colliding token: kept
		blobAtt(bidD, sizeD, "bad token!"),               // invalid chars: silently dropped
		blobAtt(bidD, sizeD, strings.Repeat("a", 257)),   // oversized: silently dropped
		blobAtt(bidE, sizeE, long256),                    // 256 bytes: kept
		blobAtt(bidE, sizeE, "x"),                        // 1 byte, same sha: kept
		blobAtt(bidF, sizeF, "cid:<bad/token>"),          // invalid after strip: dropped
		map[string]any{"external_link": true, "url": "https://example.com/ext.zip", "content_id": "ext@x"}, // no sha: dropped
	}
	wantCIDs := []string{"Logo@Example.com", "", "second@x", "LOGO@EXAMPLE.COM", "", "", long256, "x", "", ""}
	wantSHAs := []string{shaA, shaB, shaA, shaC, shaD, shaD, shaE, shaE, shaF, ""}

	record := mailMessageRecord("inbox", "cid-m1", map[string]any{
		"attachments": atts,
		"mail_meta": map[string]any{
			"subject": "Quarterly report", "to": []any{"reader@example.invalid"},
			// Untrusted adapter mirror: must be ignored/regenerated.
			"inline_cids": map[string]any{"evil@x": shaB, "Logo@Example.com": shaB},
		},
	})
	upsertBatch(ctx, t, env.cache, mailTestPlugin, record)

	got, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "cid-m1")
	if err != nil || !found {
		t.Fatalf("GetMessage found=%v err=%v", found, err)
	}
	if len(got.Attachments) != len(wantCIDs) {
		t.Fatalf("attachments=%+v", got.Attachments)
	}
	for i, ref := range got.Attachments {
		if ref.ContentID != wantCIDs[i] || ref.SHA256 != wantSHAs[i] {
			t.Fatalf("attachment[%d] cid=%q sha=%q, want cid=%q sha=%q (ref %+v)", i, ref.ContentID, ref.SHA256, wantCIDs[i], wantSHAs[i], ref)
		}
	}

	// Trusted mirror only: first-wins tokens -> sha, no adapter-supplied entries.
	var meta struct {
		InlineCIDs map[string]string `json:"inline_cids"`
	}
	if err := json.Unmarshal([]byte(got.MailMetaJSON), &meta); err != nil {
		t.Fatalf("mail_meta_json=%q: %v", got.MailMetaJSON, err)
	}
	wantMirror := map[string]string{
		"Logo@Example.com": shaA,
		"second@x":         shaA,
		"LOGO@EXAMPLE.COM": shaC,
		long256:            shaE,
		"x":                shaE,
	}
	if len(meta.InlineCIDs) != len(wantMirror) {
		t.Fatalf("inline_cids=%v, want %v", meta.InlineCIDs, wantMirror)
	}
	for tok, sha := range wantMirror {
		if meta.InlineCIDs[tok] != sha {
			t.Fatalf("inline_cids[%q]=%q, want %q (all=%v)", tok, meta.InlineCIDs[tok], sha, meta.InlineCIDs)
		}
	}
	if strings.Contains(got.MailMetaJSON, "evil@x") {
		t.Fatalf("adapter inline_cids leaked into archive meta: %s", got.MailMetaJSON)
	}

	// Archive projection carries normalized content_id alongside sha256, repeatable.
	for repeat := 0; repeat < 2; repeat++ {
		projected := archiveAttachments(got)
		for tok, wantSHA := range map[string]string{
			"Logo@Example.com":       shaA,
			"second@x":               shaA,
			"SECOND@X":               shaA,
			"LOGO@EXAMPLE.COM":       shaC,
			"logo@example.com":       "", // case-collides A vs C: inert
			"x":                      shaE,
			strings.Repeat("B", 256): shaE,
			"ext@x":                  "",
			"bad token!":             "",
		} {
			if gotSHA := resolveCIDForTest(projected, tok); gotSHA != wantSHA {
				t.Fatalf("repeat %d resolve(%q)=%q, want %q projected=%+v", repeat, tok, gotSHA, wantSHA, projected)
			}
		}
		encoded, err := json.Marshal(projected[0])
		if err != nil {
			t.Fatalf("marshal projected[0]: %v", err)
		}
		if !strings.Contains(string(encoded), `"content_id":"Logo@Example.com"`) || !strings.Contains(string(encoded), `"sha256":"`+shaA+`"`) {
			t.Fatalf("projected[0] json=%s, want content_id+sha256", encoded)
		}
	}
}
