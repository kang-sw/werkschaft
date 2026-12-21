package wsdashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wschat/mockadapter"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The test binary is the real isolated stdio adapter, avoiding a second build
// and requiring no Python interpreter for the mock scenarios.
func TestChatMockAdapterProcess(t *testing.T) {
	scenario := os.Getenv("WS_CHAT_MOCK_E2E")
	if scenario == "" {
		return
	}
	if err := mockadapter.Run(context.Background(), os.Stdin, os.Stdout, mockadapter.Options{Scenario: scenario, Seed: 42}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

const chatMockPlugin = "mock-chat"
const chatMockBase = "/api/ext/chat/plugins/" + chatMockPlugin
const chatMockRoom = chatMockBase + "/conversations/" + mockadapter.ConversationID

func chatMockFixture(t *testing.T, scenario string) (*Daemon, *http.ServeMux, context.Context, func(time.Duration)) {
	t.Helper()
	d, mux, ctx, advance, _, _ := chatMockSetup(t, scenario, false)
	return d, mux, ctx, advance
}

// chatMockSetup builds the isolated supervisor/subprocess-adapter fixture.
// With withMailArchive it mirrors production extension_host.go (ticket
// 261221 1A): RegisterWithMailArchive before any sync, supervisor
// mail_archive_stream staging under the cache dir, the service
// MailArchive option, and a backfill runner — so lv4-chat-mail mail
// records are archived and the >25MiB demo payload streams for real.
func chatMockSetup(t *testing.T, scenario string, withMailArchive bool) (*Daemon, *http.ServeMux, context.Context, func(time.Duration), *wsmailarchive.Store, string) {
	t.Helper()
	ctx, _ := wstestutil.WaitContext(t)
	cache, err := wsext.OpenCache(t.TempDir(), wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cache.Close(); err != nil {
			t.Error(err)
		}
	})
	blobs, err := wsext.NewBlobStore(cache.Dir(), wsext.BlobStoreOptions{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(blobs.Close)
	var clockMu sync.Mutex
	now := time.Now()
	bus := wsext.NewEphemeralBus(func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now })
	d := &Daemon{extCache: cache, extBlobs: blobs, extEphemeral: bus}
	var archive *wsmailarchive.Store
	var archiveDir string
	supOpts := wsext.SupervisorOptions{
		StateStore: wsext.NewStateStore(filepath.Join(cache.Dir(), wsext.StateFileName)), CredStore: wscred.NewStore(filepath.Join(cache.Dir(), "auth", wscred.FileName)), Cache: cache, Blobs: blobs, Ephemeral: bus,
		BaseEnv: append(os.Environ(), "WS_CHAT_MOCK_E2E="+scenario),
		OnStatus: func(s wsext.PluginSnapshot) {
			d.extChatEvents.publish(s.PluginID, []wsext.ProjectionEvent{{Kind: "plugin.status", Payload: s}})
		},
	}
	if withMailArchive {
		archiveDir = t.TempDir()
		var err error
		archive, err = wsmailarchive.Open(archiveDir, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = archive.Close() })
		d.extMailArchive = archive
		supOpts.MailArchive = archive
		supOpts.MailArchiveStagingDir = filepath.Join(cache.Dir(), wsext.MailArchiveStagingDirName)
		if err := wschat.RegisterWithMailArchive(ctx, cache, []string{chatMockPlugin}, nil, d.extChatEvents.publish, archive, blobs); err != nil {
			t.Fatal(err)
		}
	} else if err := wschat.Register(ctx, cache, nil, nil, d.extChatEvents.publish); err != nil {
		t.Fatal(err)
	}
	sup, err := wsext.NewSupervisor(supOpts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sup.Close(context.Background()) })
	d.extSupervisor = sup
	d.extChat = wschat.NewService(cache, sup, blobs, wschat.Options{Publish: d.extChatEvents.publish, MailArchive: archive})
	if withMailArchive {
		d.extMailBackfill = wschat.NewMailBackfillRunner(d.extChat, archive, wschat.MailBackfillOptions{})
	}
	d.rememberExtChatPlugin(chatMockPlugin, "Mock chat")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// RuntimeExec resolves slash-containing commands inside the plugin directory.
	// Prefer a hard link on Unix to avoid repeatedly copying the large dashboard
	// binary. On Windows, hard-linking the currently running test executable
	// causes TempDir cleanup to fail with ERROR_ACCESS_DENIED because the test
	// process still maps the shared image section, so copy an independent image.
	adapterName := "mock-adapter" + filepath.Ext(exe)
	adapterPath := filepath.Join(cache.Dir(), adapterName)
	linkErr := errors.New("skip hard link on windows")
	if runtime.GOOS != "windows" {
		linkErr = os.Link(exe, adapterPath)
	}
	if linkErr != nil {
		source, err := os.Open(exe)
		if err != nil {
			t.Fatal(err)
		}
		destination, err := os.OpenFile(adapterPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			_ = source.Close()
			t.Fatal(err)
		}
		_, copyErr := io.Copy(destination, source)
		closeErr := destination.Close()
		_ = source.Close()
		if copyErr != nil {
			t.Fatal(copyErr)
		}
		if closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	if _, err := sup.Register(wsext.PluginSpec{ID: chatMockPlugin, Dir: cache.Dir(), Runtime: wsext.RuntimeExec, Command: []string{"./" + adapterName, "-test.run=^TestChatMockAdapterProcess$"}, RunMode: wsext.RunModeOnDemand, TrustConsentValid: true}, true); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	d.registerExtChatRoutes(mux)
	return d, mux, ctx, func(delta time.Duration) { clockMu.Lock(); now = now.Add(delta); clockMu.Unlock() }, archive, archiveDir
}

func chatMockEvent(t *testing.T, lines <-chan extChatSSELine, kind string) extChatEvent {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("SSE closed before " + kind)
			}
			if line.err != nil {
				t.Fatal(line.err)
			}
			if line.kind == kind {
				return line.event
			}
		case <-timer.C:
			t.Fatal("waiting for SSE " + kind)
		}
	}
}

func chatMockCount(t *testing.T, d *Daemon, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := d.extCache.WithReadTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, query, args...).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestChatMockE2E(t *testing.T) {
	for _, scenario := range []string{"lv1-basic", "lv2-standard", "lv3-full-org", "lv4-chat-mail", "group-chat-only", "fault-rate-limit", "fault-reauth", "fault-offline", "echo-race", "ephemeral-burst", "blob-lazy"} {
		t.Run(scenario, func(t *testing.T) {
			d, mux, ctx, advance := chatMockFixture(t, scenario)
			// Start through Supervisor and wait for its initialize exchange before opening
			// SSE, so the next sync is the observed producer boundary.
			if err := d.extSupervisor.Call(ctx, chatMockPlugin, wsext.MethodExtPing, nil, nil); err != nil {
				t.Fatal(err)
			}
			if scenario == "fault-reauth" {
				_ = d.extSupervisor.SyncStart(ctx, chatMockPlugin)
				for _, id := range []string{"mock-auth-1", "mock-auth-2"} {
					wstestutil.Wait(t, "active "+id, func() (bool, string) {
						s, _ := d.extSupervisor.Snapshot(chatMockPlugin)
						return s.ActiveChallenge != nil && s.ActiveChallenge.ChallengeID == id, fmt.Sprintf("%+v", s)
					})
					s, _ := d.extSupervisor.Snapshot(chatMockPlugin)
					if id == "mock-auth-1" {
						if s.ActiveChallenge.ChallengeAssetBlobID == "" {
							t.Fatal("missing challenge asset")
						}
						if _, _, err := d.extBlobs.OpenBlob(ctx, chatMockPlugin, s.ActiveChallenge.ChallengeAssetBlobID); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := d.extSupervisor.SubmitAuth(ctx, chatMockPlugin, id, map[string]string{"code": "123456", "answer": "ok"}); err != nil {
						t.Fatal(err)
					}
				}
				s, _ := d.extSupervisor.Snapshot(chatMockPlugin)
				if s.AuthState != wsext.AuthStateAuthenticated || s.ActiveChallenge != nil {
					t.Fatalf("auth did not converge: %+v", s)
				}
			}
			server := httptest.NewServer(mux)
			defer server.Close()
			lines, stop := extChatOpenStream(t, server, "/api/ext/chat/events?plugin_id="+chatMockPlugin)
			defer stop()
			syncBody := fmt.Sprintf(`{"workspace_id":%q,"conversation_ext_id":%q}`, mockadapter.WorkspaceID, mockadapter.ConversationID)
			want := 200
			if scenario == "fault-offline" {
				want = 503
			}
			extChatWant(t, extChatAPIRequest(mux, "POST", chatMockBase+"/sync-now", syncBody), want)
			extChatWant(t, extChatAPIRequest(mux, "GET", chatMockBase+"/workspaces", ""), 200)
			rooms := extChatWant(t, extChatAPIRequest(mux, "GET", chatMockBase+"/conversations?workspace_id="+mockadapter.WorkspaceID, ""), 200)
			if scenario == "group-chat-only" && (strings.Contains(string(rooms["conversations"]), "channel_public") || !strings.Contains(string(rooms["conversations"]), "mpim")) {
				t.Fatalf("group rooms %s", rooms["conversations"])
			}
			page := extChatWant(t, extChatAPIRequest(mux, "GET", chatMockRoom+"/messages?workspace_id="+mockadapter.WorkspaceID, ""), 200)
			var messages []wschat.Message
			if err := json.Unmarshal(page["messages"], &messages); err != nil || len(messages) == 0 {
				t.Fatalf("seed timeline %s: %v", page["messages"], err)
			}
			// Query by the seed's own plain fallback: the HTTP query must traverse the
			// SQLite FTS index even for adapters without search_remote or while offline.
			var term string
			for _, word := range strings.Fields(messages[0].TextMD) {
				if len(word) > 2 && strings.Trim(word, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
					term = word
					break
				}
			}
			if term == "" {
				t.Fatalf("seed has no searchable word: %+v", messages[0])
			}
			search := extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/search?q="+term+"&plugin_id="+chatMockPlugin, ""), 200)
			if string(search["hits"]) == "[]" {
				t.Fatalf("FTS missed seed: %s", search["hits"])
			}
			if chatMockCount(t, d, "SELECT count(*) FROM chat_messages WHERE plugin_id=?", chatMockPlugin) == 0 {
				t.Fatal("projection missing")
			}

			if scenario == "ephemeral-burst" {
				// The initial burst has already passed Supervisor before sync replied.
				wstestutil.Wait(t, "all three ephemeral kinds", func() (bool, string) { a := d.extEphemeral.Active(chatMockPlugin); return len(a) == 3, fmt.Sprint(a) })
				before := chatMockCount(t, d, "SELECT total_changes()")
				extChatWant(t, extChatAPIRequest(mux, "POST", chatMockBase+"/sync-now", syncBody), 200)
				if after := chatMockCount(t, d, "SELECT total_changes()"); after != before {
					t.Fatalf("ephemeral burst wrote SQLite: %d -> %d", before, after)
				}
				// TTL pruning itself must never mutate SQLite.
				for _, ev := range d.extEphemeral.Active(chatMockPlugin) {
					if ev.TTLMs < 1000 || ev.TTLMs > 300000 {
						t.Fatalf("TTL %+v", ev)
					}
				}
				chatMockEvent(t, lines, "ephemeral")
				advance(6 * time.Minute)
				if len(d.extEphemeral.Active(chatMockPlugin)) != 0 {
					t.Fatal("expired ephemeral retained")
				}
				if after := chatMockCount(t, d, "SELECT total_changes()"); after != before {
					t.Fatalf("ephemeral expiry wrote SQLite: %d -> %d", before, after)
				}
			}
			extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/drawers", `{"plugin_id":"mock-chat","domain":"chat","label":"Fixture"}`), 201)
			chatMockEvent(t, lines, "drawer.changed")
			if scenario == "blob-lazy" {
				if n := chatMockCount(t, d, "SELECT count(*) FROM ext_blobs WHERE plugin_id=?", chatMockPlugin); n != 0 {
					t.Fatalf("timeline eagerly fetched %d blobs", n)
				}
				var markup wschat.Markup
				if err := json.Unmarshal([]byte(messages[0].ExtTagsJSON), &markup); err != nil || markup.Version != 1 {
					t.Fatalf("projected markup: %+v %v", markup, err)
				}
				image := false
				for _, node := range markup.Nodes {
					if node.Kind == "image" && node.Ref == mockadapter.ImageRef {
						image = true
					}
				}
				if !image {
					t.Fatalf("image AST missing: %+v", markup)
				}
				if !strings.Contains(string(page["messages"]), `image`) || !strings.Contains(string(page["messages"]), `ext_tags_json`) {
					t.Fatalf("markup missing: %s", page["messages"])
				}
				for _, ref := range []string{mockadapter.ImageRef, mockadapter.ThumbnailRef, mockadapter.AttachmentRef} {
					for _, purpose := range []string{"thumbnail", "full"} {
						w := chatBlobRequest(mux, "GET", chatMockPlugin, ref, purpose, "")
						if w.Code != 200 || w.Body.Len() == 0 || w.Header().Get("X-Content-Type-Options") != "nosniff" {
							t.Fatalf("blob %s/%s: %d %s", ref, purpose, w.Code, w.Body.String())
						}
						again := chatBlobRequest(mux, "GET", chatMockPlugin, ref, purpose, "")
						if again.Code != 200 || again.Body.String() != w.Body.String() {
							t.Fatal("cached blob differs")
						}
					}
				}
			}
			if scenario == "lv4-chat-mail" {
				for _, role := range []string{"inbox", "sent", "drafts", "trash"} {
					if !strings.Contains(string(rooms["conversations"]), `"folder_role":"`+role+`"`) {
						t.Fatalf("missing mail role %s", role)
					}
				}
			}
			if scenario == "lv4-chat-mail" {
				mail := fmt.Sprintf(`{"workspace_id":%q,"client_msg_id":"e2e-mail","text_md":"outbound mail","mail_meta":{"subject":"E2E subject","to":["recipient@example.invalid"]}}`, mockadapter.WorkspaceID)
				extChatWant(t, extChatAPIRequest(mux, "POST", chatMockBase+"/conversations/mock-inbox/messages", mail), 200)
				if n := chatMockCount(t, d, "SELECT count(*) FROM chat_messages WHERE plugin_id=? AND conversation_ext_id='mock-sent' AND client_msg_id='e2e-mail'", chatMockPlugin); n != 1 {
					t.Fatalf("mail composer missed Sent folder: %d", n)
				}
			}
			payload := fmt.Sprintf(`{"workspace_id":%q,"text_md":"E2E unique message","client_msg_id":"e2e-send"}`, mockadapter.WorkspaceID)
			if scenario == "fault-offline" {
				extChatWant(t, extChatAPIRequest(mux, "POST", chatMockRoom+"/messages", payload), 503)
				return
			}
			if scenario == "fault-rate-limit" {
				failure := extChatWant(t, extChatAPIRequest(mux, "POST", chatMockRoom+"/messages", payload), 429)
				if string(failure["error"]) != `"RATE_LIMITED"` || string(failure["retry_after_ms"]) != "1" {
					t.Fatal(failure)
				}
			}
			extChatWant(t, extChatAPIRequest(mux, "POST", chatMockRoom+"/messages", payload), 200)
			if count := chatMockCount(t, d, "SELECT count(*) FROM chat_messages WHERE plugin_id=? AND client_msg_id='e2e-send'", chatMockPlugin); count != 1 {
				t.Fatalf("echo/retry duplicate count=%d", count)
			}
			if scenario == "lv3-full-org" || scenario == "lv4-chat-mail" {
				extChatWant(t, extChatAPIRequest(mux, "GET", chatMockBase+"/users?workspace_id="+mockadapter.WorkspaceID, ""), 200)
				extChatWant(t, extChatAPIRequest(mux, "GET", chatMockBase+"/org-tree?workspace_id="+mockadapter.WorkspaceID, ""), 200)
			}
			if scenario == "lv2-standard" {
				extChatWant(t, extChatAPIRequest(mux, "PATCH", chatMockRoom+"/prefs", fmt.Sprintf(`{"workspace_id":%q,"allow_approval_mode":true}`, mockadapter.WorkspaceID)), 200)
				p, err := d.extChat.CreateProposal(ctx, wschat.CreateProposalInput{PluginID: chatMockPlugin, WorkspaceID: mockadapter.WorkspaceID, ConversationExtID: mockadapter.ConversationID, Kind: "message", Mode: "approval", Payload: json.RawMessage(`{"text_md":"approved proposal"}`)})
				if err != nil {
					t.Fatal(err)
				}
				chatMockEvent(t, lines, "proposal.created")
				extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/proposals/"+p.ProposalID+"/approve", ""), 200)
				approved, err := d.extChat.Proposal(ctx, p.ProposalID)
				if err != nil || approved.Status != "sent" || approved.ResultExtMsgID == "" {
					t.Fatalf("approval %+v %v", approved, err)
				}
			}
		})
	}
}

// No HTTP sync or explicit Supervisor.SyncStart: the background lifecycle seeds cache.
func TestChatMockBackgroundSyncStart(t *testing.T) {
	d, _, ctx, _ := chatMockFixture(t, "lv1-basic")
	if _, err := d.extSupervisor.SetRunMode(ctx, chatMockPlugin, wsext.RunModeBackground); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "background mock seeded messages", func() (bool, string) {
		n := chatMockCount(t, d, "SELECT count(*) FROM chat_messages")
		return n > 0, fmt.Sprintf("messages=%d", n)
	})
}
