package wsdashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func railHistoryCatalogRow(id, label, project, bucket string, actMS int64, loc wsmeta.ArchiveLocation) wsmeta.CatalogRow {
	s := Session{
		Registration: Registration{
			ReplyID: id,
			Project: project,
			Hosted:  true,
		},
		Label:     label,
		Hidden:    true,
		Lifecycle: SessionArchived,
	}
	raw, _ := json.Marshal(s)
	return wsmeta.CatalogRow{
		ReplyID:         id,
		Location:        loc,
		BucketDate:      bucket,
		ArchiveActivity: actMS,
		DateSource:      "activity",
		RowJSON:         raw,
	}
}

func railHistoryGET(t *testing.T, url string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	return railHistoryDo(t, http.MethodGet, url, headers)
}

func railHistoryDo(t *testing.T, method, url string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	client := testClient()
	client.Timeout = 0
	defer client.CloseIdleConnections()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func TestRailHistoryDisabledReturns404(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	req := httptest.NewRequest(http.MethodGet, railHistoryPath, nil)
	rec := httptest.NewRecorder()
	d.handleRailHistory(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled status = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

func startRailHistoryFixture(t *testing.T, rt SessionArchiveRuntime) *pageFixture {
	t.Helper()
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.ArchiveRuntime = rt
		o.noArchiveWorker = true
	})
	wstestutil.WaitSignal(t, "archive startup ready", f.d.archive.expiryReady)
	return f
}

func TestRailHistoryContractHandler(t *testing.T) {
	rt := &archiveRuntimeFake{}
	f := startRailHistoryFixture(t, rt)
	ctx := context.Background()

	// Method check and cross-site fetch guard.
	resp, _ := railHistoryDo(t, http.MethodPost, f.base+railHistoryPath, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", resp.StatusCode)
	}
	resp, _ = railHistoryGET(t, f.base+railHistoryPath, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site status = %d, want 403", resp.StatusCode)
	}

	// Unclassified migration returns state:"indexing" for both page and since modes.
	f.d.archive.classified.Store(false)
	shadowOK(t, f.d.meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "classify", Classified: false, Complete: false}))
	resp, body := railHistoryGET(t, f.base+railHistoryPath, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("indexing page status = %d: %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var idxPage railHistoryPage
	if err := json.Unmarshal(body, &idxPage); err != nil {
		t.Fatal(err)
	}
	if idxPage.State != railHistoryStateIndexing || len(idxPage.Rows) != 0 || idxPage.Next != "" || idxPage.Exhausted {
		t.Fatalf("indexing page = %+v", idxPage)
	}
	resp, body = railHistoryGET(t, f.base+railHistoryPath+"?since=7", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("indexing since status = %d: %s", resp.StatusCode, body)
	}
	var idxSince railHistorySince
	if err := json.Unmarshal(body, &idxSince); err != nil {
		t.Fatal(err)
	}
	if idxSince.State != railHistoryStateIndexing || len(idxSince.Rows) != 0 || idxSince.More || idxSince.Seq != 7 {
		t.Fatalf("indexing since = %+v", idxSince)
	}

	// Mark classified and verify 400 validation errors.
	shadowOK(t, f.d.meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))
	wrongVer := base64.RawURLEncoding.EncodeToString([]byte("v2:20261212:1000:abcd1234"))
	badBucket := base64.RawURLEncoding.EncodeToString([]byte("v1:20269999:1000:abcd1234"))
	for _, query := range []string{
		"?cursor=!!!not-base64!!!",
		"?cursor=" + wrongVer,
		"?cursor=" + badBucket,
		"?limit=abc",
		"?since=-1",
		"?since=abc",
		"?since=",
	} {
		resp, body := railHistoryGET(t, f.base+railHistoryPath+query, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (%s)", query, resp.StatusCode, body)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s: Cache-Control = %q", query, got)
		}
		var e railHistoryError
		if err := json.Unmarshal(body, &e); err != nil || e.Error == "" {
			t.Fatalf("%s: expected railHistoryError JSON, got %q", query, body)
		}
	}

	// HEAD returns 200, Cache-Control: no-store, JSON content-type, empty body.
	resp, body = railHistoryDo(t, http.MethodHead, f.base+railHistoryPath, nil)
	if resp.StatusCode != http.StatusOK || len(body) != 0 || resp.Header.Get("Cache-Control") != "no-store" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("HEAD: status=%d len=%d cc=%q ct=%q", resp.StatusCode, len(body), resp.Header.Get("Cache-Control"), resp.Header.Get("Content-Type"))
	}

	// Seed 5 catalog rows:
	// 1. arch1: newest, explicit label, unread/ask/ack counts, expiry_class set.
	// 2. pendhot: pending-hot whose ID IS in the hot index (must be skipped, yet advance cursor!).
	// 3. conflict1: conflict row (must render ?copy=archive and earlier-history marker).
	// 4. pendcold: pending-hot whose ID is NOT in the hot index (rendered).
	// 5. arch2: oldest, no label (falls back to replyID), no expiry_class (no deletion countdown).
	basisMS := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC).UnixMilli()
	retention := f.d.sessionRetention()
	wantDeleteMS := strconv.FormatInt(time.UnixMilli(basisMS).Add(retention).UnixMilli(), 10)

	proj := filepath.Join(f.dir, "workspaces", "alpha-repo")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	r1 := railHistoryCatalogRow("histarch01", "Named Session", proj, "20261212", 5000, wsmeta.ArchiveArchived)
	r1.UnreadMail = 3
	r1.OpenAsks = 2
	r1.OpenAcks = 1
	r1.ExpiryClass = "ended_cli"
	r1.ExpiryBasisAt = basisMS

	r2 := railHistoryCatalogRow("histpendhot", "Hot Pending", proj, "20261212", 4000, wsmeta.ArchivePendingHot)
	// Place r2 in the hot index so page mode filters it out.
	register(t, f.dir, "histpendhot", proj, time.Now())
	f.d.index.reread("histpendhot")
	if _, ok := f.d.index.PeekSession("histpendhot"); !ok {
		t.Fatal("histpendhot not present in hot index after reread")
	}

	r3 := railHistoryCatalogRow("histconf01", "Conflict Copy", proj, "20261211", 3000, wsmeta.ArchiveConflict)
	r4 := railHistoryCatalogRow("histpendcold", "Cold Pending", proj, "20261211", 2000, wsmeta.ArchivePendingHot)
	r5 := railHistoryCatalogRow("histarch02", "", proj, "20261210", 1000, wsmeta.ArchiveArchived)

	seq, err := f.d.meta.CatalogPutBatchSeq(ctx, []wsmeta.CatalogRow{r1, r2, r3, r4, r5}, nil)
	shadowOK(t, err)
	f.d.archive.raiseSeqHigh(seq)

	// Limit clamp: limit=0 clamps to 1 -> returns only r1, not exhausted.
	resp, body = railHistoryGET(t, f.base+railHistoryPath+"?limit=0", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("limit=0 status=%d: %s", resp.StatusCode, body)
	}
	var clampPage railHistoryPage
	shadowOK(t, json.Unmarshal(body, &clampPage))
	if len(clampPage.Rows) != 1 || clampPage.Rows[0].ID != "histarch01" || clampPage.Exhausted || clampPage.Next == "" {
		t.Fatalf("limit=0 page = %+v", clampPage)
	}
	// Limit clamp: limit=999 clamps to 200 -> returns all 4 visible rows, exhausted=true.
	resp, body = railHistoryGET(t, f.base+railHistoryPath+"?limit=999", nil)
	var allPage railHistoryPage
	shadowOK(t, json.Unmarshal(body, &allPage))
	if resp.StatusCode != http.StatusOK || !allPage.Exhausted || len(allPage.Rows) != 4 || allPage.Next != "" || allPage.Seq != seq {
		t.Fatalf("limit=999 page = %+v (want 4 rows, exhausted, seq=%d)", allPage, seq)
	}

	// Page through with limit=2: page 1 has catalog [r1, r2]; r2 is filtered (in hot index),
	// so rows=[r1], yet next MUST advance past r2 so page 2 starts at r3!
	var got []railHistoryRow
	cursor := ""
	pages := 0
	for {
		pages++
		if pages > 10 {
			t.Fatal("pagination loop did not terminate")
		}
		u := f.base + railHistoryPath + "?limit=2"
		if cursor != "" {
			u += "&cursor=" + cursor
		}
		resp, body = railHistoryGET(t, u, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("page %d status=%d: %s", pages, resp.StatusCode, body)
		}
		var p railHistoryPage
		shadowOK(t, json.Unmarshal(body, &p))
		if p.State != railHistoryStateOK {
			t.Fatalf("page %d state=%q", pages, p.State)
		}
		if pages == 1 {
			if len(p.Rows) != 1 || p.Rows[0].ID != "histarch01" || p.Exhausted || p.Next == "" {
				t.Fatalf("page 1 expected r1 only with cursor past filtered pending-hot r2, got %+v", p)
			}
			decoded, err := decodeRailHistoryCursor(p.Next)
			if err != nil || decoded.ReplyID != "histpendhot" {
				t.Fatalf("page 1 cursor = %+v, err=%v, want ReplyID histpendhot", decoded, err)
			}
		}
		got = append(got, p.Rows...)
		if p.Exhausted {
			if p.Next != "" {
				t.Fatalf("exhausted page returned non-empty next %q", p.Next)
			}
			break
		}
		if p.Next == "" {
			t.Fatalf("non-exhausted page %d returned empty next", pages)
		}
		cursor = p.Next
	}
	wantIDs := []string{"histarch01", "histconf01", "histpendcold", "histarch02"}
	if len(got) != len(wantIDs) {
		t.Fatalf("collected %d rows, want %d: %+v", len(got), len(wantIDs), got)
	}
	for i, w := range wantIDs {
		if got[i].ID != w {
			t.Fatalf("row[%d].ID = %q, want %q", i, got[i].ID, w)
		}
	}

	// Verify rhrow HTML markup on archived row (r1), conflict row (r3), and fallback-label row (r5).
	h1 := got[0].HTML
	for _, want := range []string{
		`class="rhs"`,
		`data-rid="histarch01"`,
		`data-hist-loc="archive"`,
		`data-bucket="20261212"`,
		`data-act="5000"`,
		`role="listitem"`,
		`class="rhs-open" href="/s/histarch01"`,
		`Named Session`,
		`alpha-repo`,
		`data-ms="5000" data-f="relago"`,
		`rhs-unread`,
		`#i-mail`,
		`>3<`,
		`class="qbn"`,
		`data-asks="2" data-acks="1"`,
		`#i-rail-ask`,
		`×3`,
		`class="when del" data-ms="` + wantDeleteMS + `" data-f="del"`,
	} {
		if !strings.Contains(h1, want) {
			t.Fatalf("r1 rhrow HTML missing %q:\n%s", want, h1)
		}
	}
	h3 := got[1].HTML
	for _, want := range []string{
		`rhs-conflict`,
		`data-hist-loc="conflict"`,
		`href="/s/histconf01?copy=archive"`,
		`rhs-conflict-tag`,
		`Earlier history`,
	} {
		if !strings.Contains(h3, want) {
			t.Fatalf("r3 conflict rhrow HTML missing %q:\n%s", want, h3)
		}
	}
	h5 := got[3].HTML
	if !strings.Contains(h5, `>histarch02<`) {
		t.Fatalf("r5 fallback label missing reply ID:\n%s", h5)
	}
	if strings.Contains(h5, `class="when del"`) {
		t.Fatalf("r5 without expiry_class should not render deletion countdown:\n%s", h5)
	}
}

func TestRailHistoryPageEndBoundary(t *testing.T) {
	rt := &archiveRuntimeFake{}
	f := startRailHistoryFixture(t, rt)
	ctx := context.Background()
	shadowOK(t, f.d.meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))

	assertBoundary := func(name string, body []byte, wantID, wantBucket string, wantActMS, wantSeq int64) railHistoryPage {
		t.Helper()
		var p railHistoryPage
		shadowOK(t, json.Unmarshal(body, &p))
		if p.End == nil {
			t.Fatalf("%s: expected non-nil End, body=%s", name, body)
		}
		if p.End.ID != wantID || p.End.Bucket != wantBucket || p.End.ActivityMS != wantActMS || p.End.Seq != wantSeq {
			t.Fatalf("%s: End = %+v, want {ID:%s Bucket:%s ActivityMS:%d Seq:%d}", name, *p.End, wantID, wantBucket, wantActMS, wantSeq)
		}
		var raw map[string]any
		shadowOK(t, json.Unmarshal(body, &raw))
		rawEnd, ok := raw["end"].(map[string]any)
		if !ok {
			t.Fatalf("%s: raw JSON \"end\" missing or not object: %s", name, body)
		}
		actVal, actOK := rawEnd["activity_ms"].(float64)
		seqVal, seqOK := rawEnd["seq"].(float64)
		if rawEnd["id"] != wantID || rawEnd["bucket"] != wantBucket || !actOK || int64(actVal) != wantActMS || !seqOK || int64(seqVal) != wantSeq {
			t.Fatalf("%s: raw JSON end = %+v, want id=%s bucket=%s activity_ms=%d seq=%d", name, rawEnd, wantID, wantBucket, wantActMS, wantSeq)
		}
		return p
	}
	assertNoEnd := func(name string, body []byte) railHistoryPage {
		t.Helper()
		var p railHistoryPage
		shadowOK(t, json.Unmarshal(body, &p))
		if p.End != nil {
			t.Fatalf("%s: expected nil End, got %+v", name, *p.End)
		}
		var raw map[string]any
		shadowOK(t, json.Unmarshal(body, &raw))
		if _, hasEnd := raw["end"]; hasEnd {
			t.Fatalf("%s: raw JSON unexpectedly contains \"end\": %s", name, body)
		}
		return p
	}

	// 0. Empty catalog returns zero rows and omits "end" from JSON.
	resp, body := railHistoryGET(t, f.base+railHistoryPath+"?limit=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("empty catalog status=%d: %s", resp.StatusCode, body)
	}
	emptyPage := assertNoEnd("empty catalog", body)
	if len(emptyPage.Rows) != 0 || emptyPage.Next != "" || !emptyPage.Exhausted {
		t.Fatalf("empty catalog page = %+v, want empty exhausted page", emptyPage)
	}

	// Seed two batches with distinct archive_seq values so end.seq is verified
	// against the raw tail catalog row rather than earlier visible rows.
	visRows := []wsmeta.CatalogRow{
		railHistoryCatalogRow("endvis01", "Visible One", f.project, "20261212", 6000, wsmeta.ArchiveArchived),
		railHistoryCatalogRow("endvis02", "Visible Two", f.project, "20261211", 3000, wsmeta.ArchiveArchived),
	}
	seqVis, err := f.d.meta.CatalogPutBatchSeq(ctx, visRows, nil)
	shadowOK(t, err)

	hotPendingIDs := []string{"endphot1", "endphot2", "endphot3"}
	for _, id := range hotPendingIDs {
		register(t, f.dir, id, f.project, time.Now())
		f.d.index.reread(id)
		if _, ok := f.d.index.PeekSession(id); !ok {
			t.Fatalf("%s not present in hot index after reread", id)
		}
	}
	pendRows := []wsmeta.CatalogRow{
		railHistoryCatalogRow("endphot1", "Pending Hot 1", f.project, "20261212", 5000, wsmeta.ArchivePendingHot),
		railHistoryCatalogRow("endphot2", "Pending Hot 2", f.project, "20261212", 4500, wsmeta.ArchivePendingHot),
		railHistoryCatalogRow("endphot3", "Pending Hot 3", f.project, "20261212", 4000, wsmeta.ArchivePendingHot),
	}
	seqPend, err := f.d.meta.CatalogPutBatchSeq(ctx, pendRows, nil)
	shadowOK(t, err)
	f.d.archive.raiseSeqHigh(seqPend)

	// (a) Page tail row is an ArchivePendingHot row filtered because it is in the hot index.
	resp, body = railHistoryGET(t, f.base+railHistoryPath+"?limit=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tail-filtered page status=%d: %s", resp.StatusCode, body)
	}
	p1 := assertBoundary("tail-filtered", body, "endphot1", "20261212", 5000, seqPend)
	if len(p1.Rows) != 1 || p1.Rows[0].ID != "endvis01" || p1.Exhausted || p1.Next == "" {
		t.Fatalf("tail-filtered page = %+v", p1)
	}

	// (b) Entire page is filtered: rows: [] with next and end set, exhausted false.
	resp, body = railHistoryGET(t, f.base+railHistoryPath+"?limit=2&cursor="+p1.Next, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("all-filtered page status=%d: %s", resp.StatusCode, body)
	}
	p2 := assertBoundary("all-filtered", body, "endphot3", "20261212", 4000, seqPend)
	if len(p2.Rows) != 0 || p2.Exhausted || p2.Next == "" {
		t.Fatalf("all-filtered page = %+v, want rows=[] exhausted=false non-empty next", p2)
	}
	var rawP2 map[string]any
	shadowOK(t, json.Unmarshal(body, &rawP2))
	if rawRows, ok := rawP2["rows"].([]any); !ok || len(rawRows) != 0 {
		t.Fatalf("all-filtered raw JSON rows = %#v, want []", rawP2["rows"])
	}
	decodedP2, err := decodeRailHistoryCursor(p2.Next)
	if err != nil || decodedP2.ReplyID != "endphot3" {
		t.Fatalf("all-filtered next cursor = %+v (err=%v), want ReplyID endphot3", decodedP2, err)
	}

	// (c) Exhausted page still carries end (with visible tail).
	resp, body = railHistoryGET(t, f.base+railHistoryPath+"?limit=2&cursor="+p2.Next, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("exhausted visible-tail page status=%d: %s", resp.StatusCode, body)
	}
	p3 := assertBoundary("exhausted-visible-tail", body, "endvis02", "20261211", 3000, seqVis)
	if len(p3.Rows) != 1 || p3.Rows[0].ID != "endvis02" || !p3.Exhausted || p3.Next != "" {
		t.Fatalf("exhausted-visible-tail page = %+v", p3)
	}

	// Also verify an exhausted page ending on a filtered pending-hot row carries that row's end.
	register(t, f.dir, "endphot4", f.project, time.Now())
	f.d.index.reread("endphot4")
	if _, ok := f.d.index.PeekSession("endphot4"); !ok {
		t.Fatal("endphot4 not present in hot index after reread")
	}
	seqPend2, err := f.d.meta.CatalogPutBatchSeq(ctx, []wsmeta.CatalogRow{
		railHistoryCatalogRow("endphot4", "Pending Hot 4", f.project, "20261211", 2000, wsmeta.ArchivePendingHot),
	}, nil)
	shadowOK(t, err)
	f.d.archive.raiseSeqHigh(seqPend2)
	resp, body = railHistoryGET(t, f.base+railHistoryPath+"?limit=3&cursor="+p2.Next, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("exhausted filtered-tail page status=%d: %s", resp.StatusCode, body)
	}
	p4 := assertBoundary("exhausted-filtered-tail", body, "endphot4", "20261211", 2000, seqPend2)
	if len(p4.Rows) != 1 || p4.Rows[0].ID != "endvis02" || !p4.Exhausted || p4.Next != "" {
		t.Fatalf("exhausted-filtered-tail page = %+v", p4)
	}

	// Cursor past all rows returns zero catalog rows and omits "end" from JSON.
	pastCursor := encodeRailHistoryCursor(wsmeta.CatalogCursor{
		BucketDate:      "20261211",
		ArchiveActivity: 2000,
		ReplyID:         "endphot4",
	})
	resp, body = railHistoryGET(t, f.base+railHistoryPath+"?limit=2&cursor="+pastCursor, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("past-end cursor status=%d: %s", resp.StatusCode, body)
	}
	pastPage := assertNoEnd("past-end cursor", body)
	if len(pastPage.Rows) != 0 || pastPage.Next != "" || !pastPage.Exhausted {
		t.Fatalf("past-end page = %+v, want empty exhausted page", pastPage)
	}
}

func TestRailHistoryKeysetConcurrencyAndStaleCursor(t *testing.T) {
	rt := &archiveRuntimeFake{}
	f := startRailHistoryFixture(t, rt)
	ctx := context.Background()
	shadowOK(t, f.d.meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))

	// Seed 9 archived sessions (s09 newest .. s01 oldest) with real archive dirs so Promote works.
	seedArchived := func(id, bucket string, actMS int64) {
		t.Helper()
		cold := ArchivedSessionDir(f.dir, bucket, id)
		shadowOK(t, os.MkdirAll(cold, 0700))
		row := railHistoryCatalogRow(id, "Label "+id, f.project, bucket, actMS, wsmeta.ArchiveArchived)
		shadowOK(t, f.d.meta.ArchiveBegin(ctx, []wsmeta.ArchiveIntent{{
			ReplyID: id, GroupID: "g-" + id, Op: "archive",
			Src: "sessions/" + id, Dst: "sessions-archive/" + bucket + "/" + id, BucketDate: bucket, CreatedAt: actMS,
		}}, nil))
		seq, err := f.d.meta.ArchiveCommit(ctx, "g-"+id, []wsmeta.CatalogRow{row})
		shadowOK(t, err)
		f.d.archive.raiseSeqHigh(seq)
	}
	for i := 1; i <= 9; i++ {
		seedArchived(fmt.Sprintf("concrow%02d", i), "20261212", int64(i*1000))
	}

	// Fetch page 1 (limit=3): returns concrow09, concrow08, concrow07; cursor points at concrow07.
	resp, body := railHistoryGET(t, f.base+railHistoryPath+"?limit=3", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page 1: %d %s", resp.StatusCode, body)
	}
	var p1 railHistoryPage
	shadowOK(t, json.Unmarshal(body, &p1))
	if len(p1.Rows) != 3 || p1.Rows[2].ID != "concrow07" || p1.Exhausted || p1.Next == "" {
		t.Fatalf("page 1 unexpected: %+v", p1)
	}

	// Interleave mutations before fetching page 2:
	// 1. Promote the cursor row itself (concrow07) -> makes p1.Next a stale cursor!
	promoted, err := f.d.archive.Promote(ctx, "concrow07")
	shadowOK(t, err)
	if !promoted {
		t.Fatal("expected concrow07 to promote")
	}
	// 2. Expire the first row of page 2 (concrow06) and a middle row (concrow04).
	shadowOK(t, f.d.meta.ExpireCommit(ctx, "concrow06"))
	shadowOK(t, f.d.meta.ExpireCommit(ctx, "concrow04"))
	// 3. Archive a newly arrived older row (concrow02b, actMS=2500) behind the cursor.
	seedArchived("concrow02b", "20261212", 2500)

	// Continue pagination from the stale cursor until exhausted.
	seen := map[string]int{}
	for _, r := range p1.Rows {
		seen[r.ID]++
	}
	cursor := p1.Next
	for pageNum := 2; ; pageNum++ {
		if pageNum > 10 {
			t.Fatal("stale-cursor pagination failed to terminate")
		}
		resp, body = railHistoryGET(t, f.base+railHistoryPath+"?limit=3&cursor="+cursor, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("page %d: %d %s", pageNum, resp.StatusCode, body)
		}
		var p railHistoryPage
		shadowOK(t, json.Unmarshal(body, &p))
		for _, r := range p.Rows {
			seen[r.ID]++
			if seen[r.ID] > 1 {
				t.Fatalf("duplicate row %s across pages", r.ID)
			}
		}
		if p.Exhausted {
			break
		}
		cursor = p.Next
	}

	// Union of pages minus rows promoted/expired after page 1 must equal retained archived set.
	delete(seen, "concrow07") // promoted after page 1 returned it
	var gotIDs []string
	for id := range seen {
		gotIDs = append(gotIDs, id)
	}
	sort.Strings(gotIDs)
	wantIDs := []string{"concrow01", "concrow02", "concrow02b", "concrow03", "concrow05", "concrow08", "concrow09"}
	if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("union = %v, want %v", gotIDs, wantIDs)
	}
}

func TestRailHistorySinceMode(t *testing.T) {
	rt := &archiveRuntimeFake{}
	f := startRailHistoryFixture(t, rt)
	ctx := context.Background()
	shadowOK(t, f.d.meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))

	archiveOne := func(group string, ids ...string) int64 {
		t.Helper()
		var intents []wsmeta.ArchiveIntent
		var rows []wsmeta.CatalogRow
		for _, id := range ids {
			cold := ArchivedSessionDir(f.dir, "20261212", id)
			shadowOK(t, os.MkdirAll(cold, 0700))
			intents = append(intents, wsmeta.ArchiveIntent{
				ReplyID: id, GroupID: group, Op: "archive",
				Src: "sessions/" + id, Dst: "sessions-archive/20261212/" + id, BucketDate: "20261212", CreatedAt: 1000,
			})
			rows = append(rows, railHistoryCatalogRow(id, "Since "+id, f.project, "20261212", 1000, wsmeta.ArchiveArchived))
		}
		shadowOK(t, f.d.meta.ArchiveBegin(ctx, intents, nil))
		seq, err := f.d.meta.ArchiveCommit(ctx, group, rows)
		shadowOK(t, err)
		f.d.archive.raiseSeqHigh(seq)
		return seq
	}

	seq1 := archiveOne("g1", "since01")
	seq2 := archiveOne("g2", "since02a", "since02b") // multi-member group sharing seq2
	seq3 := archiveOne("g3", "since03")

	// Fetch ?since=0&limit=2: must NOT split g2 across seq2, and must report more=true.
	resp, body := railHistoryGET(t, f.base+railHistoryPath+"?since=0&limit=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("since 1: %d %s", resp.StatusCode, body)
	}
	var s1 railHistorySince
	shadowOK(t, json.Unmarshal(body, &s1))
	if s1.State != railHistoryStateOK || !s1.More || s1.Seq != seq1 || len(s1.Rows) != 1 || s1.Rows[0].ID != "since01" || s1.Rows[0].HTML == "" {
		t.Fatalf("since 1 = %+v (want since01 at seq %d, more=true)", s1, seq1)
	}

	// Next chunk picks up both members of g2 at seq2 with more=true (limit=2 reached).
	resp, body = railHistoryGET(t, fmt.Sprintf("%s%s?since=%d&limit=2", f.base, railHistoryPath, s1.Seq), nil)
	var s2 railHistorySince
	shadowOK(t, json.Unmarshal(body, &s2))
	if !s2.More || s2.Seq != seq2 || len(s2.Rows) != 2 || s2.Rows[0].ID != "since02a" || s2.Rows[1].ID != "since02b" {
		t.Fatalf("since 2 = %+v (want since02a+since02b at seq %d, more=true)", s2, seq2)
	}

	// Final chunk picks up since03 with more=false.
	resp, body = railHistoryGET(t, fmt.Sprintf("%s%s?since=%d&limit=2", f.base, railHistoryPath, s2.Seq), nil)
	var s3 railHistorySince
	shadowOK(t, json.Unmarshal(body, &s3))
	if s3.More || s3.Seq != seq3 || len(s3.Rows) != 1 || s3.Rows[0].ID != "since03" {
		t.Fatalf("since 3 = %+v (want since03 at seq %d, more=false)", s3, seq3)
	}

	// Promote since01 -> must stamp fresh archive_seq > seq3 and report a hot removal signal (no HTML).
	promoted, err := f.d.archive.Promote(ctx, "since01")
	shadowOK(t, err)
	if !promoted {
		t.Fatal("expected since01 promotion")
	}
	resp, body = railHistoryGET(t, fmt.Sprintf("%s%s?since=%d&limit=50", f.base, railHistoryPath, s3.Seq), nil)
	var s4 railHistorySince
	shadowOK(t, json.Unmarshal(body, &s4))
	if s4.More || len(s4.Rows) != 1 {
		t.Fatalf("since after promote = %+v", s4)
	}
	rem := s4.Rows[0]
	if rem.ID != "since01" || rem.Location != string(wsmeta.ArchiveHot) || rem.HTML != "" || rem.Seq <= seq3 || s4.Seq != rem.Seq {
		t.Fatalf("promotion signal = %+v (want hot removal with seq > %d)", rem, seq3)
	}

	// Archive a brand-new session after promotion -> since mode delivers full row with HTML.
	seq5 := archiveOne("g5", "since05")
	resp, body = railHistoryGET(t, fmt.Sprintf("%s%s?since=%d&limit=50", f.base, railHistoryPath, s4.Seq), nil)
	var s5 railHistorySince
	shadowOK(t, json.Unmarshal(body, &s5))
	if s5.More || len(s5.Rows) != 1 || s5.Rows[0].ID != "since05" || s5.Rows[0].Location != string(wsmeta.ArchiveArchived) || !strings.Contains(s5.Rows[0].HTML, `data-rid="since05"`) || s5.Seq != seq5 {
		t.Fatalf("since after new archival = %+v (want since05 at seq %d)", s5, seq5)
	}
}

func TestRailHistoryNoFileIOOrHydration(t *testing.T) {
	rt := &archiveRuntimeFake{}
	f := startRailHistoryFixture(t, rt)
	ctx := context.Background()
	shadowOK(t, f.d.meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))

	// Deliberately DO NOT create sessions-archive/ directories on disk.
	// Catalog-only rendering must succeed without touching files, coldReader, or runner.
	rows := []wsmeta.CatalogRow{
		railHistoryCatalogRow("noio0001", "Catalog Only One", f.project, "20261212", 2000, wsmeta.ArchiveArchived),
		railHistoryCatalogRow("noio0002", "Catalog Only Two", f.project, "20261211", 1000, wsmeta.ArchiveConflict),
	}
	seq, err := f.d.meta.CatalogPutBatchSeq(ctx, rows, nil)
	shadowOK(t, err)
	f.d.archive.raiseSeqHigh(seq)

	// Record baseline counters before hitting /rail/history.
	f.d.archive.coldReads.mu.Lock()
	coldLoadsBefore := f.d.archive.coldReads.loads
	f.d.archive.coldReads.mu.Unlock()
	coldReaderBefore := f.d.archive.coldReaderCalls.Load()
	regReadsBefore := f.d.archive.registrationReads.Load()
	factsBefore := f.d.archive.factsCollected.Load()
	sessionsCallsBefore := f.d.index.sessionsCalls.Load()

	resp, body := railHistoryGET(t, f.base+railHistoryPath+"?limit=50", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page mode: %d %s", resp.StatusCode, body)
	}
	var p railHistoryPage
	shadowOK(t, json.Unmarshal(body, &p))
	if len(p.Rows) != 2 || !strings.Contains(p.Rows[0].HTML, "Catalog Only One") {
		t.Fatalf("unexpected page rows: %+v", p)
	}

	resp, body = railHistoryGET(t, f.base+railHistoryPath+"?since=0&limit=50", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("since mode: %d %s", resp.StatusCode, body)
	}
	var s railHistorySince
	shadowOK(t, json.Unmarshal(body, &s))
	if len(s.Rows) != 2 {
		t.Fatalf("unexpected since rows: %+v", s)
	}

	f.d.archive.coldReads.mu.Lock()
	coldLoadsAfter := f.d.archive.coldReads.loads
	f.d.archive.coldReads.mu.Unlock()
	if coldLoadsAfter != coldLoadsBefore {
		t.Fatalf("coldReads.loads rose from %d to %d", coldLoadsBefore, coldLoadsAfter)
	}
	if got := f.d.archive.coldReaderCalls.Load(); got != coldReaderBefore {
		t.Fatalf("coldReaderCalls rose from %d to %d", coldReaderBefore, got)
	}
	if got := f.d.archive.registrationReads.Load(); got != regReadsBefore {
		t.Fatalf("registrationReads rose from %d to %d", regReadsBefore, got)
	}
	if got := f.d.archive.factsCollected.Load(); got != factsBefore {
		t.Fatalf("factsCollected rose from %d to %d", factsBefore, got)
	}
	if got := f.d.index.sessionsCalls.Load(); got != sessionsCallsBefore {
		t.Fatalf("index.sessionsCalls rose from %d to %d", sessionsCallsBefore, got)
	}
	rt.mu.Lock()
	adopted, detached := len(rt.adopted), len(rt.detached)
	rt.mu.Unlock()
	if adopted != 0 || detached != 0 {
		t.Fatalf("runner touched during listing: adopted=%d detached=%d", adopted, detached)
	}
}

func TestRailHistoryToggleAndShellSkeleton(t *testing.T) {
	// HistoryEnabled toggles the .rhist-tog button in r-rail.
	disabled, err := renderRailRegion(RailView{HistoryEnabled: false}, "en")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(disabled.HTML), "data-rail-history-toggle") {
		t.Fatalf("HistoryEnabled=false should omit toggle button:\n%s", disabled.HTML)
	}
	enabled, err := renderRailRegion(RailView{HistoryEnabled: true}, "en")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`class="rref rhist-tog"`,
		`data-rail-history-toggle`,
		`aria-controls="rail-history"`,
		`aria-expanded="false"`,
		`#i-history`,
	} {
		if !strings.Contains(string(enabled.HTML), want) {
			t.Fatalf("HistoryEnabled=true missing %q:\n%s", want, enabled.HTML)
		}
	}

	// rhseq renders outside r-rail; verify all 3 page shells (shell, session, index).
	f := startPageFixture(t)
	resp, body := railHistoryGET(t, f.base+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status=%d", resp.StatusCode)
	}
	shellHTML := string(body)
	for _, want := range []string{
		`id="r-rhseq"`,
		`data-region="rhseq"`,
		`<span hidden data-archive-seq="0"></span>`,
		`<section id="rail-history" class="rhist" hidden`,
		`data-rail-history-close`,
		`data-rail-history-list`,
		`data-rail-history-more`,
		`data-rail-history-status`,
		`data-str-loading=`,
		`data-str-failed=`,
		`data-str-retry=`,
		`data-str-exhausted=`,
		`data-str-indexing=`,
		`data-str-earlier=`,
		`data-str-close=`,
		`data-rail-history-toggle`,
	} {
		if !strings.Contains(shellHTML, want) {
			t.Fatalf("shell HTML missing %q", want)
		}
	}
	// Ensure #rail-history is NOT inside #r-rail or #r-rhseq.
	if idxRail, idxSeq, idxHist := strings.Index(shellHTML, `id="r-rail"`), strings.Index(shellHTML, `id="r-rhseq"`), strings.Index(shellHTML, `id="rail-history"`); !(idxRail > 0 && idxSeq > idxRail && idxHist > idxSeq) {
		t.Fatalf("unexpected aside ordering: r-rail=%d r-rhseq=%d rail-history=%d", idxRail, idxSeq, idxHist)
	}

	seqReg, err := renderRailSeqRegion(RailView{ArchiveSeq: 42}, "en")
	if err != nil {
		t.Fatal(err)
	}
	sessHTML, err := renderSessionPage(SessionView{ReplyID: "s1", Lang: "en"}, regionSet{regionRail: enabled, railHistorySeqRegion: seqReg}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	idxHTML, err := renderIndexPage(IndexView{Lang: "en"}, regionSet{regionRail: enabled, railHistorySeqRegion: seqReg}, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]string{"session": sessHTML, "index": idxHTML} {
		for _, want := range []string{`id="r-rhseq"`, `data-archive-seq="42"`, `id="rail-history"`, `data-rail-history-list`} {
			if !strings.Contains(doc, want) {
				t.Fatalf("%s template missing %q", name, want)
			}
		}
	}
}

func TestRailHistorySeqRegionPreservesKeyedRailRows(t *testing.T) {
	f := startStoredRailFixture(t, func(o *DaemonOptions) { o.noArchiveWorker = true })
	if f.d.archive == nil {
		t.Fatal("expected archive enabled in stored rail fixture")
	}
	wstestutil.WaitSignal(t, "archive startup ready", f.d.archive.expiryReady)
	ctx := context.Background()

	waitForEvent := func(t *testing.T, events <-chan sseEvent, match func(sseEvent) bool) ([]sseEvent, sseEvent) {
		t.Helper()
		timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
		defer timer.Stop()
		var seen []sseEvent
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatalf("stream closed before matching event; seen=%+v", seen)
				}
				seen = append(seen, ev)
				if match(ev) {
					return seen, ev
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for event; seen=%+v", seen)
			}
		}
	}
	isRegion := func(name string) func(sseEvent) bool {
		return func(ev sseEvent) bool {
			if ev.name != "region" {
				return false
			}
			var r regionEvent
			return json.Unmarshal([]byte(ev.data), &r) == nil && r.Name == name
		}
	}

	sse := openSSE(t, f.base+"/rail/events?railrows=1")
	side := openSSE(t, f.base+"/s/livesession/events?regions=rail&railrows=1")
	noRail := openSSE(t, f.base+"/s/livesession/events?regions=head")

	// Initial burst includes both rail and rhseq on rail streams, and neither on ?regions=head.
	_, initSeqEv := waitForEvent(t, sse, isRegion(railHistorySeqRegion))
	var initSeq regionEvent
	shadowOK(t, json.Unmarshal([]byte(initSeqEv.data), &initSeq))
	if !strings.Contains(initSeq.HTML, `data-archive-seq="0"`) {
		t.Fatalf("initial rhseq HTML = %q, want data-archive-seq=0", initSeq.HTML)
	}
	_, sideInitSeqEv := waitForEvent(t, side, isRegion(railHistorySeqRegion))
	if sideInitSeqEv.data != initSeqEv.data {
		t.Fatalf("side initial rhseq mismatch: %s vs %s", sideInitSeqEv.data, initSeqEv.data)
	}
	noRailInit, _ := collect(noRail)
	for _, ev := range noRailInit {
		if isRegion(railHistorySeqRegion)(ev) {
			t.Fatalf("?regions=head unexpectedly delivered rhseq: %+v", ev)
		}
	}

	// Resume hash suppresses unchanged rhseq on reconnect.
	recon := openSSE(t, f.base+"/rail/events?railrows=1&h="+railHistorySeqRegion+"."+initSeq.Hash)
	reconInit, _ := collect(recon)
	for _, ev := range reconInit {
		if isRegion(railHistorySeqRegion)(ev) {
			t.Fatalf("reconnect resent unchanged rhseq: %+v", ev)
		}
	}

	// 1. Archive-seq-only bump: emits ONLY rhseq region event, leaves r-rail untouched
	// and does not re-render r-rail.
	rendersBefore := f.d.stats.RailRenders.Load()
	seq1, err := f.d.meta.CatalogPutBatchSeq(ctx, []wsmeta.CatalogRow{
		railHistoryCatalogRow("seqonly01", "Seq Only", f.project, "20261212", 1000, wsmeta.ArchiveArchived),
	}, nil)
	shadowOK(t, err)
	f.d.archive.raiseSeqHigh(seq1)

	seen, seqEv1 := waitForEvent(t, sse, isRegion(railHistorySeqRegion))
	for _, ev := range seen {
		if ev.name == "rail-rows" || isRegion(regionRail)(ev) {
			t.Fatalf("seq-only bump emitted unexpected rail event: %+v", ev)
		}
	}
	var gotSeq1 regionEvent
	shadowOK(t, json.Unmarshal([]byte(seqEv1.data), &gotSeq1))
	wantAttr1 := fmt.Sprintf(`data-archive-seq="%d"`, seq1)
	if !strings.Contains(gotSeq1.HTML, wantAttr1) {
		t.Fatalf("rhseq update = %q, want %s", gotSeq1.HTML, wantAttr1)
	}
	if f.d.stats.RailRenders.Load() != rendersBefore {
		t.Fatalf("seq-only bump incremented RailRenders from %d to %d", rendersBefore, f.d.stats.RailRenders.Load())
	}
	_, sideSeqEv1 := waitForEvent(t, side, isRegion(railHistorySeqRegion))
	if sideSeqEv1.data != seqEv1.data {
		t.Fatalf("side rhseq update mismatch: %s vs %s", sideSeqEv1.data, seqEv1.data)
	}

	// 2. Simultaneous hot row update + archive seq bump: rail stays on keyed rail-rows
	// (no fallback to full region swap!) and rhseq emits its tiny region event.
	seq2, err := f.d.meta.CatalogPutBatchSeq(ctx, []wsmeta.CatalogRow{
		railHistoryCatalogRow("seqboth02", "Seq Both", f.project, "20261212", 2000, wsmeta.ArchiveArchived),
	}, nil)
	shadowOK(t, err)
	if err := f.d.setSessionLabel("livesession", "updated with seq"); err != nil {
		t.Fatal(err)
	}
	f.src.set("livesession", SessionData{HasBoard: true, Fingerprint: "updated-with-seq"})
	f.d.archive.raiseSeqHigh(seq2)
	f.d.Index().Refresh()

	wantAttr2 := fmt.Sprintf(`data-archive-seq="%d"`, seq2)
	gotRailRows := false
	gotRhseq2 := false
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	for !(gotRailRows && gotRhseq2) {
		select {
		case ev, ok := <-sse:
			if !ok {
				t.Fatalf("stream closed before rail-rows + rhseq2 (railRows=%v rhseq2=%v)", gotRailRows, gotRhseq2)
			}
			if isRegion(regionRail)(ev) {
				t.Fatalf("archive seq change caused r-rail fallback to full region swap: %+v", ev)
			}
			if ev.name == "rail-rows" {
				gotRailRows = true
			}
			if isRegion(railHistorySeqRegion)(ev) {
				var r regionEvent
				shadowOK(t, json.Unmarshal([]byte(ev.data), &r))
				if strings.Contains(r.HTML, wantAttr2) {
					gotRhseq2 = true
				}
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for keyed rail-rows + rhseq2 (railRows=%v rhseq2=%v)", gotRailRows, gotRhseq2)
		}
	}
}
