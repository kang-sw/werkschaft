package wsdashboard

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Offline coverage for the message-bound remote-image proxy. Every request
// goes through the real extMailArchiveRoute mux registered by
// newMailArchiveFixture, and every upstream dial is intercepted by the
// per-Daemon lookup/dial seam after the production guard judged the
// address: the fake dial only ever connects to a local httptest listener,
// so no test here performs real DNS or reaches a real host.

const remoteImagePublicIP = "93.184.216.34"

func remoteImageSamplePNG() []byte {
	b := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	return append(b, make([]byte, 64)...)
}

func remoteImageSampleJPEG() []byte {
	return append([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, make([]byte, 64)...)
}

func remoteImageSampleGIF() []byte {
	return append([]byte("GIF89a\x01\x00\x01\x00"), make([]byte, 64)...)
}

func remoteImageSampleWebP() []byte {
	b := append([]byte("RIFF"), 0, 0, 0, 0)
	b = append(b, []byte("WEBPVP8 ")...)
	return append(b, make([]byte, 64)...)
}

// remoteImageAVIF builds an ftyp box with the given major brand and
// compatible brands, padded after the box.
func remoteImageAVIF(major string, compat ...string) []byte {
	boxEnd := 16 + 4*len(compat)
	b := make([]byte, boxEnd+32)
	binary.BigEndian.PutUint32(b[:4], uint32(boxEnd))
	copy(b[4:], "ftyp")
	copy(b[8:], major)
	for i, brand := range compat {
		copy(b[16+i*4:], brand)
	}
	return b
}

func remoteImageSampleForMIME(mime string) []byte {
	switch mime {
	case "image/jpeg":
		return remoteImageSampleJPEG()
	case "image/gif":
		return remoteImageSampleGIF()
	case "image/webp":
		return remoteImageSampleWebP()
	case "image/avif":
		return remoteImageAVIF("avif", "mif1")
	default:
		return remoteImageSamplePNG()
	}
}

func remoteImagePadded(sample []byte, size int) []byte {
	out := make([]byte, size)
	copy(out, sample)
	return out
}

func remoteImageIPs(texts ...string) []net.IP {
	out := make([]net.IP, 0, len(texts))
	for _, text := range texts {
		ip := net.ParseIP(text)
		if ip == nil {
			panic("bad test IP " + text)
		}
		out = append(out, ip)
	}
	return out
}

// --- upstream test server -------------------------------------------------

type remoteImageUpstreamRequest struct {
	Method     string
	RequestURI string
	Path       string
	Header     http.Header
}

type remoteImageUpstream struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests []remoteImageUpstreamRequest
}

func newRemoteImageUpstream(t *testing.T, tlsServer bool, handler http.HandlerFunc) *remoteImageUpstream {
	t.Helper()
	u := &remoteImageUpstream{}
	recorded := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.requests = append(u.requests, remoteImageUpstreamRequest{
			Method: r.Method, RequestURI: r.RequestURI, Path: r.URL.Path, Header: r.Header.Clone(),
		})
		u.mu.Unlock()
		handler(w, r)
	})
	if tlsServer {
		u.server = httptest.NewTLSServer(recorded)
	} else {
		u.server = httptest.NewServer(recorded)
	}
	t.Cleanup(u.server.Close)
	return u
}

func (u *remoteImageUpstream) hostPort() string {
	parsed, err := url.Parse(u.server.URL)
	if err != nil {
		panic(err)
	}
	return parsed.Host
}

func (u *remoteImageUpstream) snapshot() []remoteImageUpstreamRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]remoteImageUpstreamRequest(nil), u.requests...)
}

func (u *remoteImageUpstream) count() int { return len(u.snapshot()) }

// remoteImageStaticHandler serves body with exactly the given Content-Type
// values; no values means the header is suppressed entirely.
func remoteImageStaticHandler(contentTypes []string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if len(contentTypes) == 0 {
			w.Header()["Content-Type"] = nil
		}
		for _, ct := range contentTypes {
			w.Header().Add("Content-Type", ct)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}
}

// --- per-Daemon dial/lookup injection -------------------------------------

type remoteImageDialRecorder struct {
	mu           sync.Mutex
	upstreamAddr string
	lookupFn     func(ctx context.Context, host string) ([]net.IP, error)
	dialAddrs    []string
	dialNetworks []string
	lookups      []string
}

func (r *remoteImageDialRecorder) install(d *Daemon) {
	d.extMailRemoteImageLookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		r.mu.Lock()
		r.lookups = append(r.lookups, host)
		r.mu.Unlock()
		if r.lookupFn != nil {
			return r.lookupFn(ctx, host)
		}
		return remoteImageIPs(remoteImagePublicIP), nil
	}
	d.extMailRemoteImageDial = func(ctx context.Context, network, address string) (net.Conn, error) {
		r.mu.Lock()
		r.dialAddrs = append(r.dialAddrs, address)
		r.dialNetworks = append(r.dialNetworks, network)
		r.mu.Unlock()
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp", r.upstreamAddr)
	}
}

func (r *remoteImageDialRecorder) dials() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.dialAddrs...)
}

func (r *remoteImageDialRecorder) lookupHosts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lookups...)
}

// --- seeding and requests ---------------------------------------------------

type remoteImageEntry struct {
	ID  string `json:"id"`
	URL string `json:"original_url"`
	Alt string `json:"alt,omitempty"`
}

func seedRemoteImageMessage(t *testing.T, archive *wsmailarchive.Store, msgID string, entries []remoteImageEntry) wsmailarchive.Owner {
	t.Helper()
	raw := "[]"
	if entries != nil {
		data, err := json.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(data)
	}
	return seedRemoteImageMessageRaw(t, archive, msgID, raw)
}

func seedRemoteImageMessageRaw(t *testing.T, archive *wsmailarchive.Store, msgID, rawBlocked string) wsmailarchive.Owner {
	t.Helper()
	owner := wsmailarchive.Owner{PluginID: mailArchiveTestPlugin, WorkspaceExtID: "w", ExtMsgID: msgID}
	err := archive.PutMessage(context.Background(), wsmailarchive.Message{
		PluginID: mailArchiveTestPlugin, WorkspaceExtID: "w", ExtMsgID: msgID,
		FolderExtID: "inbox", FolderRole: "inbox",
		SortKey: 10, SortKeyText: fmt.Sprintf("%020d:%020d", 10, 1),
		SentAt:            "2026-01-01T00:00:00.000000000Z",
		SenderExtID:       "u1",
		SenderName:        "Sender",
		SenderEmail:       "sender@example.invalid",
		Subject:           "remote image subject",
		RecipientsText:    "reader@example.invalid",
		PlainFallback:     "remote image body",
		TextMD:            "remote image body",
		BodyHTMLSanitized: "<p>seed</p>",
		BlockedImagesJSON: rawBlocked,
		SizeBytes:         1,
		ServerState:       wsmailarchive.ServerStateLive,
	})
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func remoteImagePath(owner wsmailarchive.Owner, imageID string) string {
	q := url.Values{
		"plugin_id":        {owner.PluginID},
		"workspace_ext_id": {owner.WorkspaceExtID},
		"ext_msg_id":       {owner.ExtMsgID},
	}
	return "/api/ext/chat/mail/archive/remote-images/" + imageID + "?" + q.Encode()
}

func remoteImageDo(mux http.Handler, method, path string, headers http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, nil)
	r.RemoteAddr = "127.0.0.1:12345"
	for name, values := range headers {
		for _, value := range values {
			r.Header.Add(name, value)
		}
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func remoteImageWantError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	body := mailArchiveWantJSON(t, w, status)
	if body["error"] != code {
		t.Fatalf("error=%v want code %q (body %s)", body, code, w.Body.String())
	}
	return body
}

func assertRemoteImageUpstreamClean(t *testing.T, requests []remoteImageUpstreamRequest) {
	t.Helper()
	for _, req := range requests {
		if req.Method != http.MethodGet {
			t.Fatalf("upstream method=%q want GET", req.Method)
		}
		for _, name := range []string{"Cookie", "Authorization", "Proxy-Authorization", "Referer", "Origin", "Sec-Fetch-Site", "Sec-Fetch-Dest"} {
			if value := req.Header.Get(name); value != "" {
				t.Fatalf("upstream %s leaked %s=%q", req.RequestURI, name, value)
			}
		}
		if got := req.Header.Get("Accept"); got != "image/png, image/jpeg, image/gif, image/webp, image/avif" {
			t.Fatalf("upstream Accept=%q", got)
		}
	}
}

func assertRemoteImageSuccess(t *testing.T, w *httptest.ResponseRecorder, wantMIME string, wantBody []byte) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d want 200 body=%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != wantMIME {
		t.Fatalf("content-type=%q want %q", got, wantMIME)
	}
	if got := w.Header().Get("Content-Length"); got != fmt.Sprint(len(wantBody)) {
		t.Fatalf("content-length=%q want %d", got, len(wantBody))
	}
	if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("cache-control=%q", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("x-content-type-options=%q", got)
	}
	if got := w.Header().Get("Content-Security-Policy"); got != "default-src 'none'; sandbox" {
		t.Fatalf("content-security-policy=%q", got)
	}
	if !bytes.Equal(w.Body.Bytes(), wantBody) {
		t.Fatalf("body mismatch len=%d want %d", w.Body.Len(), len(wantBody))
	}
}

// --- proxy happy paths, ownership, caller-URL refusal -----------------------

func TestExtMailRemoteImageProxySuccessAndOwnership(t *testing.T) {
	pngBody := remoteImageSamplePNG()
	jpegBody := remoteImageSampleJPEG()
	gifBody := remoteImageSampleGIF()
	upstream := newRemoteImageUpstream(t, false, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.png":
			remoteImageStaticHandler([]string{"image/png"}, pngBody)(w, r)
		case "/b.png":
			remoteImageStaticHandler([]string{"image/jpeg"}, jpegBody)(w, r)
		default:
			http.NotFound(w, r)
		}
	})
	fx := newMailArchiveFixture(t)
	rec := &remoteImageDialRecorder{upstreamAddr: upstream.hostPort()}
	rec.install(fx.d)
	// Stored order is reversed: lookup must be by image_id, not position.
	owner := seedRemoteImageMessage(t, fx.archive, "m-own", []remoteImageEntry{
		{ID: "img-2", URL: "http://images.example/b.png"},
		{ID: "img-1", URL: "http://images.example/a.png"},
	})

	// Caller-supplied URL parameters must never substitute the stored URL.
	w := remoteImageDo(fx.mux, http.MethodGet,
		remoteImagePath(owner, "img-1")+"&url=http://evil.example/steal.png&original_url=http://evil.example/x.png&src=http://evil.example/y.png", nil)
	assertRemoteImageSuccess(t, w, "image/png", pngBody)
	if got := rec.dials(); !slices.Equal(got, []string{remoteImagePublicIP + ":80"}) {
		t.Fatalf("dials=%v", got)
	}
	if got := rec.lookupHosts(); !slices.Equal(got, []string{"images.example"}) {
		t.Fatalf("lookups=%v", got)
	}
	requests := upstream.snapshot()
	if len(requests) != 1 || requests[0].Path != "/a.png" {
		t.Fatalf("upstream requests=%+v", requests)
	}
	assertRemoteImageUpstreamClean(t, requests)

	w = remoteImageDo(fx.mux, http.MethodGet, remoteImagePath(owner, "img-2"), nil)
	assertRemoteImageSuccess(t, w, "image/jpeg", jpegBody)

	// Duplicate stored IDs resolve to the first matching entry.
	dupOwner := seedRemoteImageMessage(t, fx.archive, "m-dup", []remoteImageEntry{
		{ID: "img-1", URL: "http://images.example/b.png"},
		{ID: "img-1", URL: "http://images.example/a.png"},
	})
	w = remoteImageDo(fx.mux, http.MethodGet, remoteImagePath(dupOwner, "img-1"), nil)
	assertRemoteImageSuccess(t, w, "image/jpeg", jpegBody)

	// Owner IDs are opaque byte-exact identities: surrounding spaces and
	// separators are part of the ID; the trimmed spelling is a stranger.
	opaqueOwner := seedRemoteImageMessage(t, fx.archive, " m/1 ? ", []remoteImageEntry{
		{ID: "img-1", URL: "http://images.example/a.png"},
	})
	w = remoteImageDo(fx.mux, http.MethodGet, remoteImagePath(opaqueOwner, "img-1"), nil)
	assertRemoteImageSuccess(t, w, "image/png", pngBody)
	trimmed := opaqueOwner
	trimmed.ExtMsgID = strings.TrimSpace(trimmed.ExtMsgID)
	remoteImageWantError(t, remoteImageDo(fx.mux, http.MethodGet, remoteImagePath(trimmed, "img-1"), nil),
		http.StatusNotFound, "not_found")

	// The dial seam is per-Daemon: a second daemon dials only its own
	// upstream and never touches the first daemon's recorder or upstream.
	otherUpstream := newRemoteImageUpstream(t, false, remoteImageStaticHandler([]string{"image/gif"}, gifBody))
	fx2 := newMailArchiveFixture(t)
	rec2 := &remoteImageDialRecorder{upstreamAddr: otherUpstream.hostPort()}
	rec2.install(fx2.d)
	otherOwner := seedRemoteImageMessage(t, fx2.archive, "m-own", []remoteImageEntry{
		{ID: "img-1", URL: "http://images.example/a.gif"},
	})
	dialsBefore := len(rec.dials())
	requestsBefore := upstream.count()
	w = remoteImageDo(fx2.mux, http.MethodGet, remoteImagePath(otherOwner, "img-1"), nil)
	assertRemoteImageSuccess(t, w, "image/gif", gifBody)
	if len(rec.dials()) != dialsBefore || upstream.count() != requestsBefore {
		t.Fatalf("second daemon leaked into first: dials=%v upstream=%d", rec.dials(), upstream.count())
	}
	if got := rec2.dials(); !slices.Equal(got, []string{remoteImagePublicIP + ":80"}) {
		t.Fatalf("second daemon dials=%v", got)
	}
}

// --- route gates, admission headers, parameter validation -------------------

func TestExtMailRemoteImageGatesAndParamValidation(t *testing.T) {
	pngBody := remoteImageSamplePNG()
	upstream := newRemoteImageUpstream(t, false, remoteImageStaticHandler([]string{"image/png"}, pngBody))
	fx := newMailArchiveFixture(t)
	rec := &remoteImageDialRecorder{upstreamAddr: upstream.hostPort()}
	rec.install(fx.d)
	owner := seedRemoteImageMessage(t, fx.archive, "m1", []remoteImageEntry{
		{ID: "img-1", URL: "http://images.example/a.png"},
		{ID: "img-3", URL: "   "},
	})
	validPath := remoteImagePath(owner, "img-1")

	assertNothingFetched := func() {
		t.Helper()
		if got := rec.dials(); len(got) != 0 {
			t.Fatalf("denied requests reached dial: %v", got)
		}
		if got := rec.lookupHosts(); len(got) != 0 {
			t.Fatalf("denied requests reached lookup: %v", got)
		}
		if got := upstream.count(); got != 0 {
			t.Fatalf("denied requests reached upstream: %d", got)
		}
	}

	// Method allowlist (route map serves GET only).
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead} {
		w := remoteImageDo(fx.mux, method, validPath, nil)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: %d want 405", method, w.Code)
		}
		if got := w.Header().Get("Allow"); got != "GET" {
			t.Fatalf("%s Allow=%q", method, got)
		}
		if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
			t.Fatalf("%s cache-control=%q", method, got)
		}
	}

	// Non-loopback peer and foreign Host both fail localViewer: the route
	// answers as if it did not exist.
	for _, mutate := range []struct {
		name  string
		apply func(*http.Request)
	}{
		{"non-loopback peer", func(r *http.Request) { r.RemoteAddr = "192.168.1.5:1234" }},
		{"foreign host", func(r *http.Request) { r.Host = "example.com" }},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+validPath, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		mutate.apply(r)
		w := httptest.NewRecorder()
		fx.mux.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: %d %v", mutate.name, w.Code, w.Header())
		}
	}
	assertNothingFetched()

	// Fetch-metadata / Origin admission runs before any owner lookup.
	for _, headers := range []http.Header{
		{"Sec-Fetch-Site": {"cross-site"}},
		{"Sec-Fetch-Site": {"same-site"}},
		{"Sec-Fetch-Site": {"none"}},
		{"Sec-Fetch-Dest": {"image"}},
		{"Sec-Fetch-Dest": {"document"}},
		{"Origin": {"http://evil.example"}},
		{"Origin": {"null"}},
		{"Origin": {"http://127.0.0.1:9999"}},
	} {
		remoteImageWantError(t, remoteImageDo(fx.mux, http.MethodGet, validPath, headers),
			http.StatusForbidden, "forbidden")
	}
	assertNothingFetched()

	// Malformed owner/image parameters are 400 invalid_params.
	query := "plugin_id=" + mailArchiveTestPlugin + "&workspace_ext_id=w&ext_msg_id=m1"
	badPaths := []string{
		"/api/ext/chat/mail/archive/remote-images/img-1",
		"/api/ext/chat/mail/archive/remote-images/img-1?workspace_ext_id=w&ext_msg_id=m1",
		"/api/ext/chat/mail/archive/remote-images/img-1?plugin_id=" + mailArchiveTestPlugin + "&ext_msg_id=m1",
		"/api/ext/chat/mail/archive/remote-images/img-1?plugin_id=" + mailArchiveTestPlugin + "&workspace_ext_id=w",
		"/api/ext/chat/mail/archive/remote-images/img-1?plugin_id=%20%20&workspace_ext_id=w&ext_msg_id=m1",
		"/api/ext/chat/mail/archive/remote-images/img-1?plugin_id=" + mailArchiveTestPlugin + "&workspace_ext_id=%20&ext_msg_id=m1",
		"/api/ext/chat/mail/archive/remote-images/img-1?" + query + "&draft_id=d1",
		"/api/ext/chat/mail/archive/remote-images/img-1?plugin_id=" + mailArchiveTestPlugin + "&workspace_ext_id=w&draft_id=d1",
	}
	for _, id := range []string{"img-0", "img-00", "img-01", "img-", "img", "IMG-1", "img--1", "img-+1", "img-1x", "img-1.5", "img-99999999999999999999999999"} {
		badPaths = append(badPaths, "/api/ext/chat/mail/archive/remote-images/"+id+"?"+query)
	}
	for _, path := range badPaths {
		remoteImageWantError(t, remoteImageDo(fx.mux, http.MethodGet, path, nil),
			http.StatusBadRequest, "invalid_params")
	}
	assertNothingFetched()

	// Missing message, cross-owner scope, unknown image, blank stored URL
	// and malformed stored lists are indistinguishable 404s.
	otherMsg := seedRemoteImageMessage(t, fx.archive, "m2", []remoteImageEntry{
		{ID: "img-9", URL: "http://images.example/a.png"},
	})
	badShape := seedRemoteImageMessageRaw(t, fx.archive, "m-bad-shape", `{"id":"img-1","original_url":"http://images.example/a.png"}`)
	badTypes := seedRemoteImageMessageRaw(t, fx.archive, "m-bad-types", `[{"id":123,"original_url":"http://images.example/a.png"}]`)
	crossPlugin := owner
	crossPlugin.PluginID = "other-plugin"
	crossWorkspace := owner
	crossWorkspace.WorkspaceExtID = "other-workspace"
	missing := owner
	missing.ExtMsgID = "nope"
	notFoundCases := []struct {
		owner wsmailarchive.Owner
		id    string
	}{
		{missing, "img-1"},
		{crossPlugin, "img-1"},
		{crossWorkspace, "img-1"},
		{otherMsg, "img-1"},
		{owner, "img-999"},
		{owner, "img-3"},
		{badShape, "img-1"},
		{badTypes, "img-1"},
	}
	var firstBody string
	for i, tc := range notFoundCases {
		w := remoteImageDo(fx.mux, http.MethodGet, remoteImagePath(tc.owner, tc.id), nil)
		body := remoteImageWantError(t, w, http.StatusNotFound, "not_found")
		if body["message"] != "remote image not found" {
			t.Fatalf("case %d message=%v", i, body)
		}
		if i == 0 {
			firstBody = w.Body.String()
		} else if w.Body.String() != firstBody {
			t.Fatalf("case %d body %q differs from %q", i, w.Body.String(), firstBody)
		}
	}
	// A trailing path segment does not match the route at all.
	extraPath := strings.Replace(validPath, "/remote-images/img-1?", "/remote-images/img-1/extra?", 1)
	if w := remoteImageDo(fx.mux, http.MethodGet, extraPath, nil); w.Code != http.StatusNotFound {
		t.Fatalf("extra segment: %d want 404", w.Code)
	}
	assertNothingFetched()

	// Unavailable archive: safe 503 diagnostic, method gate still first.
	broken := &Daemon{log: io.Discard, extMailArchiveErr: "corrupt fixture"}
	brokenMux := http.NewServeMux()
	broken.registerExtChatRoutes(brokenMux)
	remoteImageWantError(t, remoteImageDo(brokenMux, http.MethodGet, validPath, nil),
		http.StatusServiceUnavailable, "unavailable")
	if w := remoteImageDo(brokenMux, http.MethodPost, validPath, nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST on unavailable archive: %d want 405", w.Code)
	}

	// Admitted variants fetch normally (sanity that gates are not deny-all).
	admitted := []http.Header{
		nil,
		{"Sec-Fetch-Site": {"same-origin"}, "Sec-Fetch-Dest": {"empty"}, "Origin": {"http://127.0.0.1"}},
		{"Origin": {""}},
	}
	for i, headers := range admitted {
		w := remoteImageDo(fx.mux, http.MethodGet, validPath, headers)
		assertRemoteImageSuccess(t, w, "image/png", pngBody)
		_ = i
	}
	if got := upstream.count(); got != len(admitted) {
		t.Fatalf("upstream count=%d want %d", got, len(admitted))
	}
}

// --- stored-URL policy: schemes, userinfo, ports, dial guard ----------------

func TestExtMailRemoteImageURLPolicy(t *testing.T) {
	pngBody := remoteImageSamplePNG()
	plain := newRemoteImageUpstream(t, false, remoteImageStaticHandler([]string{"image/png"}, pngBody))
	// The production client verifies against system roots, so a local TLS
	// test server can never complete a successful https fetch offline; the
	// https cases pin the attempt instead (dial to :443, no HTTP handler).
	tlsUpstream := newRemoteImageUpstream(t, true, remoteImageStaticHandler([]string{"image/png"}, pngBody))
	fx := newMailArchiveFixture(t)

	var seqCalls atomic.Int32
	rebindLookup := func(_ context.Context, _ string) ([]net.IP, error) {
		if seqCalls.Add(1) == 1 {
			return remoteImageIPs(remoteImagePublicIP), nil
		}
		return remoteImageIPs("127.0.0.1"), nil
	}
	byIP := func(ips ...string) func(context.Context, string) ([]net.IP, error) {
		return func(context.Context, string) ([]net.IP, error) { return remoteImageIPs(ips...), nil }
	}

	cases := []struct {
		name       string
		stored     string
		tlsUp      bool
		lookupFn   func(context.Context, string) ([]net.IP, error)
		wantStatus int
		wantDials  []string
		wantLookup []string
	}{
		{"http public", "http://images.example/a.png", false, nil, 200, []string{remoteImagePublicIP + ":80"}, []string{"images.example"}},
		{"http private hostname", "http://lan.example/a.png", false, byIP("192.168.44.9"), 200, []string{"192.168.44.9:80"}, []string{"lan.example"}},
		{"http numeric private", "http://10.1.2.3/a.png", false, nil, 200, []string{"10.1.2.3:80"}, nil},
		{"https attempts tls", "https://images.example/a.png", true, nil, 502, []string{remoteImagePublicIP + ":443"}, []string{"images.example"}},
		{"protocol-relative is https", "//images.example/a.png", true, nil, 502, []string{remoteImagePublicIP + ":443"}, []string{"images.example"}},
		{"ftp scheme", "ftp://images.example/a.png", false, nil, 502, nil, nil},
		{"file scheme", "file:///etc/passwd", false, nil, 502, nil, nil},
		{"javascript scheme", "javascript:alert(1)", false, nil, 502, nil, nil},
		{"data scheme", "data:image/png;base64,AAAA", false, nil, 502, nil, nil},
		{"opaque http", "http:images.example/a.png", false, nil, 502, nil, nil},
		{"userinfo http", "http://user:pass@images.example/a.png", false, nil, 502, nil, nil},
		{"userinfo https", "https://user@images.example/a.png", false, nil, 502, nil, nil},
		{"port zero", "http://images.example:0/a.png", false, nil, 502, nil, nil},
		{"port too large", "http://images.example:99999/a.png", false, nil, 502, nil, nil},
		{"space in path", "http://images.example/a b.png", false, nil, 502, nil, nil},
		{"tab in path", "http://images.example/a\tb.png", false, nil, 502, nil, nil},
		{"mapped public numeric", "http://[::ffff:93.184.216.34]/a.png", false, nil, 200, []string{remoteImagePublicIP + ":80"}, nil},
		{"mapped loopback numeric", "http://[::ffff:127.0.0.1]/a.png", false, nil, 502, nil, nil},
		{"numeric loopback", "http://127.0.0.1/a.png", false, nil, 502, nil, nil},
		{"numeric metadata", "http://169.254.169.254/latest/meta-data", false, nil, 502, nil, nil},
		{"hostname loopback", "http://rebind.example/a.png", false, byIP("127.0.0.1"), 502, nil, []string{"rebind.example"}},
		{"hostname metadata", "http://metadata.example/a.png", false, byIP("169.254.169.254"), 502, nil, []string{"metadata.example"}},
		{"hostname unspecified", "http://zero.example/a.png", false, byIP("0.0.0.0"), 502, nil, []string{"zero.example"}},
		{"mixed candidates skip refused", "http://mixed.example/a.png", false, byIP("127.0.0.1", remoteImagePublicIP), 200, []string{remoteImagePublicIP + ":80"}, []string{"mixed.example"}},
		{"mapped loopback via lookup", "http://mapped.example/a.png", false, byIP("::ffff:127.0.0.1"), 502, nil, []string{"mapped.example"}},
		{"rebinding resolves once", "http://images.example/a.png", false, rebindLookup, 200, []string{remoteImagePublicIP + ":80"}, []string{"images.example"}},
		{"fragment dropped", "http://images.example/a.png#frag", false, nil, 200, []string{remoteImagePublicIP + ":80"}, []string{"images.example"}},
		{"padded stored url", "  http://images.example/a.png  ", false, nil, 200, []string{remoteImagePublicIP + ":80"}, []string{"images.example"}},
		{"uppercase scheme and host", "HTTP://IMAGES.EXAMPLE/a.png", false, nil, 200, []string{remoteImagePublicIP + ":80"}, []string{"IMAGES.EXAMPLE"}},
	}
	for i, tc := range cases {
		up := plain
		if tc.tlsUp {
			up = tlsUpstream
		}
		rec := &remoteImageDialRecorder{upstreamAddr: up.hostPort(), lookupFn: tc.lookupFn}
		rec.install(fx.d)
		before := up.count()
		owner := seedRemoteImageMessage(t, fx.archive, fmt.Sprintf("url-%d", i), []remoteImageEntry{{ID: "img-1", URL: tc.stored}})
		w := remoteImageDo(fx.mux, http.MethodGet, remoteImagePath(owner, "img-1"), nil)
		if w.Code != tc.wantStatus {
			t.Fatalf("%s: status=%d want %d body=%s", tc.name, w.Code, tc.wantStatus, w.Body.String())
		}
		if tc.wantStatus == http.StatusOK {
			assertRemoteImageSuccess(t, w, "image/png", pngBody)
		} else {
			remoteImageWantError(t, w, http.StatusBadGateway, "bad_gateway")
		}
		if got := rec.dials(); !slices.Equal(got, tc.wantDials) {
			t.Fatalf("%s: dials=%v want %v", tc.name, got, tc.wantDials)
		}
		if got := rec.lookupHosts(); !slices.Equal(got, tc.wantLookup) {
			t.Fatalf("%s: lookups=%v want %v", tc.name, got, tc.wantLookup)
		}
		wantUpstream := before
		if tc.wantStatus == http.StatusOK {
			wantUpstream++
		}
		if got := up.count(); got != wantUpstream {
			t.Fatalf("%s: upstream count=%d want %d", tc.name, got, wantUpstream)
		}
	}
	if seqCalls.Load() != 1 {
		t.Fatalf("rebinding lookup calls=%d want exactly 1", seqCalls.Load())
	}
}

func TestExtMailRemoteImageURLParsing(t *testing.T) {
	valid := []struct{ in, want string }{
		{"//example.com/a.png", "https://example.com/a.png"},
		{"//example.com", "https://example.com"},
		{"HTTP://Example.COM/Path", "http://Example.COM/Path"},
		{"https://example.com/a.png#frag", "https://example.com/a.png"},
		{"  http://example.com/a.png  ", "http://example.com/a.png"},
		{`https:\\example.com\a.png`, "https://example.com/a.png"},
		{"http://example.com:8080/a.png?x=1", "http://example.com:8080/a.png?x=1"},
		{"http://[::ffff:93.184.216.34]/a.png", "http://[::ffff:93.184.216.34]/a.png"},
	}
	for _, tc := range valid {
		u, err := parseExtMailRemoteImageURL(tc.in)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.in, err)
		}
		if u.String() != tc.want {
			t.Fatalf("parse %q = %q want %q", tc.in, u.String(), tc.want)
		}
	}
	invalid := []string{
		"", "   ", "ftp://example.com/a.png", "file:///etc/passwd",
		"javascript:alert(1)", "data:image/png;base64,AAAA", "//", "http://",
		"http:example.com/a.png", "https://user@example.com/a.png",
		"https://user:pass@example.com/a.png", "http://example.com:0/a.png",
		"http://example.com:99999/a.png", "http://example.com:bad/a.png",
		"http://exa mple.com/a.png", "http://example.com/a b.png",
		"http://example.com/\x7f", "//user@example.com/a.png",
		"http://%65xample.com/a.png",
	}
	for _, in := range invalid {
		if _, err := parseExtMailRemoteImageURL(in); err == nil {
			t.Fatalf("parse %q unexpectedly valid", in)
		}
	}
	if validExtMailRemoteImageURL(nil) {
		t.Fatal("nil URL reported valid")
	}
}

// --- redirects ----------------------------------------------------------------

func TestExtMailRemoteImageRedirects(t *testing.T) {
	pngBody := remoteImageSamplePNG()
	upstream := newRemoteImageUpstream(t, false, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/final":
			remoteImageStaticHandler([]string{"image/png"}, pngBody)(w, r)
		case "/chain":
			var left int
			_, _ = fmt.Sscan(r.URL.Query().Get("left"), &left)
			w.Header().Set("Location", fmt.Sprintf("/chain?left=%d", left-1))
			if left <= 1 {
				w.Header().Set("Location", "/final")
			}
			w.WriteHeader(http.StatusFound)
		case "/status":
			var code int
			_, _ = fmt.Sscan(r.URL.Query().Get("code"), &code)
			if code == 0 {
				code = http.StatusFound
			}
			if loc := r.URL.Query().Get("to"); loc != "" {
				w.Header().Set("Location", loc)
			}
			w.WriteHeader(code)
		case "/noloc":
			w.WriteHeader(http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	})
	fx := newMailArchiveFixture(t)
	sensitive := http.Header{
		"Cookie":        {"session=secret"},
		"Authorization": {"Bearer secret"},
		"Referer":       {"https://referrer.example/"},
		"Origin":        {"http://127.0.0.1"},
	}
	msgSeq := 0
	run := func(start string, lookupFn func(context.Context, string) ([]net.IP, error)) (*httptest.ResponseRecorder, *remoteImageDialRecorder, []remoteImageUpstreamRequest) {
		rec := &remoteImageDialRecorder{upstreamAddr: upstream.hostPort(), lookupFn: lookupFn}
		rec.install(fx.d)
		before := upstream.snapshot()
		msgSeq++
		owner := seedRemoteImageMessage(t, fx.archive, fmt.Sprintf("redir-%d", msgSeq), []remoteImageEntry{{ID: "img-1", URL: start}})
		w := remoteImageDo(fx.mux, http.MethodGet, remoteImagePath(owner, "img-1"), sensitive)
		return w, rec, upstream.snapshot()[len(before):]
	}
	pathsOf := func(requests []remoteImageUpstreamRequest) []string {
		paths := make([]string, 0, len(requests))
		for _, req := range requests {
			paths = append(paths, req.Path)
		}
		return paths
	}
	assertCase := func(name string, w *httptest.ResponseRecorder, rec *remoteImageDialRecorder, requests []remoteImageUpstreamRequest,
		wantStatus int, wantPaths, wantDials, wantLookups []string) {
		t.Helper()
		if w.Code != wantStatus {
			t.Fatalf("%s: status=%d want %d body=%s", name, w.Code, wantStatus, w.Body.String())
		}
		if wantStatus == http.StatusOK {
			assertRemoteImageSuccess(t, w, "image/png", pngBody)
		} else {
			remoteImageWantError(t, w, http.StatusBadGateway, "bad_gateway")
		}
		if got := pathsOf(requests); !slices.Equal(got, wantPaths) {
			t.Fatalf("%s: upstream paths=%v want %v", name, got, wantPaths)
		}
		if got := rec.dials(); !slices.Equal(got, wantDials) {
			t.Fatalf("%s: dials=%v want %v", name, got, wantDials)
		}
		if got := rec.lookupHosts(); !slices.Equal(got, wantLookups) {
			t.Fatalf("%s: lookups=%v want %v", name, got, wantLookups)
		}
		assertRemoteImageUpstreamClean(t, requests)
	}
	statusURL := func(code int, loc string) string {
		return fmt.Sprintf("http://images.example/status?code=%d&to=%s", code, url.QueryEscape(loc))
	}

	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprintf("status-%d", code), func(t *testing.T) {
			w, rec, requests := run(statusURL(code, "/final"), nil)
			assertCase(fmt.Sprint(code), w, rec, requests, http.StatusOK,
				[]string{"/status", "/final"},
				[]string{remoteImagePublicIP + ":80", remoteImagePublicIP + ":80"},
				[]string{"images.example", "images.example"})
		})
	}

	// Exactly five redirects succeed; the sixth is refused and /final is
	// never requested.
	w, rec, requests := run("http://images.example/chain?left=5", nil)
	assertCase("five hops", w, rec, requests, http.StatusOK,
		[]string{"/chain", "/chain", "/chain", "/chain", "/chain", "/final"},
		slices.Repeat([]string{remoteImagePublicIP + ":80"}, 6),
		slices.Repeat([]string{"images.example"}, 6))
	w, rec, requests = run("http://images.example/chain?left=6", nil)
	assertCase("six hops", w, rec, requests, http.StatusBadGateway,
		slices.Repeat([]string{"/chain"}, 6),
		slices.Repeat([]string{remoteImagePublicIP + ":80"}, 6),
		slices.Repeat([]string{"images.example"}, 6))

	// Invalid or non-http(s) redirect targets never reach a second dial.
	for _, loc := range []string{
		"ftp://images.example/final",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"data:image/png;base64,AAAA",
		"http://user:pass@images.example/final",
		"http://images.example:99999/final",
		"http://127.0.0.1/final",
	} {
		w, rec, requests = run(statusURL(302, loc), nil)
		assertCase("redirect to "+loc, w, rec, requests, http.StatusBadGateway,
			[]string{"/status"},
			[]string{remoteImagePublicIP + ":80"},
			[]string{"images.example"})
	}

	// Redirect hops re-resolve and re-run the dial guard.
	byHost := map[string]string{"images.example": remoteImagePublicIP, "metadata.example": "169.254.169.254"}
	hostLookup := func(_ context.Context, host string) ([]net.IP, error) {
		if ip, ok := byHost[host]; ok {
			return remoteImageIPs(ip), nil
		}
		return remoteImageIPs(remoteImagePublicIP), nil
	}
	w, rec, requests = run(statusURL(302, "http://metadata.example/final"), hostLookup)
	assertCase("redirect to metadata host", w, rec, requests, http.StatusBadGateway,
		[]string{"/status"},
		[]string{remoteImagePublicIP + ":80"},
		[]string{"images.example", "metadata.example"})

	var rebindCalls atomic.Int32
	rebindLookup := func(_ context.Context, _ string) ([]net.IP, error) {
		if rebindCalls.Add(1) == 1 {
			return remoteImageIPs(remoteImagePublicIP), nil
		}
		return remoteImageIPs("127.0.0.1"), nil
	}
	w, rec, requests = run(statusURL(302, "/final"), rebindLookup)
	assertCase("redirect rebinding", w, rec, requests, http.StatusBadGateway,
		[]string{"/status"},
		[]string{remoteImagePublicIP + ":80"},
		[]string{"images.example", "images.example"})

	// Protocol-relative redirect inherits http; missing Location ends at 502.
	w, rec, requests = run(statusURL(302, "//images.example/final"), nil)
	assertCase("protocol-relative redirect", w, rec, requests, http.StatusOK,
		[]string{"/status", "/final"},
		[]string{remoteImagePublicIP + ":80", remoteImagePublicIP + ":80"},
		[]string{"images.example", "images.example"})
	w, rec, requests = run("http://images.example/noloc", nil)
	assertCase("missing location", w, rec, requests, http.StatusBadGateway,
		[]string{"/noloc"},
		[]string{remoteImagePublicIP + ":80"},
		[]string{"images.example"})
	w, rec, requests = run(statusURL(302, "https://images.example/final"), nil)
	assertCase("redirect to https", w, rec, requests, http.StatusBadGateway,
		[]string{"/status"},
		[]string{remoteImagePublicIP + ":80", remoteImagePublicIP + ":443"},
		[]string{"images.example", "images.example"})
}

// --- MIME validation ----------------------------------------------------------

func TestExtMailRemoteImageMIMEValidation(t *testing.T) {
	fx := newMailArchiveFixture(t)
	svgBody := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>`)
	htmlBody := []byte("<!DOCTYPE html><html><body>not an image</body></html>")
	cases := []struct {
		name         string
		contentTypes []string
		body         []byte
		wantStatus   int
		wantMIME     string
	}{
		{"png", []string{"image/png"}, remoteImageSamplePNG(), 200, "image/png"},
		{"jpeg", []string{"image/jpeg"}, remoteImageSampleJPEG(), 200, "image/jpeg"},
		{"gif", []string{"image/gif"}, remoteImageSampleGIF(), 200, "image/gif"},
		{"webp", []string{"image/webp"}, remoteImageSampleWebP(), 200, "image/webp"},
		{"avif major", []string{"image/avif"}, remoteImageAVIF("avif", "mif1"), 200, "image/avif"},
		{"avif compat brand", []string{"image/avif"}, remoteImageAVIF("isom", "avif", "mp41"), 200, "image/avif"},
		{"png with parameters", []string{"image/png; charset=binary"}, remoteImageSamplePNG(), 200, "image/png"},
		{"jpeg uppercase", []string{"IMAGE/JPEG"}, remoteImageSampleJPEG(), 200, "image/jpeg"},
		// Spoofed or non-raster payloads.
		{"png declared jpeg body", []string{"image/png"}, remoteImageSampleJPEG(), 502, ""},
		{"jpeg declared png body", []string{"image/jpeg"}, remoteImageSamplePNG(), 502, ""},
		{"webp declared gif body", []string{"image/webp"}, remoteImageSampleGIF(), 502, ""},
		{"gif declared webp body", []string{"image/gif"}, remoteImageSampleWebP(), 502, ""},
		{"avif declared png body", []string{"image/avif"}, remoteImageSamplePNG(), 502, ""},
		{"png declared avif body", []string{"image/png"}, remoteImageAVIF("avif", "mif1"), 502, ""},
		{"avif sequence only", []string{"image/avif"}, remoteImageAVIF("avis", "mp41"), 502, ""},
		{"svg declared and body", []string{"image/svg+xml"}, svgBody, 502, ""},
		{"html declared and body", []string{"text/html"}, htmlBody, 502, ""},
		{"png declared html body", []string{"image/png"}, htmlBody, 502, ""},
		{"octet-stream declared png body", []string{"application/octet-stream"}, remoteImageSamplePNG(), 502, ""},
		{"empty body", []string{"image/png"}, nil, 502, ""},
		{"truncated jpeg", []string{"image/jpeg"}, []byte{0xff, 0xd8}, 502, ""},
		{"missing content-type", nil, remoteImageSamplePNG(), 502, ""},
		{"duplicate content-type", []string{"image/png", "image/png"}, remoteImageSamplePNG(), 502, ""},
	}
	for i, tc := range cases {
		upstream := newRemoteImageUpstream(t, false, remoteImageStaticHandler(tc.contentTypes, tc.body))
		rec := &remoteImageDialRecorder{upstreamAddr: upstream.hostPort()}
		rec.install(fx.d)
		owner := seedRemoteImageMessage(t, fx.archive, fmt.Sprintf("mime-%d", i), []remoteImageEntry{
			{ID: "img-1", URL: "http://images.example/img"},
		})
		w := remoteImageDo(fx.mux, http.MethodGet, remoteImagePath(owner, "img-1"), nil)
		if w.Code != tc.wantStatus {
			t.Fatalf("%s: status=%d want %d body=%s", tc.name, w.Code, tc.wantStatus, w.Body.String())
		}
		if tc.wantStatus == http.StatusOK {
			assertRemoteImageSuccess(t, w, tc.wantMIME, tc.body)
		} else {
			remoteImageWantError(t, w, http.StatusBadGateway, "bad_gateway")
		}
	}
}

func TestExtMailRemoteImageSniffAndIDUnits(t *testing.T) {
	if extMailRemoteImageMaxBytes != 5<<20 || extMailRemoteImageMaxRedirects != 5 || extMailRemoteImageTimeout != 20*time.Second {
		t.Fatalf("proxy bounds changed: bytes=%d redirects=%d timeout=%v",
			extMailRemoteImageMaxBytes, extMailRemoteImageMaxRedirects, extMailRemoteImageTimeout)
	}
	avifWithSize := func(size uint32) []byte {
		b := remoteImageAVIF("avif", "mif1")
		binary.BigEndian.PutUint32(b[:4], size)
		return b
	}
	avifLarge := func(large uint64) []byte {
		b := make([]byte, 64)
		binary.BigEndian.PutUint32(b[:4], 1)
		copy(b[4:], "ftyp")
		binary.BigEndian.PutUint64(b[8:], large)
		copy(b[16:], "avif")
		copy(b[24:], "mif1")
		return b
	}
	// A size==1 large box that fits: re-stamp the box length to 32.
	avifLargeValid := avifLarge(32)
	sniffCases := []struct {
		name string
		body []byte
		want string
	}{
		{"png", remoteImageSamplePNG(), "image/png"},
		{"jpeg", remoteImageSampleJPEG(), "image/jpeg"},
		{"gif", remoteImageSampleGIF(), "image/gif"},
		{"webp", remoteImageSampleWebP(), "image/webp"},
		{"avif major", remoteImageAVIF("avif", "mif1"), "image/avif"},
		{"avif compat", remoteImageAVIF("isom", "avif"), "image/avif"},
		{"avif large box", avifLargeValid, "image/avif"},
		{"avif avis only", remoteImageAVIF("avis", "mp41"), ""},
		{"avif truncated", remoteImageAVIF("avif", "mif1")[:12], ""},
		{"avif size beyond body", avifWithSize(9999), ""},
		{"avif size below header", avifWithSize(4), ""},
		{"avif unaligned box", avifWithSize(26), ""},
		{"avif large beyond body", avifLarge(9999), ""},
		{"avif large below minimum", avifLarge(16), ""},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), ""},
		{"html", []byte("<html></html>"), ""},
		{"empty", nil, ""},
		{"text", []byte("hello"), ""},
	}
	for _, tc := range sniffCases {
		if got := sniffExtMailRemoteImageMIME(tc.body); got != tc.want {
			t.Fatalf("sniff %s: %q want %q", tc.name, got, tc.want)
		}
	}

	for _, id := range []string{"img-1", "img-9", "img-10", "img-1234567890123456789"} {
		if !validExtMailRemoteImageID(id) {
			t.Fatalf("validExtMailRemoteImageID(%q)=false", id)
		}
	}
	for _, id := range []string{"", "img-", "img-0", "img-00", "img-01", "img--1", "img-+1", "img- 1", " img-1", "img-1 ", "IMG-1", "img-1x", "ximg-1", "img-99999999999999999999999999"} {
		if validExtMailRemoteImageID(id) {
			t.Fatalf("validExtMailRemoteImageID(%q)=true", id)
		}
	}
}

// --- size cap -------------------------------------------------------------------

func TestExtMailRemoteImageSizeCap(t *testing.T) {
	exact := remoteImagePadded(remoteImageSamplePNG(), extMailRemoteImageMaxBytes)
	over := remoteImagePadded(remoteImageSamplePNG(), extMailRemoteImageMaxBytes+1)
	cases := []struct {
		name       string
		body       []byte
		chunked    bool
		wantStatus int
	}{
		{"exact declared", exact, false, 200},
		{"exact chunked", exact, true, 200},
		{"over declared", over, false, 502},
		{"over chunked", over, true, 502},
	}
	fx := newMailArchiveFixture(t)
	for i, tc := range cases {
		body := tc.body
		chunked := tc.chunked
		upstream := newRemoteImageUpstream(t, false, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			if !chunked {
				w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			}
			w.WriteHeader(http.StatusOK)
			if chunked {
				flusher, ok := w.(http.Flusher)
				if !ok {
					return
				}
				_, _ = w.Write(body[:4096])
				flusher.Flush()
				_, _ = w.Write(body[4096:])
				return
			}
			_, _ = w.Write(body)
		})
		rec := &remoteImageDialRecorder{upstreamAddr: upstream.hostPort()}
		rec.install(fx.d)
		owner := seedRemoteImageMessage(t, fx.archive, fmt.Sprintf("size-%d", i), []remoteImageEntry{
			{ID: "img-1", URL: "http://images.example/big.png"},
		})
		w := remoteImageDo(fx.mux, http.MethodGet, remoteImagePath(owner, "img-1"), nil)
		if w.Code != tc.wantStatus {
			t.Fatalf("%s: status=%d want %d", tc.name, w.Code, tc.wantStatus)
		}
		if tc.wantStatus == http.StatusOK {
			assertRemoteImageSuccess(t, w, "image/png", exact)
		} else {
			remoteImageWantError(t, w, http.StatusBadGateway, "bad_gateway")
		}
	}
}

// --- cancellation ---------------------------------------------------------------

func TestExtMailRemoteImageCancellation(t *testing.T) {
	fx := newMailArchiveFixture(t)
	owner := seedRemoteImageMessage(t, fx.archive, "m-cancel", []remoteImageEntry{
		{ID: "img-1", URL: "http://images.example/slow.png"},
	})
	path := remoteImagePath(owner, "img-1")
	newCancellableRequest := func(ctx context.Context) (*http.Request, *httptest.ResponseRecorder) {
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1"+path, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		return r, httptest.NewRecorder()
	}

	// Phase 1: cancelling the inbound request aborts the upstream fetch.
	entered := make(chan struct{}, 1)
	exited := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	upstream := newRemoteImageUpstream(t, false, func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			select {
			case exited <- struct{}{}:
			default:
			}
		}()
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(closeRelease)
	rec := &remoteImageDialRecorder{upstreamAddr: upstream.hostPort()}
	rec.install(fx.d)

	ctx, cancel := context.WithCancel(context.Background())
	req, w := newCancellableRequest(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		fx.mux.ServeHTTP(w, req)
	}()
	wstestutil.WaitSignal(t, "upstream handler entered", entered)
	cancel()
	wstestutil.WaitSignal(t, "upstream handler observed cancellation", exited)
	wstestutil.WaitSignal(t, "proxy handler returned after cancel", done)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("cancelled upstream fetch: status=%d want 502", w.Code)
	}

	// Phase 2: the dial itself is pinned to the fetch context (not detached
	// via context.WithoutCancel), so cancellation unblocks a stuck dial.
	dialEntered := make(chan struct{}, 1)
	dialExited := make(chan struct{}, 1)
	fx.d.extMailRemoteImageDial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		defer func() {
			select {
			case dialExited <- struct{}{}:
			default:
			}
		}()
		select {
		case dialEntered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	req2, w2 := newCancellableRequest(ctx2)
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		fx.mux.ServeHTTP(w2, req2)
	}()
	wstestutil.WaitSignal(t, "dial entered", dialEntered)
	cancel2()
	wstestutil.WaitSignal(t, "dial observed cancellation", dialExited)
	wstestutil.WaitSignal(t, "proxy handler returned after dial cancel", done2)
	if w2.Code != http.StatusBadGateway {
		t.Fatalf("cancelled dial: status=%d want 502", w2.Code)
	}
}

// --- dial guard units -------------------------------------------------------------

func TestExtMailRemoteImageDialGuard(t *testing.T) {
	refused := []string{
		"", "127.0.0.1", "127.9.9.9", "::1", "0.0.0.0", "0.1.2.3", "::",
		"169.254.169.254", "fe80::1", "fe80::1%eth0", "ff02::1", "224.0.0.5",
		"255.255.255.255", "::ffff:127.0.0.1", "::ffff:0.0.0.0",
	}
	for _, text := range refused {
		addr := netip.Addr{}
		if text != "" {
			parsed, err := netip.ParseAddr(text)
			if err != nil {
				t.Fatalf("parse %q: %v", text, err)
			}
			addr = parsed
		}
		if !extMailRemoteImageRefuseAddr(addr) {
			t.Fatalf("refuse(%q)=false want true", text)
		}
	}
	allowed := []string{
		"8.8.8.8", remoteImagePublicIP, "10.0.0.8", "172.16.0.8", "172.31.255.1",
		"192.168.1.1", "100.64.0.1", "192.0.2.1", "fc00::1", "fd12::1",
		"2001:4860:4860::8888", "::ffff:93.184.216.34",
	}
	for _, text := range allowed {
		addr, err := netip.ParseAddr(text)
		if err != nil {
			t.Fatal(err)
		}
		if extMailRemoteImageRefuseAddr(addr) {
			t.Fatalf("refuse(%q)=true want false", text)
		}
	}

	sentinelDialErr := errors.New("dial boom")
	cases := []struct {
		name        string
		address     string
		lookupIPs   []string
		lookupErr   bool
		dialErr     error
		wantDial    []string
		wantLookups []string
		wantErr     error
	}{
		{"mixed candidates", "images.example:8080", []string{"127.0.0.1", remoteImagePublicIP}, false, nil, []string{remoteImagePublicIP + ":8080"}, []string{"images.example"}, nil},
		{"loopback only", "images.example:8080", []string{"127.0.0.1"}, false, nil, nil, []string{"images.example"}, errExtMailRemoteImageFetch},
		{"mapped loopback", "images.example:8080", []string{"::ffff:127.0.0.1"}, false, nil, nil, []string{"images.example"}, errExtMailRemoteImageFetch},
		{"mapped public unmaps", "images.example:8080", []string{"::ffff:93.184.216.34"}, false, nil, []string{remoteImagePublicIP + ":8080"}, []string{"images.example"}, nil},
		{"numeric mapped public", "[::ffff:93.184.216.34]:8443", nil, false, nil, []string{remoteImagePublicIP + ":8443"}, nil, nil},
		{"numeric zoned link-local", "[fe80::1%25eth0]:80", nil, false, nil, nil, nil, errExtMailRemoteImageFetch},
		{"lookup empty", "images.example:8080", nil, false, nil, nil, []string{"images.example"}, errExtMailRemoteImageFetch},
		{"lookup error", "images.example:8080", nil, true, nil, nil, []string{"images.example"}, errExtMailRemoteImageFetch},
		{"dial error propagates", "images.example:8080", []string{remoteImagePublicIP}, false, sentinelDialErr, []string{remoteImagePublicIP + ":8080"}, []string{"images.example"}, sentinelDialErr},
		{"port zero", "images.example:0", []string{remoteImagePublicIP}, false, nil, nil, nil, errExtMailRemoteImageFetch},
		{"port too large", "images.example:99999", []string{remoteImagePublicIP}, false, nil, nil, nil, errExtMailRemoteImageFetch},
		{"missing port", "images.example", []string{remoteImagePublicIP}, false, nil, nil, nil, errExtMailRemoteImageFetch},
		{"service port name", "images.example:http", []string{remoteImagePublicIP}, false, nil, nil, nil, errExtMailRemoteImageFetch},
	}
	for _, tc := range cases {
		d := &Daemon{log: io.Discard}
		var dials, lookups []string
		d.extMailRemoteImageLookupIP = func(_ context.Context, host string) ([]net.IP, error) {
			lookups = append(lookups, host)
			if tc.lookupErr {
				return nil, errors.New("nxdomain")
			}
			return remoteImageIPs(tc.lookupIPs...), nil
		}
		d.extMailRemoteImageDial = func(_ context.Context, _, address string) (net.Conn, error) {
			dials = append(dials, address)
			if tc.dialErr != nil {
				return nil, tc.dialErr
			}
			server, client := net.Pipe()
			server.Close()
			return client, nil
		}
		conn, err := d.dialExtMailRemoteImage(context.Background(), "tcp", tc.address)
		if conn != nil {
			_ = conn.Close()
		}
		if tc.wantErr == nil {
			if err != nil {
				t.Fatalf("%s: err=%v want nil", tc.name, err)
			}
			if conn == nil {
				t.Fatalf("%s: nil conn with nil err", tc.name)
			}
		} else if !errors.Is(err, tc.wantErr) {
			t.Fatalf("%s: err=%v want %v", tc.name, err, tc.wantErr)
		}
		if !slices.Equal(dials, tc.wantDial) {
			t.Fatalf("%s: dials=%v want %v", tc.name, dials, tc.wantDial)
		}
		if !slices.Equal(lookups, tc.wantLookups) {
			t.Fatalf("%s: lookups=%v want %v", tc.name, lookups, tc.wantLookups)
		}
	}
}

// --- mail blob AVIF MIME (shared declared-MIME allowlist) -------------------------

func TestExtMailRemoteImageBlobMIMETable(t *testing.T) {
	fx := newMailArchiveFixture(t)
	ctx := context.Background()
	inline := []struct {
		stored string
		body   []byte
		want   string
	}{
		{"image/png", remoteImageSamplePNG(), "image/png"},
		{"image/jpeg", remoteImageSampleJPEG(), "image/jpeg"},
		{"image/gif", remoteImageSampleGIF(), "image/gif"},
		{"image/webp", remoteImageSampleWebP(), "image/webp"},
		{"image/avif", remoteImageAVIF("avif", "mif1"), "image/avif"},
		{"image/avif; charset=binary", remoteImageAVIF("avif", "mif1"), "image/avif"},
		{"IMAGE/AVIF", remoteImageAVIF("avif", "mif1"), "image/avif"},
	}
	seedBlob := func(msgID, mime string, body []byte) string {
		t.Helper()
		owner := wsmailarchive.Owner{PluginID: mailArchiveTestPlugin, WorkspaceExtID: "w", ExtMsgID: msgID}
		blob, err := fx.archive.PutBlob(ctx, owner, bytes.NewReader(body), mime, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		err = fx.archive.PutMessage(ctx, wsmailarchive.Message{
			PluginID: mailArchiveTestPlugin, WorkspaceExtID: "w", ExtMsgID: msgID,
			FolderExtID: "inbox", FolderRole: "inbox",
			SortKey: 10, SortKeyText: fmt.Sprintf("%020d:%020d", 10, 1),
			SentAt: "2026-01-01T00:00:00.000000000Z", SenderExtID: "u1",
			Attachments: []wsmailarchive.AttachmentRef{
				{Filename: "blob.bin", MIME: mime, SizeBytes: int64(len(body)), SHA256: blob.SHA256, ContentID: "logo@example.com"},
			},
			SizeBytes: int64(len(body)), ServerState: wsmailarchive.ServerStateLive,
		})
		if err != nil {
			t.Fatal(err)
		}
		return "/api/ext/chat/mail/archive/blobs/" + blob.SHA256 +
			"?plugin_id=" + mailArchiveTestPlugin + "&workspace_ext_id=w&ext_msg_id=" + msgID
	}
	for i, tc := range inline {
		path := seedBlob(fmt.Sprintf("blob-inline-%d", i), tc.stored, tc.body)
		w := mailArchiveRequest(fx.mux, http.MethodGet, path, "", false)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", tc.stored, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Type"); got != tc.want {
			t.Fatalf("%s: content-type=%q want %q", tc.stored, got, tc.want)
		}
		if got := w.Header().Get("Content-Disposition"); got != "" {
			t.Fatalf("%s: content-disposition=%q want inline", tc.stored, got)
		}
		if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s: nosniff=%q", tc.stored, got)
		}
		if !bytes.Equal(w.Body.Bytes(), tc.body) {
			t.Fatalf("%s: body mismatch", tc.stored)
		}
	}
	for i, mime := range []string{"image/svg+xml", "text/html", "application/pdf", ""} {
		body := []byte("payload-" + mime)
		path := seedBlob(fmt.Sprintf("blob-attach-%d", i), mime, body)
		w := mailArchiveRequest(fx.mux, http.MethodGet, path, "", false)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/octet-stream" ||
			w.Header().Get("Content-Disposition") != "attachment" {
			t.Fatalf("%q: status=%d headers=%v", mime, w.Code, w.Header())
		}
	}
	// download=1 forces attachment even for an inline AVIF blob.
	avifPath := seedBlob("blob-download", "image/avif", remoteImageAVIF("avif", "mif1"))
	w := mailArchiveRequest(fx.mux, http.MethodGet, avifPath+"&download=1", "", false)
	if w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Content-Disposition") != "attachment" {
		t.Fatalf("download avif: headers=%v", w.Header())
	}
}
