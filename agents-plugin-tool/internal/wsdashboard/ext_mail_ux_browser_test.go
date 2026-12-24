//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wschat/mockadapter"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// extMailCDNHost is the synthetic remote-image host of the seeded mails.
// Chromium keeps a resolver rule for it (collecting any browser request to
// it as a failure), while the host proxy resolves it through the daemon's
// dial seam to the local httptest listener below.
const extMailCDNHost = "cdn.example"

type extMailCDNRequest struct {
	Path          string `json:"path"`
	Origin        string `json:"origin"`
	Cookie        string `json:"cookie"`
	Referer       string `json:"referer"`
	Authorization string `json:"authorization"`
	Aborted       bool   `json:"aborted"`
}

// extMailCDN is a real second origin holding the remote images of the mails.
// The browser must never talk to it: only the host proxy fetches, through the
// per-daemon dial seam, and no path sends CORS headers.
type extMailCDN struct {
	mu            sync.Mutex
	requests      []*extMailCDNRequest
	plainAttempts int // /plain.png fails transiently on its first attempt only
	raster        []byte
	stop          chan struct{}
}

func (c *extMailCDN) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	entry := &extMailCDNRequest{Path: r.URL.Path, Origin: r.Header.Get("Origin"), Cookie: r.Header.Get("Cookie"), Referer: r.Header.Get("Referer"), Authorization: r.Header.Get("Authorization")}
	c.mu.Lock()
	c.requests = append(c.requests, entry)
	plainAttempt := 0
	if r.URL.Path == "/plain.png" {
		c.plainAttempts++
		plainAttempt = c.plainAttempts
	}
	c.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	const vector = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40"><rect width="40" height="40" fill="red"/></svg>`
	switch r.URL.Path {
	case "/plain.png":
		if plainAttempt == 1 {
			// Deliberate transient failure: only the browser's retry succeeds,
			// and it succeeds through the host proxy with no CORS opening.
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(c.raster)
	case "/vector.svg":
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, vector)
	case "/disguised.png":
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, vector)
	case "/slow.png":
		// Answers only by losing its client, or when the fixture ends.
		select {
		case <-r.Context().Done():
			c.mu.Lock()
			entry.Aborted = true
			c.mu.Unlock()
		case <-c.stop:
		}
	default:
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(c.raster)
	}
}

func extMailRaster(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 240, 96))
	for y := range 96 {
		for x := range 240 {
			img.Set(x, y, color.RGBA{R: uint8(40 + x/3), G: uint8(90 + y), B: 170, A: 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

type extMailUXFixture struct {
	d   *Daemon
	cdn *extMailCDN
}

// control stands in for the linked session and the remote image host. It has
// no part in anything a person does in the browser.
func (f *extMailUXFixture) control(w http.ResponseWriter, r *http.Request) {
	q, ctx := r.URL.Query(), r.Context()
	var answer any = map[string]bool{"ok": true}
	var err error
	switch strings.TrimPrefix(r.URL.Path, "/") {
	case "draft":
		answer, err = f.d.extChat.CreateLinkedMailDraft(ctx, wschat.CreateLinkedMailDraftInput{
			AllowedPlugins: []string{chatMockPlugin}, PluginID: chatMockPlugin, WorkspaceID: mockadapter.WorkspaceID,
			SessionKey: q.Get("session"), To: []string{q.Get("to")}, Subject: q.Get("subject"), Body: q.Get("body"), FocusMode: q.Get("focus"),
		})
	case "propose":
		var revision int64
		if revision, err = strconv.ParseInt(q.Get("revision"), 10, 64); err != nil {
			break
		}
		in := wschat.ProposeMailDraftEditInput{
			AllowedPlugins: []string{chatMockPlugin}, PluginID: chatMockPlugin, WorkspaceID: mockadapter.WorkspaceID,
			SessionKey: q.Get("session"), DraftID: q.Get("draft"), ExpectedRevision: revision, Summary: q.Get("summary"),
		}
		if q.Has("subject") {
			subject := q.Get("subject")
			in.Subject = &subject
		}
		if q.Has("body") {
			body := q.Get("body")
			in.Body = &body
		}
		if q.Has("to") {
			to := q["to"]
			in.To = &to
		}
		answer, err = f.d.extChat.ProposeMailDraftEdit(ctx, in)
	case "cdn-log":
		f.cdn.mu.Lock()
		rows := make([]extMailCDNRequest, 0, len(f.cdn.requests))
		for _, row := range f.cdn.requests {
			rows = append(rows, *row)
		}
		f.cdn.mu.Unlock()
		answer = rows
	case "backfill-unthrottle":
		// Used while the backfill is paused, so no request is reading the runner.
		if err = f.d.extMailBackfill.Close(ctx); err == nil {
			f.d.extMailBackfill = wschat.NewMailBackfillRunner(f.d.extChat, f.d.extMailArchive, wschat.MailBackfillOptions{PageLimit: 1, MinInterval: -1})
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

// extMailInstallMock registers this test binary as the mock mail adapter on
// the daemon's own supervisor.
func extMailInstallMock(t *testing.T, d *Daemon) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	name := "mock-adapter" + filepath.Ext(exe)
	target := filepath.Join(dir, name)
	// A running Windows image cannot be removed through its other link.
	linkErr := errors.New("copy on windows")
	if runtime.GOOS != "windows" {
		linkErr = os.Link(exe, target)
	}
	if linkErr != nil {
		raw, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, raw, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	d.rememberExtChatPlugin(chatMockPlugin, "Mock mail")
	if _, err := d.extSupervisor.Register(wsext.PluginSpec{ID: chatMockPlugin, Dir: dir, Runtime: wsext.RuntimeExec, Command: []string{"./" + name, "-test.run=^TestChatMockAdapterProcess$"}, RunMode: wsext.RunModeOnDemand, TrustConsentValid: true}, true); err != nil {
		t.Fatal(err)
	}
}

func extMailUXRecord(id string, at time.Time, subject, text, html string) wsext.CacheUpsertRecord {
	meta := map[string]any{"subject": subject, "to": []string{"reader@example.invalid"}, "is_unread": false}
	if html != "" {
		meta["body_html"] = html
	}
	return wsext.CacheUpsertRecord{
		Type: "chat.message",
		Key:  map[string]any{"workspace_id": mockadapter.WorkspaceID, "conv_id": "mock-inbox", "ext_msg_id": id},
		Data: map[string]any{"ts_ms": at.UnixMilli(), "text_md": text, "sender_ext_id": mockadapter.UserID, "mail_meta": meta},
	}
}

// startExtMailUXFixture runs the real daemon with its own cache, archive,
// supervisor, event stream and backfill runner. Only the mail provider is the
// deterministic lv4-chat-mail adapter process.
func startExtMailUXFixture(t *testing.T) (base, cookie, control, cdnPort string) {
	t.Helper()
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	// The supervisor hands its own environment to the adapter process.
	t.Setenv("WS_CHAT_MOCK_E2E", "lv4-chat-mail")
	wsdevassets.Revert()

	cdn := &extMailCDN{raster: extMailRaster(t), stop: make(chan struct{})}
	cdnServer := httptest.NewServer(cdn)
	t.Cleanup(func() { close(cdn.stop); cdnServer.Close() })
	cdnURL, err := url.Parse(cdnServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	remote := "http://" + extMailCDNHost + ":" + cdnURL.Port()

	page := startPageFixture(t, withTracker(extChatBrowserTracker{newFakeTracker()}), func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = extensionSettingsBackend(t)
	})
	d := page.d
	if d.extChat == nil || d.extMailArchive == nil || d.extMailBackfill == nil || d.extMailStreamErr != "" {
		t.Fatalf("daemon has no mail runtime: chat=%v archive=%v backfill=%v stream=%q", d.extChat != nil, d.extMailArchive != nil, d.extMailBackfill != nil, d.extMailStreamErr)
	}
	// Offline remote-image dial seam: cdn.example resolves to a synthetic
	// RFC1918 address the SSRF guard admits, then the dial seam rewrites the
	// guard-validated IP:port to the local httptest listener. No DNS or
	// external socket is touched, and no other host resolves at all.
	d.extMailRemoteImageLookupIP = func(_ context.Context, host string) ([]net.IP, error) {
		if host != extMailCDNHost {
			return nil, errors.New("ext mail browser fixture: only cdn.example resolves")
		}
		return []net.IP{net.ParseIP("192.168.0.99")}, nil
	}
	d.extMailRemoteImageDial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp", cdnURL.Host)
	}
	extMailInstallMock(t, d)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	// One mail per page and a long pause between pages keep a started backfill
	// running until the browser pauses it. No request can have seen the first runner.
	if err := d.extMailBackfill.Close(ctx); err != nil {
		t.Fatal(err)
	}
	d.extMailBackfill = wschat.NewMailBackfillRunner(d.extChat, d.extMailArchive, wschat.MailBackfillOptions{PageLimit: 1, MinInterval: time.Hour})
	if err := d.extSupervisor.Call(ctx, chatMockPlugin, wsext.MethodExtPing, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.extSupervisor.SyncStart(ctx, chatMockPlugin); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "seeded mail folders", func() (bool, string) {
		folders, err := d.extChat.MailFolders(context.Background(), chatMockPlugin, mockadapter.WorkspaceID)
		if err != nil {
			return false, err.Error()
		}
		for _, folder := range folders {
			if folder.FolderRole == "inbox" {
				return folder.TotalCount == 7, fmt.Sprintf("inbox total=%d", folder.TotalCount)
			}
		}
		return false, "no inbox"
	})

	// The adapter dates its own mail right after this instant.
	now := time.Date(2027, time.January, 15, 8, 0, 0, 0, time.UTC)
	img := func(path, alt string) string { return `<img src="` + remote + path + `" alt="` + alt + `">` }
	records := []wsext.CacheUpsertRecord{
		extMailUXRecord("ux-hostile", now.Add(-1*time.Minute), "Hostile newsletter", "fallback",
			`<link rel="stylesheet" href="`+remote+`/style.css"><style>@import url(`+remote+`/import.css);</style>`+
				`<h2>Quarterly digest</h2><p onclick="top.__xss=1">Click <a href="javascript:top.__xss=2">here</a> or <a href="https://example.invalid/digest">read it online</a>.</p>`+
				`<script>top.__xss=3;parent.__xss=3</script><svg onload="top.__xss=4"></svg><iframe src="`+remote+`/frame.html"></iframe>`+
				`<img src="x" onerror="top.__xss=5"><div style="background-image:url(`+remote+`/background.png)">Styled block</div>`+
				`<form action="`+remote+`/form"><input name="q"></form>`+
				img("/allowed.png", "Allowed")+img("/plain.png", "Refused")+img("/vector.svg", "Vector")+img("/disguised.png", "Disguised")),
		extMailUXRecord("ux-remote", now.Add(-2*time.Minute), "Launch chart for review", "fallback",
			`<h2>Launch chart</h2><p>The chart below covers the first two sprints.</p>`+img("/chart.png", "Launch chart")+`<p>Please confirm the owners by Friday.</p>`),
		extMailUXRecord("ux-slow", now.Add(-3*time.Minute), "Slow image host", "fallback", `<p>Waiting for one image.</p>`+img("/slow.png", "Slow")),
		extMailUXRecord("ux-long", now.Add(-4*time.Minute), "Migration notes with a deliberately long subject that has to end in an ellipsis instead of running into the date column next to it",
			strings.Repeat("Paragraph of the long migration notes that makes this mail taller than the list.\n\n", 60), ""),
	}
	for n := range 24 {
		records = append(records, extMailUXRecord(fmt.Sprintf("ux-row-%02d", n), now.Add(-time.Duration(n+10)*time.Minute), fmt.Sprintf("Weekly summary %02d", n), fmt.Sprintf("Summary body %02d", n), ""))
	}
	// Inline CID image: commit the blob under the message owner before the
	// record lands, so archive ingest finds the owned streamed reference and
	// carries content_id through to the reader's CID index.
	cidOwner := wsmailarchive.Owner{PluginID: chatMockPlugin, WorkspaceExtID: mockadapter.WorkspaceID, ExtMsgID: "ux-cid"}
	cidBlob, err := d.extMailArchive.PutBlob(ctx, cidOwner, bytes.NewReader(cdn.raster), "image/png", nil, "")
	if err != nil {
		t.Fatalf("seed inline CID blob: %v", err)
	}
	cidRecord := extMailUXRecord("ux-cid", now.Add(-5*time.Minute), "Inline logo", "fallback logo", `<p>With logo.</p><img src="cid:logo@example.com" alt="Inline logo">`)
	cidRecord.Data["attachments"] = []any{map[string]any{
		"ext_ref": "mailarchive:" + cidBlob.SHA256, "sha256": cidBlob.SHA256,
		"filename": "logo.png", "mime": "image/png", "size_bytes": cidBlob.SizeBytes,
		"content_id": "logo@example.com",
	}}
	records = append(records, cidRecord)
	extChatSeed(t, d, chatMockPlugin, records...)

	fixture := &extMailUXFixture{d: d, cdn: cdn}
	controlServer := httptest.NewServer(http.HandlerFunc(fixture.control))
	t.Cleanup(controlServer.Close)
	if cookie, err = d.localhostCookieValue(); err != nil {
		t.Fatal(err)
	}
	return page.base, cookie, controlServer.URL, cdnURL.Port()
}

// TestExtMailUXBrowser covers the Mail v3 client in Chromium against the real
// mail runtime. Every scenario owns its daemon, so each one runs alone too.
// Set WS_EXT_CHAT_CAPTURES to a directory under the system temp directory to
// save PNGs of the client and of the approved mockup, with
// WS_TEST_WAIT_TIMEOUT raised for the extra pages.
func TestExtMailUXBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("live daemon and Chromium")
	}
	scenarios := []string{"layout", "list", "rail", "drafts", "suggestions", "guard", "html", "archive"}
	if os.Getenv("WS_EXT_CHAT_CAPTURES") != "" {
		scenarios = append(scenarios, "captures")
	}
	for _, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			base, cookie, control, cdnPort := startExtMailUXFixture(t)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			out, err := exec.CommandContext(ctx, "node", "testdata/ext-mail-ux.browser.cjs", scenario, base, cookie, control, cdnPort).CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("Chromium Mail %s: %v", scenario, err)
			}
			if !strings.Contains(string(out), "PASS TestExtMailUXBrowser/"+scenario) {
				t.Fatalf("scenario %s did not report completion", scenario)
			}
		})
	}
}
