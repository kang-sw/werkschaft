package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const mailArchiveTestPlugin = "mail-test"

type mailArchiveEndpointRuntime struct {
	mu      sync.Mutex
	snap    wsext.PluginSnapshot
	hasSnap bool
	fetchFn func(ctx context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error)
	entered chan struct{}
	fetches []wsext.HistoryFetchParams
}

func newMailArchiveEndpointRuntime() *mailArchiveEndpointRuntime {
	return &mailArchiveEndpointRuntime{
		snap:    wsext.PluginSnapshot{Enabled: true, Running: true, Capabilities: wschat.CapabilityNames()},
		hasSnap: true,
		entered: make(chan struct{}, 64),
	}
}

func (r *mailArchiveEndpointRuntime) Snapshot(string) (wsext.PluginSnapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snap, r.hasSnap
}

func (r *mailArchiveEndpointRuntime) Call(context.Context, string, string, any, any) error {
	return nil
}

func (r *mailArchiveEndpointRuntime) SyncNow(context.Context, string, string, ...string) error {
	return nil
}

func (r *mailArchiveEndpointRuntime) HistoryFetch(ctx context.Context, _ string, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
	r.mu.Lock()
	r.fetches = append(r.fetches, p)
	fn := r.fetchFn
	r.mu.Unlock()
	select {
	case r.entered <- struct{}{}:
	default:
	}
	if fn != nil {
		return fn(ctx, p)
	}
	return wsext.HistoryFetchResult{Fetched: 1}, nil
}

func (r *mailArchiveEndpointRuntime) BlobFetch(context.Context, string, string, string) (wsext.BlobFetchResult, error) {
	return wsext.BlobFetchResult{}, nil
}

func (r *mailArchiveEndpointRuntime) setFetchFn(fn func(ctx context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fetchFn = fn
}

func (r *mailArchiveEndpointRuntime) setCaps(caps []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap.Capabilities = caps
}

func (r *mailArchiveEndpointRuntime) setHasSnap(has bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hasSnap = has
}

type mailArchiveFixture struct {
	d       *Daemon
	mux     *http.ServeMux
	archive *wsmailarchive.Store
	rt      *mailArchiveEndpointRuntime
	runner  *wschat.MailBackfillRunner
	folder  wsmailarchive.Folder
}

func newMailArchiveFixture(t *testing.T) *mailArchiveFixture {
	t.Helper()
	cache, err := wsext.OpenCache(t.TempDir(), wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cache.Close(); err != nil {
			t.Error(err)
		}
	})
	archive, err := wsmailarchive.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archive.Close() })
	if err := wschat.RegisterWithMailArchive(context.Background(), cache, []string{mailArchiveTestPlugin},
		func(string, ...any) {}, func(string, []wsext.ProjectionEvent) {}, archive, nil); err != nil {
		t.Fatal(err)
	}
	rt := newMailArchiveEndpointRuntime()
	svc := wschat.NewService(cache, rt, nil, wschat.Options{MailArchive: archive})
	runner := wschat.NewMailBackfillRunner(svc, archive, wschat.MailBackfillOptions{PageLimit: 2, MinInterval: -1})
	t.Cleanup(func() { _ = runner.Close(context.Background()) })
	folder := wsmailarchive.Folder{PluginID: mailArchiveTestPlugin, WorkspaceExtID: "w", FolderExtID: "inbox"}
	result, err := cache.Upsert(context.Background(), mailArchiveTestPlugin, wsext.CacheUpsertParams{
		Mode:    wsext.CacheUpsertModeDelta,
		Records: []wsext.CacheUpsertRecord{{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "inbox"}, Data: map[string]any{"kind": "mail_folder", "folder_role": "inbox", "display_name": "inbox"}}},
	})
	if err != nil || len(result.Rejected) > 0 || result.Applied != 1 {
		t.Fatalf("seed folder=%+v err=%v", result, err)
	}
	d := &Daemon{
		extCache:               cache,
		extChat:                svc,
		extMailArchive:         archive,
		extMailBackfill:        runner,
		extMailArchiveOverride: "",
		log:                    io.Discard,
	}
	mux := http.NewServeMux()
	d.registerExtChatRoutes(mux)
	return &mailArchiveFixture{d: d, mux: mux, archive: archive, rt: rt, runner: runner, folder: folder}
}

func mailArchiveRequest(mux http.Handler, method, path, body string, sameOrigin bool) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, reader)
	r.RemoteAddr = "127.0.0.1:12345"
	if sameOrigin {
		r.Header.Set("Origin", "http://127.0.0.1")
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func mailArchiveWantJSON(t *testing.T, w *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status=%d want=%d body=%s", w.Code, status, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cache-control=%q", w.Header().Get("Cache-Control"))
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	return body
}

func mailArchiveSeedMessage(t *testing.T, archive *wsmailarchive.Store, msgID string) wsmailarchive.Owner {
	t.Helper()
	ctx := context.Background()
	owner := wsmailarchive.Owner{PluginID: mailArchiveTestPlugin, WorkspaceExtID: "w", ExtMsgID: msgID}
	payload := "attachment-bytes-for-" + msgID
	blob, err := archive.PutBlob(ctx, owner, strings.NewReader(payload), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	err = archive.PutMessage(ctx, wsmailarchive.Message{
		PluginID: mailArchiveTestPlugin, WorkspaceExtID: "w", ExtMsgID: msgID,
		FolderExtID: "inbox", FolderRole: "inbox",
		SortKey: 10, SortKeyText: fmt.Sprintf("%020d:%020d", 10, 1),
		SentAt:         "2026-01-01T00:00:00.000000000Z",
		SenderExtID:    "u1",
		SenderName:     "Sender",
		SenderEmail:    "sender@example.invalid",
		Subject:        "archive subject",
		RecipientsText: "reader@example.invalid",
		PlainFallback:  "quixoticterm archive body",
		TextMD:         "quixoticterm archive body",
		Attachments: []wsmailarchive.AttachmentRef{
			{Filename: "note.txt", MIME: "text/plain", SizeBytes: int64(len(payload)), SHA256: blob.SHA256},
		},
		HasAttachments: true,
		SizeBytes:      int64(len(payload)),
		ServerState:    wsmailarchive.ServerStateLive,
	})
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func TestExtMailArchiveStatsTrimAndBlobEndpoints(t *testing.T) {
	fx := newMailArchiveFixture(t)
	ctx := context.Background()
	owner := mailArchiveSeedMessage(t, fx.archive, "m1")
	if err := fx.archive.MarkMessageServerDeleted(ctx, owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID, "inbox", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	// Re-putting identical bytes under the same owner returns the committed
	// digest (dedup) so the endpoint URL below uses the authoritative sha.
	blob, err := fx.archive.PutBlob(ctx, owner, strings.NewReader("attachment-bytes-for-m1"), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}

	stats := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, http.MethodGet, "/api/ext/chat/mail/archive/stats", "", false), http.StatusOK)
	if stats["total_messages"].(float64) != 1 || stats["deleted_on_server_count"].(float64) != 1 || stats["blob_count"].(float64) != 1 {
		t.Fatalf("stats=%v", stats)
	}
	if stats["db_path"] != fx.archive.Path() || stats["override_configured"] != false {
		t.Fatalf("stats path/override=%v want %s false", stats, fx.archive.Path())
	}
	if stats["file_size_bytes"].(float64) <= 0 {
		t.Fatalf("file_size_bytes=%v", stats["file_size_bytes"])
	}

	blobPath := "/api/ext/chat/mail/archive/blobs/" + blob.SHA256
	owned := blobPath + "?plugin_id=" + mailArchiveTestPlugin + "&workspace_ext_id=w&ext_msg_id=m1"
	w := mailArchiveRequest(fx.mux, http.MethodGet, owned, "", false)
	if w.Code != http.StatusOK || w.Body.String() != "attachment-bytes-for-m1" {
		t.Fatalf("owned blob=%d %q", w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Content-Disposition") != "attachment" ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Fatalf("blob headers=%v", w.Header())
	}
	if w.Header().Get("Content-Length") != fmt.Sprint(len("attachment-bytes-for-m1")) {
		t.Fatalf("content-length=%q", w.Header().Get("Content-Length"))
	}
	w = mailArchiveRequest(fx.mux, http.MethodHead, owned, "", false)
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("HEAD blob=%d body=%q", w.Code, w.Body.String())
	}
	// Hash-only, cross-owner, cross-scope and ambiguous-owner reads are denied.
	for path, want := range map[string]int{
		blobPath: http.StatusBadRequest,
		blobPath + "?plugin_id=mail-test&workspace_ext_id=w":                                              http.StatusBadRequest,
		blobPath + "?plugin_id=mail-test&workspace_ext_id=w&ext_msg_id=m1&draft_id=d1":                    http.StatusBadRequest,
		blobPath + "?plugin_id=mail-test&workspace_ext_id=w&ext_msg_id=other":                             http.StatusNotFound,
		blobPath + "?plugin_id=mail-test&workspace_ext_id=%20w&ext_msg_id=m1":                             http.StatusNotFound,
		blobPath + "?plugin_id=other&workspace_ext_id=w&ext_msg_id=m1":                                    http.StatusNotFound,
		"/api/ext/chat/mail/archive/blobs/not-a-sha?plugin_id=mail-test&workspace_ext_id=w&ext_msg_id=m1": http.StatusNotFound,
	} {
		if w := mailArchiveRequest(fx.mux, http.MethodGet, path, "", false); w.Code != want {
			t.Fatalf("%s: %d want %d (%s)", path, w.Code, want, w.Body.String())
		}
	}

	trimBody := func(body string) *httptest.ResponseRecorder {
		return mailArchiveRequest(fx.mux, http.MethodPost, "/api/ext/chat/mail/archive/trim", body, true)
	}
	dry := mailArchiveWantJSON(t, trimBody(`{"plugin_id":"mail-test","workspace_ext_id":"w","deleted_on_server_only":true,"dry_run":true}`), http.StatusOK)
	if dry["matched_messages"].(float64) != 1 || dry["deleted_messages"].(float64) != 0 {
		t.Fatalf("dry-run=%v", dry)
	}
	// Dangerous trims: empty, scopeless, selectorless, negative, blank folder.
	for _, body := range []string{
		``, `{}`, `{`, `{"plugin_id":"mail-test"}`,
		`{"plugin_id":"mail-test","workspace_ext_id":"w"}`,
		`{"plugin_id":"mail-test","workspace_ext_id":"w","attachments_over_bytes":-1}`,
		`{"plugin_id":"mail-test","workspace_ext_id":"w","folder_ext_ids":[" "]}`,
		`{"plugin_id":"mail-test","workspace_ext_id":"w","before_ts":"yesterday","deleted_on_server_only":true}`,
		`{"plugin_id":"mail-test","workspace_ext_id":"w","deleted_on_server_only":true,"bogus":1}`,
	} {
		if w := trimBody(body); w.Code != http.StatusBadRequest {
			t.Fatalf("trim %q: %d want 400 (%s)", body, w.Code, w.Body.String())
		}
	}
	real := mailArchiveWantJSON(t, trimBody(`{"plugin_id":"mail-test","workspace_ext_id":"w","deleted_on_server_only":true}`), http.StatusOK)
	if real["deleted_messages"].(float64) != 1 || real["freed_blobs"].(float64) != 1 {
		t.Fatalf("real trim=%v", real)
	}
	if w := mailArchiveRequest(fx.mux, http.MethodGet, owned, "", false); w.Code != http.StatusNotFound {
		t.Fatalf("blob after trim=%d want 404", w.Code)
	}
}

func TestExtMailArchiveEndpointGates(t *testing.T) {
	fx := newMailArchiveFixture(t)
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/ext/chat/mail/archive/stats"},
		{http.MethodPost, "/api/ext/chat/mail/archive/trim"},
		{http.MethodGet, "/api/ext/chat/mail/archive/blobs/" + strings.Repeat("a", 64)},
		{http.MethodGet, "/api/ext/chat/mail/archive/backfill"},
		{http.MethodPost, "/api/ext/chat/mail/archive/backfill/start"},
	}
	for _, route := range routes {
		r := httptest.NewRequest(route.method, "http://127.0.0.1"+route.path, strings.NewReader("{}"))
		r.RemoteAddr = "192.168.0.2:1234"
		r.Header.Set("Origin", "http://127.0.0.1")
		w := httptest.NewRecorder()
		fx.mux.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("non-loopback %s %s: %d %v", route.method, route.path, w.Code, w.Header())
		}
	}
	// Writes without a same-origin Origin are refused before any handler runs.
	for _, route := range routes {
		if route.method != http.MethodPost {
			continue
		}
		if w := mailArchiveRequest(fx.mux, route.method, route.path, `{}`, false); w.Code != http.StatusForbidden {
			t.Fatalf("cross-origin %s %s: %d want 403", route.method, route.path, w.Code)
		}
	}
	// Method allowlists.
	if w := mailArchiveRequest(fx.mux, http.MethodGet, "/api/ext/chat/mail/archive/trim", "", false); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET trim=%d want 405", w.Code)
	}
	if w := mailArchiveRequest(fx.mux, http.MethodPost, "/api/ext/chat/mail/archive/stats", `{}`, true); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST stats=%d want 405", w.Code)
	}
	if w := mailArchiveRequest(fx.mux, http.MethodDelete, "/api/ext/chat/mail/archive/blobs/"+strings.Repeat("a", 64), "", true); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE blob=%d want 405", w.Code)
	}

	// An unavailable archive answers safe 503 diagnostics, never a crash and
	// never the chat service's behavior.
	broken := &Daemon{log: io.Discard, extMailArchiveErr: "corrupt fixture", extMailArchiveOverride: "/tmp/somewhere.sqlite"}
	mux := http.NewServeMux()
	broken.registerExtChatRoutes(mux)
	w := mailArchiveRequest(mux, http.MethodGet, "/api/ext/chat/mail/archive/stats", "", false)
	body := mailArchiveWantJSON(t, w, http.StatusServiceUnavailable)
	if body["reason"] != "corrupt fixture" || body["override_configured"] != true || body["message"] != "mail archive unavailable" {
		t.Fatalf("unavailable stats=%v", body)
	}
	if w := mailArchiveRequest(mux, http.MethodPost, "/api/ext/chat/mail/archive/trim", `{"plugin_id":"p","workspace_ext_id":"w","deleted_on_server_only":true}`, true); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable trim=%d", w.Code)
	}
	if w := mailArchiveRequest(mux, http.MethodGet, "/api/ext/chat/mail/archive/backfill?plugin_id=p&workspace_ext_id=w", "", false); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable backfill=%d", w.Code)
	}
}

func mailArchiveFolderJSON(folder wsmailarchive.Folder) string {
	raw, _ := json.Marshal(map[string]string{
		"plugin_id":        folder.PluginID,
		"workspace_ext_id": folder.WorkspaceExtID,
		"folder_ext_id":    folder.FolderExtID,
	})
	return string(raw)
}

func TestExtMailArchiveBackfillEndpoints(t *testing.T) {
	fx := newMailArchiveFixture(t)
	folder := fx.folder
	fx.rt.setFetchFn(func(_ context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if p.WorkspaceID != "w" || p.ConversationExtID != "inbox" || p.Direction != "older" {
			t.Errorf("fetch params=%+v", p)
		}
		return wsext.HistoryFetchResult{Fetched: 3}, nil
	})

	// Status before any start: single -> 404, list -> empty.
	q := "?plugin_id=" + url.QueryEscape(folder.PluginID) + "&workspace_ext_id=" + url.QueryEscape(folder.WorkspaceExtID)
	if w := mailArchiveRequest(fx.mux, http.MethodGet, "/api/ext/chat/mail/archive/backfill"+q+"&folder_ext_id=inbox", "", false); w.Code != http.StatusNotFound {
		t.Fatalf("status-before-start=%d", w.Code)
	}
	list := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, http.MethodGet, "/api/ext/chat/mail/archive/backfill"+q, "", false), http.StatusOK)
	if got, _ := list["backfill"].([]any); len(got) != 0 {
		t.Fatalf("list-before-start=%v", list)
	}
	if w := mailArchiveRequest(fx.mux, http.MethodGet, "/api/ext/chat/mail/archive/backfill", "", false); w.Code != http.StatusBadRequest {
		t.Fatalf("status-no-scope=%d want 400", w.Code)
	}

	// Start -> running state; the worker pages to completion.
	st := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, http.MethodPost, "/api/ext/chat/mail/archive/backfill/start", mailArchiveFolderJSON(folder), true), http.StatusOK)
	if st["status"] != wsmailarchive.BackfillStatusRunning {
		t.Fatalf("start=%v", st)
	}
	wstestutil.Wait(t, "backfill completes", func() (bool, string) {
		got, found, err := fx.runner.Status(context.Background(), folder)
		if err != nil {
			return false, err.Error()
		}
		return found && got.Status == wsmailarchive.BackfillStatusCompleted, fmt.Sprintf("%+v", got)
	})
	st = mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, http.MethodGet, "/api/ext/chat/mail/archive/backfill"+q+"&folder_ext_id=inbox", "", false), http.StatusOK)
	if st["fetched_count"].(float64) != 3 {
		t.Fatalf("completed=%v", st)
	}
	list = mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, http.MethodGet, "/api/ext/chat/mail/archive/backfill"+q, "", false), http.StatusOK)
	if got, _ := list["backfill"].([]any); len(got) != 1 {
		t.Fatalf("list-after=%v", list)
	}
}

func TestExtMailArchiveBackfillPauseResumeAndRestart(t *testing.T) {
	fx := newMailArchiveFixture(t)
	folder := fx.folder
	release := make(chan struct{})
	fx.rt.setFetchFn(func(ctx context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if p.Cursor == "" {
			// First page blocks so Pause lands mid-flight, then offers a
			// next cursor that the paused checkpoint must refuse.
			select {
			case <-release:
			case <-ctx.Done():
				return wsext.HistoryFetchResult{}, ctx.Err()
			}
			cursor := " c1"
			return wsext.HistoryFetchResult{NextCursor: &cursor, Fetched: 2}, nil
		}
		return wsext.HistoryFetchResult{Fetched: 3}, nil
	})

	// Blank and whitespace-aliased folder identities never reach the runner
	// as trimmed aliases.
	spaced := folder
	spaced.FolderExtID = " inbox"
	startURL := "/api/ext/chat/mail/archive/backfill/start"
	if w := mailArchiveRequest(fx.mux, http.MethodPost, startURL, `{"plugin_id":"mail-test","workspace_ext_id":"w","folder_ext_id":" "}`, true); w.Code != http.StatusBadRequest {
		t.Fatalf("blank folder=%d want 400", w.Code)
	}
	if w := mailArchiveRequest(fx.mux, http.MethodPost, startURL, mailArchiveFolderJSON(spaced), true); w.Code != http.StatusNotFound {
		t.Fatalf("spaced folder=%d want 404 (%s)", w.Code, w.Body.String())
	}

	st := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, http.MethodPost, startURL, mailArchiveFolderJSON(folder), true), http.StatusOK)
	if st["status"] != wsmailarchive.BackfillStatusRunning {
		t.Fatalf("start=%v", st)
	}
	wstestutil.WaitSignal(t, "first fetch entered", fx.rt.entered)
	st = mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, http.MethodPost, "/api/ext/chat/mail/archive/backfill/pause", mailArchiveFolderJSON(folder), true), http.StatusOK)
	if st["status"] != wsmailarchive.BackfillStatusPaused {
		t.Fatalf("pause=%v", st)
	}
	close(release)
	// The in-flight page's checkpoint must lose to the pause: fetched_count
	// stays 0 at the pre-pause cursor even though the fetch returned 2.
	wstestutil.Wait(t, "paused page discarded", func() (bool, string) {
		got, found, err := fx.runner.Status(context.Background(), folder)
		if err != nil {
			return false, err.Error()
		}
		// Worker idle is not observable cross-package; fetched_count==0 is
		// only stable once the checkpoint CAS has been attempted and lost
		// OR has not run yet, so also require the queue to have drained by
		// observing a Resume below. Here we only pin the durable pause.
		return found && got.Status == wsmailarchive.BackfillStatusPaused && got.FetchedCount == 0, fmt.Sprintf("%+v", got)
	})

	st = mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, http.MethodPost, "/api/ext/chat/mail/archive/backfill/resume", mailArchiveFolderJSON(folder), true), http.StatusOK)
	if st["status"] != wsmailarchive.BackfillStatusRunning {
		t.Fatalf("resume=%v", st)
	}
	// The paused page was never checkpointed: after Resume it replays from
	// the pre-pause cursor "" and counts exactly once at its eventual
	// commit (2 replayed + 3 terminal), never skipped and never double-led.
	wstestutil.Wait(t, "resumed backfill replays paused page then completes", func() (bool, string) {
		got, found, err := fx.runner.Status(context.Background(), folder)
		if err != nil {
			return false, err.Error()
		}
		return found && got.Status == wsmailarchive.BackfillStatusCompleted && got.FetchedCount == 5 && got.OldestCursor == " c1", fmt.Sprintf("%+v", got)
	})
	fx.rt.mu.Lock()
	cursors := make([]string, len(fx.rt.fetches))
	for i, params := range fx.rt.fetches {
		cursors[i] = params.Cursor
	}
	fx.rt.mu.Unlock()
	if len(cursors) != 3 || cursors[0] != "" || cursors[1] != "" || cursors[2] != " c1" {
		t.Fatalf("fetch cursors=%q, want empty,empty,space-c1 (paused page replayed from checkpoint)", cursors)
	}

	// Pause of a never-started folder is a clean 404.
	ghost := wsmailarchive.Folder{PluginID: folder.PluginID, WorkspaceExtID: folder.WorkspaceExtID, FolderExtID: "ghost"}
	// "ghost" has no mail_folder row; Pause goes straight to the store.
	if w := mailArchiveRequest(fx.mux, http.MethodPost, "/api/ext/chat/mail/archive/backfill/pause", mailArchiveFolderJSON(ghost), true); w.Code != http.StatusNotFound {
		t.Fatalf("pause-ghost=%d want 404 (%s)", w.Code, w.Body.String())
	}

	// Restart: a durable running row in a second folder is rediscovered by
	// a fresh runner's ResumeRunning (the production startup call) and
	// pages to completion. (A completed folder conflicts StartBackfill by
	// design, so the restart leg uses its own folder.)
	result, err := fx.d.extCache.Upsert(context.Background(), folder.PluginID, wsext.CacheUpsertParams{
		Mode:    wsext.CacheUpsertModeDelta,
		Records: []wsext.CacheUpsertRecord{{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "archive"}, Data: map[string]any{"kind": "mail_folder", "folder_role": "archive", "display_name": "archive"}}},
	})
	if err != nil || len(result.Rejected) > 0 || result.Applied != 1 {
		t.Fatalf("seed archive folder=%+v err=%v", result, err)
	}
	restartFolder := wsmailarchive.Folder{PluginID: folder.PluginID, WorkspaceExtID: folder.WorkspaceExtID, FolderExtID: "archive"}
	if _, err := fx.archive.StartBackfill(context.Background(), restartFolder); err != nil {
		t.Fatalf("restart StartBackfill: %v", err)
	}
	fx.rt.setFetchFn(func(_ context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if p.ConversationExtID != "archive" {
			t.Errorf("restart fetch params=%+v", p)
		}
		return wsext.HistoryFetchResult{Fetched: 1}, nil
	})
	runner2 := wschat.NewMailBackfillRunner(fx.d.extChat, fx.archive, wschat.MailBackfillOptions{PageLimit: 2, MinInterval: -1})
	t.Cleanup(func() { _ = runner2.Close(context.Background()) })
	resumed, err := runner2.ResumeRunning(context.Background())
	if err != nil || len(resumed) != 1 {
		t.Fatalf("ResumeRunning=%v err=%v", resumed, err)
	}
	wstestutil.Wait(t, "restarted backfill completes", func() (bool, string) {
		got, found, err := fx.runner.Status(context.Background(), restartFolder)
		if err != nil {
			return false, err.Error()
		}
		return found && got.Status == wsmailarchive.BackfillStatusCompleted, fmt.Sprintf("%+v", got)
	})
}

func TestExtMailArchiveBackfillUnavailableCaps(t *testing.T) {
	fx := newMailArchiveFixture(t)
	folder := fx.folder

	fx.rt.setCaps([]string{"chat"})
	w := mailArchiveRequest(fx.mux, http.MethodPost, "/api/ext/chat/mail/archive/backfill/start", mailArchiveFolderJSON(folder), true)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing caps start=%d want 503 (%s)", w.Code, w.Body.String())
	}
	if _, found, err := fx.runner.Status(context.Background(), folder); err != nil || found {
		t.Fatalf("rejected start left a row: found=%v err=%v", found, err)
	}

	fx.rt.setCaps(wschat.CapabilityNames())
	fx.rt.setHasSnap(false)
	w = mailArchiveRequest(fx.mux, http.MethodPost, "/api/ext/chat/mail/archive/backfill/start", mailArchiveFolderJSON(folder), true)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unregistered plugin start=%d want 503", w.Code)
	}
	fx.rt.setHasSnap(true)
}

func TestExtMailArchiveSearchFederatesThroughChatEndpoint(t *testing.T) {
	fx := newMailArchiveFixture(t)
	mailArchiveSeedMessage(t, fx.archive, "m-search")
	path := "/api/ext/chat/search?plugin_id=" + mailArchiveTestPlugin + "&workspace_id=w&domain=mail&q=quixoticterm"
	w := mailArchiveRequest(fx.mux, http.MethodGet, path, "", false)
	if w.Code != http.StatusOK {
		t.Fatalf("search=%d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "m-search") {
		t.Fatalf("search body lacks archive hit: %s", w.Body.String())
	}
}

// --- startup wiring via openExtensions with a real global config file ---

func mailArchiveStartupDaemon(t *testing.T, dir string, opts wsconfig.Options, logs *bytes.Buffer) *Daemon {
	t.Helper()
	d := &Daemon{dir: dir, config: &ConfigBackend{Options: opts}, log: io.Discard}
	d.openExtensions(logs)
	t.Cleanup(d.closeExtensions)
	return d
}

func writeGlobalMailArchiveOverride(t *testing.T, configHome, value string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"overrides": map[string]string{ExtMailArchiveDBPathKey: value}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(configHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configHome, "config.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExtMailArchiveStartupDefaultGlobalOverrideAndProjectIgnored(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		dir := t.TempDir()
		opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
		var logs bytes.Buffer
		d := mailArchiveStartupDaemon(t, dir, opts, &logs)
		if d.ExtMailArchive() == nil {
			t.Fatalf("archive missing: %s", logs.String())
		}
		if got, want := d.ExtMailArchive().Path(), filepath.Join(dir, wsmailarchive.DefaultDBName); got != want {
			t.Fatalf("path=%s want %s", got, want)
		}
		if d.ExtChat() == nil || d.ExtMailBackfill() == nil {
			t.Fatalf("chat/backfill missing: %s", logs.String())
		}
		if !strings.Contains(logs.String(), "mail archive ready") {
			t.Fatalf("logs=%s", logs.String())
		}
	})

	t.Run("global override", func(t *testing.T) {
		dir := t.TempDir()
		configHome := t.TempDir()
		target := filepath.Join(t.TempDir(), "nested", "custom-archive.sqlite")
		writeGlobalMailArchiveOverride(t, configHome, target)
		opts := wsconfig.Options{ConfigHome: configHome, CacheHome: t.TempDir()}
		var logs bytes.Buffer
		d := mailArchiveStartupDaemon(t, dir, opts, &logs)
		if d.ExtMailArchive() == nil {
			t.Fatalf("archive missing: %s", logs.String())
		}
		if got := d.ExtMailArchive().Path(); got != target {
			t.Fatalf("path=%s want override %s", got, target)
		}
		if !d.extMailArchiveOverrideConfigured() {
			t.Fatal("override_configured=false")
		}
	})

	t.Run("project value ignored", func(t *testing.T) {
		dir := t.TempDir()
		configHome := t.TempDir()
		repoRoot := t.TempDir()
		projectTarget := filepath.Join(t.TempDir(), "project-archive.sqlite")
		raw, err := json.Marshal(map[string]any{"overrides": map[string]string{ExtMailArchiveDBPathKey: projectTarget}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(repoRoot, ".ws-workflow"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoRoot, ".ws-workflow", "config.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		opts := wsconfig.Options{ConfigHome: configHome, CacheHome: t.TempDir(), RepoRoot: repoRoot}
		var logs bytes.Buffer
		d := mailArchiveStartupDaemon(t, dir, opts, &logs)
		if d.ExtMailArchive() == nil {
			t.Fatalf("archive missing: %s", logs.String())
		}
		if got, want := d.ExtMailArchive().Path(), filepath.Join(dir, wsmailarchive.DefaultDBName); got != want {
			t.Fatalf("project-scoped value applied: path=%s want default %s", got, want)
		}
		if _, err := os.Stat(projectTarget); !os.IsNotExist(err) {
			t.Fatalf("project target created: err=%v", err)
		}
	})
}

func TestExtMailArchiveStartupCorruptAndRelativeKeepChat(t *testing.T) {
	t.Run("corrupt target refused untouched", func(t *testing.T) {
		dir := t.TempDir()
		garbage := []byte("not a sqlite database at all")
		target := filepath.Join(dir, wsmailarchive.DefaultDBName)
		if err := os.WriteFile(target, garbage, 0o644); err != nil {
			t.Fatal(err)
		}
		opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
		var logs bytes.Buffer
		d := mailArchiveStartupDaemon(t, dir, opts, &logs)
		if d.ExtMailArchive() != nil {
			t.Fatal("corrupt archive opened")
		}
		if d.ExtMailArchiveError() == "" || !strings.Contains(logs.String(), "mail archive unavailable") {
			t.Fatalf("diagnostic missing: err=%q logs=%s", d.ExtMailArchiveError(), logs.String())
		}
		if d.ExtCache() == nil || d.ExtChat() == nil || d.ExtSupervisor() == nil {
			t.Fatalf("chat host lost with corrupt archive: cache=%v chat=%v sup=%v", d.ExtCache() != nil, d.ExtChat() != nil, d.ExtSupervisor() != nil)
		}
		got, err := os.ReadFile(target)
		if err != nil || string(got) != string(garbage) {
			t.Fatalf("corrupt file mutated: %q err=%v", got, err)
		}
		// The endpoint reports the same safe diagnostic.
		mux := http.NewServeMux()
		d.registerExtChatRoutes(mux)
		w := mailArchiveRequest(mux, http.MethodGet, "/api/ext/chat/mail/archive/stats", "", false)
		body := mailArchiveWantJSON(t, w, http.StatusServiceUnavailable)
		if body["reason"] != d.ExtMailArchiveError() {
			t.Fatalf("stats reason=%v want %q", body["reason"], d.ExtMailArchiveError())
		}
	})

	t.Run("relative override rejected", func(t *testing.T) {
		dir := t.TempDir()
		configHome := t.TempDir()
		writeGlobalMailArchiveOverride(t, configHome, filepath.Join("relative", "mail-archive.sqlite"))
		opts := wsconfig.Options{ConfigHome: configHome, CacheHome: t.TempDir()}
		var logs bytes.Buffer
		d := mailArchiveStartupDaemon(t, dir, opts, &logs)
		if d.ExtMailArchive() != nil {
			t.Fatal("relative override opened an archive")
		}
		if !strings.Contains(d.ExtMailArchiveError(), "absolute") {
			t.Fatalf("err=%q", d.ExtMailArchiveError())
		}
		if d.ExtChat() == nil {
			t.Fatalf("chat lost: %s", logs.String())
		}
	})
}

func TestExtMailArchiveStartupStagingFailureKeepsChatAndCleanCloseLog(t *testing.T) {
	dir := t.TempDir()
	// A regular file where the staging directory must be makes supervisor
	// staging init fail; chat must survive without mail streaming.
	if err := os.WriteFile(filepath.Join(dir, wsext.MailArchiveStagingDirName), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	var logs, closeLogs bytes.Buffer
	d := &Daemon{dir: dir, config: &ConfigBackend{Options: opts}, log: &closeLogs}
	d.openExtensions(&logs)
	if d.ExtMailArchive() == nil {
		t.Fatalf("archive missing: %s", logs.String())
	}
	if d.ExtSupervisor() == nil || d.ExtChat() == nil {
		t.Fatalf("chat lost after staging failure: sup=%v chat=%v logs=%s", d.ExtSupervisor() != nil, d.ExtChat() != nil, logs.String())
	}
	if d.extMailStreamErr == "" || !strings.Contains(logs.String(), "mail archive streaming unavailable") {
		t.Fatalf("stream diagnostic missing: err=%q logs=%s", d.extMailStreamErr, logs.String())
	}
	archivePath := d.ExtMailArchive().Path()
	d.closeExtensions()
	if !strings.Contains(closeLogs.String(), "mail archive closed (WAL checkpoint verified") {
		t.Fatalf("clean-close log missing: %s", closeLogs.String())
	}
	if d.ExtMailArchive() != nil {
		t.Fatal("archive not released")
	}
	// The checkpointed single file reopens cleanly (safe relocation premise).
	reopened, err := wsmailarchive.Open(dir, "")
	if err != nil {
		t.Fatalf("reopen checkpointed archive: %v", err)
	}
	if reopened.Path() != archivePath {
		t.Fatalf("reopened path=%s want %s", reopened.Path(), archivePath)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestMailArchiveCloseLogRelocationGuidance pins decision 9 at the
// logMailArchiveClose seam: the verified single-file move guidance is
// emitted only when quiescence and the archive checkpoint both succeed.
// A prior quiescence failure (for example an exhausted shutdown deadline
// joining the backfill worker) or a checkpoint failure yields only the
// retain-the-original failure guidance, never the affirmative move text.
func TestMailArchiveCloseLogRelocationGuidance(t *testing.T) {
	quiescenceErr := errors.New("quiescence sentinel: worker did not join")
	checkpointErr := errors.New("checkpoint sentinel: busy")
	const (
		failureGuidance = "keep the original mail-archive.sqlite with its -wal/-shm sidecars together"
		doNotCopy       = "do not copy only the .sqlite file"
		verifiedMove    = "WAL checkpoint verified; only the mail-archive.sqlite file needs to be moved to relocate"
	)
	cases := []struct {
		name       string
		priorErr   error
		archiveErr error
		wantSub    []string
		wantAbsent []string
	}{
		{
			name:       "quiescence failure",
			priorErr:   quiescenceErr,
			archiveErr: nil,
			wantSub:    []string{"mail archive close not verified clean", quiescenceErr.Error(), failureGuidance, doNotCopy},
			wantAbsent: []string{verifiedMove, "mail archive closed (WAL checkpoint verified"},
		},
		{
			name:       "checkpoint failure",
			priorErr:   nil,
			archiveErr: checkpointErr,
			wantSub:    []string{"mail archive close failed", checkpointErr.Error(), failureGuidance, doNotCopy},
			wantAbsent: []string{verifiedMove, "mail archive closed (WAL checkpoint verified"},
		},
		{
			name:       "quiescence and checkpoint failure",
			priorErr:   quiescenceErr,
			archiveErr: checkpointErr,
			wantSub:    []string{"mail archive close failed", quiescenceErr.Error(), checkpointErr.Error(), failureGuidance, doNotCopy},
			wantAbsent: []string{verifiedMove, "mail archive closed (WAL checkpoint verified"},
		},
		{
			name:       "complete success",
			priorErr:   nil,
			archiveErr: nil,
			wantSub:    []string{"mail archive closed (" + verifiedMove + ")"},
			wantAbsent: []string{failureGuidance, doNotCopy, "close failed", "not verified clean"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logMailArchiveClose(&logs, tc.priorErr, tc.archiveErr)
			out := logs.String()
			for _, want := range tc.wantSub {
				if !strings.Contains(out, want) {
					t.Fatalf("log %q lacks %q", out, want)
				}
			}
			for _, absent := range tc.wantAbsent {
				if strings.Contains(out, absent) {
					t.Fatalf("log %q unexpectedly contains %q", out, absent)
				}
			}
		})
	}
}
