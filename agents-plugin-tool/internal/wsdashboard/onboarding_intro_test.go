package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	introTestBase = "https://pages.invalid/werkschaft/"
	introPoster   = "posters/tour-en.jpg"
	introCaptionA = "captions/tour-en-en.vtt"
)

// introUpstream is the in-memory Pages origin; no test opens a connection.
type introUpstream struct {
	mu       sync.Mutex
	requests []*http.Request
	handle   func(*http.Request) (*http.Response, error)
}

func (u *introUpstream) RoundTrip(r *http.Request) (*http.Response, error) {
	u.mu.Lock()
	u.requests = append(u.requests, r)
	handle := u.handle
	u.mu.Unlock()
	return handle(r)
}

func (u *introUpstream) set(handle func(*http.Request) (*http.Response, error)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.handle = handle
}

func (u *introUpstream) seen() []*http.Request {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]*http.Request(nil), u.requests...)
}

func introResponse(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status, Header: http.Header{"Content-Type": {contentType}},
		Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
	}
}

func introReply(contentType, body string) func(*http.Request) (*http.Response, error) {
	return func(*http.Request) (*http.Response, error) {
		return introResponse(http.StatusOK, contentType, body), nil
	}
}

type introFixture struct {
	upstream *introUpstream
	proxy    *introProxy
	handler  http.Handler
	log      *bytes.Buffer
	now      time.Time
}

func newIntroFixture(t *testing.T, handle func(*http.Request) (*http.Response, error)) *introFixture {
	t.Helper()
	f := &introFixture{upstream: &introUpstream{handle: handle}, log: &bytes.Buffer{}, now: time.Unix(1_800_000_000, 0)}
	f.proxy = newIntroProxy(&http.Client{Transport: f.upstream}, introTestBase, f.log)
	f.proxy.now = func() time.Time { return f.now }
	mux := http.NewServeMux()
	f.proxy.register(mux)
	f.handler = mux
	return f
}

func (f *introFixture) get(target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, authRequest(http.MethodGet, target, ""))
	return w
}

func introAssetTarget(p string) string { return introAssetRoute + "?path=" + url.QueryEscape(p) }

type introJSON = map[string]any

func introTestVariant() introJSON {
	return introJSON{
		"durationSec": 300, "poster": introPoster,
		"media":    introJSON{"releaseTag": "v0.57.1", "file": "tour-en.mp4", "type": "video/mp4"},
		"captions": []any{introJSON{"srclang": "en", "label": "English", "src": introCaptionA}},
	}
}

func introTestVideo(id string) introJSON {
	return introJSON{
		"id": id, "title": introJSON{"en": "Tour", "ko": "투어"}, "summary": introJSON{"en": "Summary"},
		"defaultDub": "en", "variants": introJSON{"en": introTestVariant()},
	}
}

func introTestManifest(videos ...any) introJSON {
	return introJSON{"schemaVersion": 1, "fallbackUrl": "https://pages.invalid/#tour", "videos": videos}
}

func introEncode(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func introDecode(t *testing.T, w *httptest.ResponseRecorder) introManifest {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var m introManifest
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestIntroManifestRewritesAndIgnoresUnknownFields(t *testing.T) {
	video := introTestVideo("product-tour")
	video["future"] = introJSON{"x": 1}
	variant := video["variants"].(introJSON)["en"].(introJSON)
	variant["media"].(introJSON)["src"] = "https://evil.invalid/x.mp4"
	manifest := introTestManifest(video)
	manifest["future"] = true
	f := newIntroFixture(t, introReply("application/json; charset=utf-8", introEncode(t, manifest)))
	w := f.get(introManifestRoute)
	want := introManifest{SchemaVersion: 1, FallbackURL: "https://pages.invalid/#tour", Videos: []introVideo{{
		ID: "product-tour", Title: map[string]string{"en": "Tour", "ko": "투어"}, Summary: map[string]string{"en": "Summary"},
		DefaultDub: "en", Variants: map[string]introVariant{"en": {
			DurationSec: 300, Poster: "/api/onboarding/intro/asset?path=posters%2Ftour-en.jpg",
			Media: introMedia{ReleaseTag: "v0.57.1", File: "tour-en.mp4", Type: "video/mp4",
				Src: "https://github.com/kang-sw/werkschaft/releases/download/v0.57.1/tour-en.mp4"},
			Captions: []introCaption{{Srclang: "en", Label: "English", Src: "/api/onboarding/intro/asset?path=captions%2Ftour-en-en.vtt"}},
		}},
	}}}
	if got := introDecode(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("manifest\ngot  %+v\nwant %+v", got, want)
	}
	for _, leaked := range []string{"evil.invalid", "future"} {
		if strings.Contains(w.Body.String(), leaked) {
			t.Errorf("response carries %q", leaked)
		}
	}
	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type %q", got)
	}
	if seen := f.upstream.seen(); len(seen) != 1 || seen[0].URL.String() != introTestBase+"media.json" {
		t.Errorf("upstream requests %v", seen)
	}
	if f.log.Len() != 0 {
		t.Errorf("a valid manifest logged %q", f.log)
	}
}

// Every entry of the manifest this repository publishes must survive.
func TestIntroPublishedManifestIsFullyValid(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "site", "media.json"))
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("site/media.json is not in this partial checkout")
	}
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if _, err := rewriteIntroManifest(raw, &log); err != nil || log.Len() != 0 {
		t.Errorf("site/media.json: %v\n%s", err, log.String())
	}
}

func TestIntroManifestRootFailures(t *testing.T) {
	video := introTestVideo("v")
	cases := map[string]string{
		"invalid JSON":        `{"schemaVersion":1,`,
		"null root":           `null`,
		"array root":          `[]`,
		"missing version":     introEncode(t, introJSON{"videos": []any{video}}),
		"newer version":       introEncode(t, introJSON{"schemaVersion": 2, "videos": []any{video}}),
		"string version":      introEncode(t, introJSON{"schemaVersion": "1", "videos": []any{video}}),
		"miscased version":    introEncode(t, introJSON{"SchemaVersion": 1, "videos": []any{video}}),
		"missing videos":      `{"schemaVersion":1}`,
		"null videos":         `{"schemaVersion":1,"videos":null}`,
		"object videos":       `{"schemaVersion":1,"videos":{}}`,
		"no videos":           `{"schemaVersion":1,"videos":[]}`,
		"no playable video":   introEncode(t, introTestManifest(introJSON{"id": "x"})),
		"body over the limit": introEncode(t, introTestManifest(video)) + strings.Repeat(" ", introManifestMaxBytes),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			f := newIntroFixture(t, introReply("application/json", body))
			for range 2 { // a failure is not cached
				w := f.get(introManifestRoute)
				if w.Code != http.StatusBadGateway || w.Body.String() != `{"error":"intro content unavailable"}`+"\n" {
					t.Errorf("gave %d %s, want the fixed 502", w.Code, w.Body)
				}
			}
			if n := len(f.upstream.seen()); n != 2 {
				t.Errorf("%d upstream requests, want 2", n)
			}
			// The next good answer recovers.
			f.upstream.set(introReply("application/json", introEncode(t, introTestManifest(video))))
			introDecode(t, f.get(introManifestRoute))
		})
	}
}

func TestIntroManifestDropsInvalidEntriesAlone(t *testing.T) {
	edit := func(change func(video, variant introJSON)) introJSON {
		v := introTestVideo("edited")
		change(v, v["variants"].(introJSON)["en"].(introJSON))
		return v
	}
	good := introTestVideo("good")
	videos := map[string]any{
		"not an object":      "x",
		"null":               nil,
		"no id":              edit(func(v, _ introJSON) { delete(v, "id") }),
		"miscased id":        edit(func(v, _ introJSON) { v["ID"] = v["id"]; delete(v, "id") }),
		"no title":           edit(func(v, _ introJSON) { delete(v, "title") }),
		"title without en":   edit(func(v, _ introJSON) { v["title"] = introJSON{"ko": "x"} }),
		"blank en title":     edit(func(v, _ introJSON) { v["title"] = introJSON{"en": " "} }),
		"title is a string":  edit(func(v, _ introJSON) { v["title"] = "x" }),
		"no summary":         edit(func(v, _ introJSON) { delete(v, "summary") }),
		"no variants":        edit(func(v, _ introJSON) { delete(v, "variants") }),
		"no defaultDub":      edit(func(v, _ introJSON) { delete(v, "defaultDub") }),
		"unknown defaultDub": edit(func(v, _ introJSON) { v["defaultDub"] = "ko" }),
		"zero duration":      edit(func(_, x introJSON) { x["durationSec"] = 0 }),
		"negative duration":  edit(func(_, x introJSON) { x["durationSec"] = -1 }),
		"string duration":    edit(func(_, x introJSON) { x["durationSec"] = "300" }),
		"no poster":          edit(func(_, x introJSON) { delete(x, "poster") }),
		"caption as poster":  edit(func(_, x introJSON) { x["poster"] = introCaptionA }),
		"absolute poster":    edit(func(_, x introJSON) { x["poster"] = "https://evil.invalid/posters/a.jpg" }),
		"no media":           edit(func(_, x introJSON) { delete(x, "media") }),
		"media type":         edit(func(_, x introJSON) { x["media"].(introJSON)["type"] = "video/webm" }),
		"no captions":        edit(func(_, x introJSON) { delete(x, "captions") }),
		"null captions":      edit(func(_, x introJSON) { x["captions"] = nil }),
	}
	for name, bad := range videos {
		t.Run(name, func(t *testing.T) {
			f := newIntroFixture(t, introReply("application/json", introEncode(t, introTestManifest(bad, good))))
			got := introDecode(t, f.get(introManifestRoute))
			if len(got.Videos) != 1 || got.Videos[0].ID != "good" {
				t.Errorf("videos %+v, want only the good one", got.Videos)
			}
			if !strings.Contains(f.log.String(), "dropped videos[0]") {
				t.Errorf("log %q names no dropped video", f.log)
			}
		})
	}
}

func TestIntroManifestKeepsValidSiblings(t *testing.T) {
	video := introTestVideo("v")
	video["title"].(introJSON)["ja"] = ""
	variants := video["variants"].(introJSON)
	caption := func(srclang, label, src any) introJSON {
		return introJSON{"srclang": srclang, "label": label, "src": src}
	}
	variants["en"].(introJSON)["captions"] = []any{
		caption("", "English", introCaptionA), caption("en", "", introCaptionA), caption("en", "English", introPoster),
		caption("en", "English", "captions/../x.vtt"), "x", nil, caption("ko", "한국어", "captions/ok.vtt"),
	}
	variants["ko"] = introJSON{"durationSec": 1}
	silent := introTestVariant()
	silent["captions"] = []any{}
	variants["ja"] = silent
	manifest := introTestManifest(video)
	manifest["fallbackUrl"] = "javascript:alert(1)"
	f := newIntroFixture(t, introReply("application/json", introEncode(t, manifest)))
	w := f.get(introManifestRoute)
	got := introDecode(t, w)
	en, ja := got.Videos[0].Variants["en"], got.Videos[0].Variants["ja"]
	if len(got.Videos[0].Variants) != 2 || len(en.Captions) != 1 || en.Captions[0].Srclang != "ko" {
		t.Errorf("variants %+v, want en with its ko caption, and ja", got.Videos[0].Variants)
	}
	if ja.Captions == nil || len(ja.Captions) != 0 {
		t.Errorf("ja captions %v, want an empty array", ja.Captions)
	}
	if _, blank := got.Videos[0].Title["ja"]; blank {
		t.Error("a blank locale entry hides the English fallback")
	}
	if strings.Contains(w.Body.String(), "fallbackUrl") {
		t.Error("an unusable fallbackUrl was passed on")
	}
}

func TestIntroManifestBoundsDropLog(t *testing.T) {
	video := introTestVideo("v")
	captions := make([]any, 500)
	video["variants"].(introJSON)["en"].(introJSON)["captions"] = captions
	f := newIntroFixture(t, introReply("application/json", introEncode(t, introTestManifest(video))))
	introDecode(t, f.get(introManifestRoute))
	if lines := strings.Count(f.log.String(), "\n"); lines != introDropLogLimit+1 || !strings.Contains(f.log.String(), "500 entries") {
		t.Errorf("%d log lines, want %d and a total:\n%s", lines, introDropLogLimit+1, f.log)
	}
}

func TestIntroFallbackURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://kang-sw.github.io/werkschaft/#tour": true,
		"http://pages.invalid/":                      false,
		"https://user:pw@pages.invalid/":             false,
		"https://user@pages.invalid/":                false,
		"https://":                                   false,
		"//pages.invalid/":                           false,
		"/tour":                                      false,
		"":                                           false,
	} {
		if got := introFallbackAllowed(raw); got != want {
			t.Errorf("introFallbackAllowed(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestIntroMediaDescriptor(t *testing.T) {
	for _, tc := range []struct {
		tag, file string
		ok        bool
	}{
		{"v0.57.1", "tour.mp4", true},
		{"media-2026_12", "tour-zh-Hans.mp4", true},
		{strings.Repeat("a", 128), "a.mp4", true},
		{strings.Repeat("a", 129), "a.mp4", false},
		{"", "a.mp4", false},
		{"-v1", "a.mp4", false},
		{".v1", "a.mp4", false},
		{"v1..2", "a.mp4", false},
		{"v1/x", "a.mp4", false},
		{"v1\n", "a.mp4", false},
		{"v1?x", "a.mp4", false},
		{"vé", "a.mp4", false},
		{"v1", "", false},
		{"v1", ".mp4", false},
		{"v1", "a.webm", false},
		{"v1", "a.mp4.exe", false},
		{"v1", "dir/a.mp4", false},
		{"v1", `dir\a.mp4`, false},
		{"v1", "a%2f.mp4", false},
		{"v1", "a..mp4", false},
	} {
		media, ok := parseIntroMedia(json.RawMessage(introEncode(t, introJSON{"releaseTag": tc.tag, "file": tc.file, "type": "video/mp4"})))
		if ok != tc.ok {
			t.Errorf("tag %q file %q: ok = %v, want %v", tc.tag, tc.file, ok, tc.ok)
		}
		if want := introReleaseBase + tc.tag + "/" + tc.file; ok && media.Src != want {
			t.Errorf("src %q, want %q", media.Src, want)
		}
	}
}

func TestIntroAssetServesAllowedFiles(t *testing.T) {
	for _, tc := range []struct{ path, upstream, want string }{
		{"posters/a.jpg", "image/jpeg", "image/jpeg"},
		{"posters/a.jpeg", "image/jpeg", "image/jpeg"},
		{"posters/a.png", "image/png", "image/png"},
		{"posters/a.webp", "IMAGE/WEBP", "image/webp"},
		{"captions/tour-en-pt-BR.vtt", "text/vtt", "text/vtt; charset=utf-8"},
		{"captions/a.vtt", "text/vtt; charset=UTF-8", "text/vtt; charset=utf-8"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			f := newIntroFixture(t, introReply(tc.upstream, "body"))
			w := f.get(introAssetTarget(tc.path))
			if w.Code != http.StatusOK || w.Body.String() != "body" {
				t.Fatalf("gave %d %q", w.Code, w.Body)
			}
			for name, want := range map[string]string{
				"Content-Type": tc.want, "Content-Length": "4", "X-Content-Type-Options": "nosniff",
				"Referrer-Policy": "no-referrer", "Cache-Control": "no-store",
				"Content-Security-Policy": "default-src 'none'; sandbox",
			} {
				if got := w.Header().Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			if got := f.upstream.seen()[0].URL.String(); got != introTestBase+tc.path {
				t.Errorf("fetched %q", got)
			}
		})
	}
}

func TestIntroAssetRefusesOtherPaths(t *testing.T) {
	f := newIntroFixture(t, introReply("text/vtt", "body"))
	targets := []string{
		introAssetRoute, introAssetRoute + "?path=", introAssetRoute + "?path=%zz",
		introAssetRoute + "?path=captions/a.vtt&path=captions/b.vtt", introAssetRoute + "?Path=captions/a.vtt",
	}
	for _, p := range []string{
		"media.json", "index.html", "/captions/a.vtt", "./captions/a.vtt", "captions/../media.json", "captions/..vtt",
		"captions/a..vtt", "captions//a.vtt", "captions/x/a.vtt", `captions\a.vtt`, `captions/x\a.vtt`,
		"captions/a.vtt?x=1", "captions/a.vtt#x", "captions/a.vtt\n", "captions/a%2f.vtt", "captions/.vtt",
		"captions/a.jpg", "captions/a.VTT", "posters/a.vtt", "posters/a.svg", "posters/a.gif", "posters/a", "posters/",
		"https://evil.invalid/posters/a.jpg", "//evil.invalid/posters/a.jpg", "posters/@evil.invalid.jpg",
		"posters/" + strings.Repeat("a", 125) + ".jpg",
	} {
		targets = append(targets, introAssetTarget(p))
	}
	for _, target := range targets {
		if w := f.get(target); w.Code != http.StatusBadRequest {
			t.Errorf("%s gave %d, want 400", target, w.Code)
		}
	}
	if n := len(f.upstream.seen()); n != 0 {
		t.Errorf("refused paths caused %d upstream requests", n)
	}
}

// introKinds is one request per proxied resource type.
var introKinds = []struct {
	name, target, mediaType string
	maxBytes                int
	timeout                 time.Duration
}{
	{"manifest", introManifestRoute, "application/json", 256 << 10, 10 * time.Second},
	{"poster", introAssetRoute + "?path=posters%2Fa.jpg", "image/jpeg", 2 << 20, 15 * time.Second},
	{"caption", introAssetRoute + "?path=captions%2Fa.vtt", "text/vtt", 512 << 10, 10 * time.Second},
}

func TestIntroUpstreamFailuresAreClean(t *testing.T) {
	for _, kind := range introKinds {
		valid := func() *http.Response { return introResponse(http.StatusOK, kind.mediaType, "secret-body") }
		cases := map[string]struct {
			status int
			handle func(*http.Request) (*http.Response, error)
		}{
			"redirect": {502, func(*http.Request) (*http.Response, error) {
				resp := introResponse(http.StatusFound, kind.mediaType, "secret-body")
				resp.Header.Set("Location", introTestBase+"elsewhere")
				return resp, nil
			}},
			"not found": {502, func(*http.Request) (*http.Response, error) {
				return introResponse(404, kind.mediaType, "secret-body"), nil
			}},
			"server error": {502, func(*http.Request) (*http.Response, error) {
				return introResponse(500, kind.mediaType, "secret-body"), nil
			}},
			"html":        {502, introReply("text/html", "secret-body")},
			"bad charset": {502, introReply(kind.mediaType+"; charset=utf-16", "secret-body")},
			"no type": {502, func(*http.Request) (*http.Response, error) {
				resp := valid()
				resp.Header.Del("Content-Type")
				return resp, nil
			}},
			"two types": {502, func(*http.Request) (*http.Response, error) {
				resp := valid()
				resp.Header.Add("Content-Type", "text/html")
				return resp, nil
			}},
			"declared too large": {502, func(*http.Request) (*http.Response, error) {
				resp := valid()
				resp.ContentLength = int64(kind.maxBytes) + 1
				return resp, nil
			}},
			"streamed too large": {502, func(*http.Request) (*http.Response, error) {
				resp := introResponse(http.StatusOK, kind.mediaType, strings.Repeat(" ", kind.maxBytes+1))
				resp.ContentLength = -1
				return resp, nil
			}},
			"network error": {502, func(*http.Request) (*http.Response, error) { return nil, errors.New("dial secret-host") }},
			"broken body": {502, func(*http.Request) (*http.Response, error) {
				resp := valid()
				resp.Body = io.NopCloser(introErrReader{errors.New("reset by secret-host")})
				return resp, nil
			}},
			"timeout": {504, func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded }},
			"body timeout": {504, func(*http.Request) (*http.Response, error) {
				resp := valid()
				resp.Body = io.NopCloser(introErrReader{context.DeadlineExceeded})
				return resp, nil
			}},
		}
		for name, tc := range cases {
			t.Run(kind.name+"/"+name, func(t *testing.T) {
				f := newIntroFixture(t, tc.handle)
				w := f.get(kind.target)
				if w.Code != tc.status {
					t.Errorf("status %d, want %d", w.Code, tc.status)
				}
				if got := w.Header().Get("Content-Type"); got != "application/json" {
					t.Errorf("error Content-Type %q", got)
				}
				if strings.Contains(w.Body.String()+f.log.String(), "secret") {
					t.Errorf("upstream text leaked: body %q log %q", w.Body, f.log)
				}
				if n := len(f.upstream.seen()); n != 1 {
					t.Errorf("%d upstream requests, want 1", n)
				}
				if len(f.proxy.cache.items) != 0 {
					t.Error("a failure was cached")
				}
			})
		}
	}
}

type introErrReader struct{ err error }

func (r introErrReader) Read([]byte) (int, error) { return 0, r.err }

func TestIntroUpstreamRequestBoundsAndCredentials(t *testing.T) {
	manifest := introEncode(t, introTestManifest(introTestVideo("v")))
	for _, kind := range introKinds {
		t.Run(kind.name, func(t *testing.T) {
			body := strings.Repeat(" ", kind.maxBytes) // exactly at the cap
			if kind.name == "manifest" {
				body = manifest + body[len(manifest):]
			}
			var remaining time.Duration
			f := newIntroFixture(t, func(r *http.Request) (*http.Response, error) {
				deadline, _ := r.Context().Deadline()
				remaining = time.Until(deadline)
				return introResponse(http.StatusOK, kind.mediaType, body), nil
			})
			// Only the injected client's transport may be used.
			jar, err := cookiejar.New(nil)
			if err != nil {
				t.Fatal(err)
			}
			base, _ := url.Parse(introTestBase)
			jar.SetCookies(base, []*http.Cookie{{Name: "session", Value: "secret"}})
			f.proxy.client = registryClient(&http.Client{Transport: f.upstream, Jar: jar})
			r := authRequest(http.MethodGet, kind.target, "")
			r.Header.Set("Cookie", "login=secret")
			r.Header.Set("Authorization", "Bearer secret")
			r.Header.Set("Referer", "http://localhost/secret")
			w := httptest.NewRecorder()
			f.handler.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("a body at the cap gave %d %s", w.Code, w.Body)
			}
			if remaining <= 0 || remaining > kind.timeout {
				t.Errorf("deadline %v ahead, want at most %v", remaining, kind.timeout)
			}
			if got, want := f.upstream.seen()[0].Header, (http.Header{"Accept": {kind.mediaType}}); !reflect.DeepEqual(got, want) {
				t.Errorf("upstream headers %v, want %v", got, want)
			}
		})
	}
}

func TestIntroRefusesPlainHTTPUpstream(t *testing.T) {
	f := newIntroFixture(t, introReply("text/vtt", "body"))
	f.proxy.base = "http://pages.invalid/"
	if w := f.get(introAssetTarget(introCaptionA)); w.Code != http.StatusBadGateway || len(f.upstream.seen()) != 0 {
		t.Errorf("gave %d after %d requests, want 502 after none", w.Code, len(f.upstream.seen()))
	}
}

func TestIntroCacheTTL(t *testing.T) {
	manifest := introEncode(t, introTestManifest(introTestVideo("v")))
	for _, tc := range []struct {
		name, target, mediaType, body string
		ttl                           time.Duration
	}{
		{"manifest", introManifestRoute, "application/json", manifest, introManifestTTL},
		{"asset", introAssetTarget(introCaptionA), "text/vtt", "WEBVTT", introAssetTTL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIntroFixture(t, introReply(tc.mediaType, tc.body))
			first := f.get(tc.target).Body.String()
			check := func(when string, requests int) {
				t.Helper()
				if w := f.get(tc.target); w.Code != http.StatusOK || w.Body.String() != first {
					t.Errorf("%s: %d %s", when, w.Code, w.Body)
				}
				if n := len(f.upstream.seen()); n != requests {
					t.Errorf("%s: %d upstream requests, want %d", when, n, requests)
				}
			}
			f.now = f.now.Add(tc.ttl - 1)
			check("before expiry", 1)
			f.now = f.now.Add(1)
			check("at expiry", 2)
			check("refreshed", 2)
		})
	}
}

func TestIntroCacheBounds(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	later := now.Add(time.Hour)
	has := func(c *introCache, keys string) string {
		var got strings.Builder
		for _, key := range strings.Split(keys, "") {
			if _, ok := c.items[key]; ok {
				got.WriteString(key)
			}
		}
		return got.String()
	}
	t.Run("entries evict the least recently used", func(t *testing.T) {
		c := &introCache{maxEntries: 2, maxBytes: 100}
		c.put("a", make([]byte, 1), later)
		c.put("b", make([]byte, 1), later)
		c.get("a", now)
		c.put("c", make([]byte, 1), later)
		if got := has(c, "abc"); got != "ac" || c.bytes != 4 || c.order.Len() != 2 {
			t.Errorf("kept %q, %d bytes, %d ordered; want ac, 4, 2", got, c.bytes, c.order.Len())
		}
	})
	t.Run("bytes", func(t *testing.T) {
		c := &introCache{maxEntries: 10, maxBytes: 22}
		c.put("a", make([]byte, 10), later)
		c.put("b", make([]byte, 10), later)
		c.put("b", make([]byte, 5), later) // replacing releases the old size
		if got := has(c, "ab"); got != "ab" || c.bytes != 17 {
			t.Errorf("kept %q, %d bytes; want ab, 17", got, c.bytes)
		}
		c.put("c", make([]byte, 10), later)
		if got := has(c, "abc"); got != "bc" || c.bytes != 17 {
			t.Errorf("kept %q, %d bytes; want bc, 17", got, c.bytes)
		}
		c.put("d", make([]byte, 22), later) // larger than the whole cache
		if got := has(c, "abcd"); got != "bc" {
			t.Errorf("kept %q, want bc", got)
		}
	})
	t.Run("expired entries leave", func(t *testing.T) {
		c := &introCache{maxEntries: 2, maxBytes: 100}
		c.put("a", make([]byte, 1), now)
		if _, ok := c.get("a", now); ok || c.bytes != 0 || c.order.Len() != 0 {
			t.Errorf("hit %v, %d bytes, %d ordered; want an empty cache", ok, c.bytes, c.order.Len())
		}
	})
	t.Run("proxy", func(t *testing.T) {
		f := newIntroFixture(t, introReply("image/jpeg", strings.Repeat("x", introPosterMaxBytes)))
		for i := range 10 {
			if w := f.get(introAssetTarget(fmt.Sprintf("posters/%d.jpg", i))); w.Code != http.StatusOK {
				t.Fatalf("poster %d gave %d", i, w.Code)
			}
		}
		if c := &f.proxy.cache; len(c.items) == 0 || c.bytes > introCacheMaxBytes {
			t.Errorf("%d entries, %d bytes; want some within %d", len(c.items), c.bytes, introCacheMaxBytes)
		}
	})
}

func TestIntroCacheConcurrentRequests(t *testing.T) {
	f := newIntroFixture(t, func(r *http.Request) (*http.Response, error) {
		return introResponse(http.StatusOK, "text/vtt", r.URL.Path), nil
	})
	f.proxy.log = io.Discard
	f.proxy.cache.maxEntries = 3 // hits, misses and evictions all happen
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				p := "captions/" + strconv.Itoa((worker+i)%6) + ".vtt"
				if w := f.get(introAssetTarget(p)); w.Code != http.StatusOK || w.Body.String() != "/werkschaft/"+p {
					t.Errorf("%s gave %d %q", p, w.Code, w.Body)
				}
			}
		}()
	}
	wg.Wait()
	c := &f.proxy.cache
	total := 0
	for _, el := range c.items {
		total += el.Value.(*introCacheEntry).size()
	}
	if len(c.items) != 3 || c.order.Len() != 3 || c.bytes != total {
		t.Errorf("%d entries, %d ordered, %d bytes of %d; want 3, 3 and equal", len(c.items), c.order.Len(), c.bytes, total)
	}
}

func TestIntroRequestCancellationStopsFetch(t *testing.T) {
	entered := make(chan struct{})
	f := newIntroFixture(t, func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.handler.ServeHTTP(httptest.NewRecorder(), authRequest(http.MethodGet, introManifestRoute, "").WithContext(ctx))
	}()
	wstestutil.WaitSignal(t, "upstream fetch entered", entered)
	cancel()
	wstestutil.WaitSignal(t, "canceled request returned", done)
	if len(f.proxy.cache.items) != 0 || f.log.Len() != 0 {
		t.Errorf("a canceled request cached %d entries and logged %q", len(f.proxy.cache.items), f.log)
	}
}

func TestIntroRoutesMethodAndViewerScope(t *testing.T) {
	f := newIntroFixture(t, introReply("text/vtt", "body"))
	for _, target := range []string{introManifestRoute, introAssetTarget(introCaptionA)} {
		for _, method := range []string{http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
			w := httptest.NewRecorder()
			f.handler.ServeHTTP(w, authRequest(method, target, ""))
			if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodGet {
				t.Errorf("%s %s gave %d, Allow %q", method, target, w.Code, w.Header().Get("Allow"))
			}
		}
		r := authRequest(http.MethodGet, target, "")
		r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:12345"
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("a viewer on another machine got %d from %s, want 404", w.Code, target)
		}
	}
	if n := len(f.upstream.seen()); n != 0 {
		t.Errorf("refused requests caused %d upstream requests", n)
	}
}

// The daemon's own handler carries both routes behind the access guard. The
// signed-in requests are ones the routes refuse before any fetch.
func TestIntroDaemonRoutesAreGuarded(t *testing.T) {
	d := authFixture(t)
	cookie := authCookie(t, d)
	for _, tc := range []struct {
		method, target string
		signedIn       bool
		status         int
	}{
		{http.MethodGet, introManifestRoute, false, http.StatusUnauthorized},
		{http.MethodGet, introAssetTarget(introCaptionA), false, http.StatusUnauthorized},
		{http.MethodPost, introManifestRoute, true, http.StatusMethodNotAllowed},
		{http.MethodPost, introAssetTarget(introCaptionA), true, http.StatusMethodNotAllowed},
		{http.MethodGet, introAssetTarget("../media.json"), true, http.StatusBadRequest},
		{http.MethodGet, introManifestRoute + "/", true, http.StatusNotFound},
	} {
		r := authRequest(tc.method, tc.target, "")
		if tc.signedIn {
			r.AddCookie(cookie)
		}
		if w := authServe(d, r); w.Code != tc.status {
			t.Errorf("%s %s (signed in %v) gave %d, want %d", tc.method, tc.target, tc.signedIn, w.Code, tc.status)
		}
	}
	// A signed-in read passes the same guard to an injected upstream.
	f := newIntroFixture(t, introReply("text/vtt", "body"))
	r := authRequest(http.MethodGet, introAssetTarget(introCaptionA), "")
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	d.accessGuard(f.handler).ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Body.String() != "body" {
		t.Errorf("a signed-in read gave %d %q", w.Code, w.Body)
	}
}
