package wsdashboard

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Board revision intentionally stays constant while rendered dependencies
// change. A route cannot infer a complete representation validator from it.
type topicValidatorFake struct {
	*pageFake
	frames    template.HTML
	available bool
	calls     int
}

func (s *topicValidatorFake) html(mode, name, lang string) template.HTML {
	return s.frames + template.HTML(fmt.Sprintf("<div>%s:%s:%s</div>", mode, name, lang))
}
func (s *topicValidatorFake) ReadTopicHistory(_ Registration, lang string, names []string, target string) ([]wswhiteboard.TopicFragment, bool) {
	s.calls++
	if target != "" {
		names = []string{target}
	}
	var out []wswhiteboard.TopicFragment
	for _, name := range names {
		out = append(out, wswhiteboard.TopicFragment{Name: name, HTML: s.html("history", name, lang)})
	}
	return out, s.available
}
func (s *topicValidatorFake) ReadTopicTail(_ Registration, lang string, names []string, limit int) ([]wswhiteboard.TopicFragment, bool) {
	s.calls++
	return []wswhiteboard.TopicFragment{{Name: names[0], HTML: s.html(fmt.Sprintf("tail:%d", limit), names[0], lang)}}, s.available
}
func (s *topicValidatorFake) ReadTopicEntry(_ Registration, lang, name, entry string) (TopicEntry, bool) {
	s.calls++
	return TopicEntry{Topic: name, Entry: entry, BodyHTML: s.html("entry", name, lang), Incarnation: "same", Revision: 23}, s.available
}
func (s *topicValidatorFake) ReadTopicRange(_ Registration, lang, name string, q TopicRangeQuery) (TopicRange, bool) {
	s.calls++
	return TopicRange{Topic: name, RowsHTML: s.html(fmt.Sprintf("range:%v", q), name, lang), Incarnation: "same", Revision: 23}, s.available
}

func TestTopicRevalidationUsesExactCurrentRepresentation(t *testing.T) {
	f := startPageFixture(t)
	for _, tc := range []struct{ name, query, changedQuery string }{
		{"history names", "name=x", "name=y"},
		{"history target", "target=e1", "target=e2"},
		{"tail", "name=x&tail=50", "name=x&tail=10"},
		{"entry", "name=x&entry=e1", "name=x&entry=e2"},
		{"range", "name=x&before=100&limit=50", "name=x&before=50&limit=20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &topicValidatorFake{pageFake: f.src, available: true,
				frames: template.HTML(`<div data-srcdoc="&lt;!DOCTYPE html&gt;&lt;html&gt;body"></div>` + strings.Repeat("body < & > ", 200))}
			d := &Daemon{source: agentSessions{inner: fake}, index: f.d.index}
			request := func(query, lang, theme, etag, encoding string) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(http.MethodGet, "/topic?"+query, nil)
				req.Header.Set("Accept-Language", lang)
				req.Header.Set("Accept-Encoding", encoding)
				req.Header.Set("If-None-Match", etag)
				req.AddCookie(&http.Cookie{Name: themeCookie, Value: theme})
				w := httptest.NewRecorder()
				d.handleTopicHistory(w, req, "boardsession")
				return w
			}
			checkHeaders := func(w *httptest.ResponseRecorder, etag string) {
				t.Helper()
				for name, want := range map[string]string{
					"ETag": etag, "Cache-Control": "private, no-cache",
					"Vary": "Accept-Encoding", "X-Content-Type-Options": "nosniff",
				} {
					if got := w.Header().Get(name); got != want {
						t.Fatalf("%s = %q, want %q", name, got, want)
					}
				}
			}
			plain := request(tc.query, "en", "dark", "", "identity")
			if plain.Code != 200 || plain.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("initial response: %d %v", plain.Code, plain.Header())
			}
			sum := sha256.Sum256(plain.Body.Bytes())
			etag := `W/"` + hex.EncodeToString(sum[:16]) + `"`
			checkHeaders(plain, etag)
			for _, validator := range []string{etag, strings.TrimPrefix(etag, "W/"), `W/"other", ` + etag, "*"} {
				before := fake.calls
				again := request(tc.query, "en", "dark", validator, "gzip")
				if again.Code != 304 || again.Body.Len() != 0 {
					t.Fatalf("validator %q: %d %s", validator, again.Code, again.Body.String())
				}
				checkHeaders(again, etag)
				if fake.calls != before+1 {
					t.Fatal("source without complete fingerprint was skipped")
				}
				if again.Header().Get("Content-Encoding") != "" || again.Header().Get("Content-Length") != "" {
					t.Fatalf("304 carries a body header: %v", again.Header())
				}
			}
			zipped := request(tc.query, "en", "dark", "", "gzip")
			if zipped.Code != 200 || zipped.Header().Get("Content-Encoding") != "gzip" {
				t.Fatalf("gzip response: %d %v", zipped.Code, zipped.Header())
			}
			checkHeaders(zipped, etag)
			zr, err := gzip.NewReader(bytes.NewReader(zipped.Body.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := io.ReadAll(zr)
			closeErr := zr.Close()
			if err != nil || closeErr != nil || !bytes.Equal(decoded, plain.Body.Bytes()) {
				t.Fatalf("gzip representation changed: read=%v close=%v", err, closeErr)
			}
			for _, changed := range []struct{ query, lang, theme string }{
				{tc.query, "ko", "dark"},
				{tc.query, "en", "light"},
				{tc.changedQuery, "en", "dark"},
			} {
				w := request(changed.query, changed.lang, changed.theme, etag, "identity")
				if w.Code != 200 || w.Header().Get("ETag") == etag || bytes.Equal(w.Body.Bytes(), plain.Body.Bytes()) {
					t.Fatalf("request variation reused validator: %+v => %d %v", changed, w.Code, w.Header())
				}
			}
			fake.frames += "<div>external dependency changed</div>"
			changed := request(tc.query, "en", "dark", etag, "identity")
			if changed.Code != 200 || changed.Header().Get("ETag") == etag {
				t.Fatal("unchanged board revision masked changed HTML")
			}
			fake.available = false
			missing := request(tc.query, "en", "dark", changed.Header().Get("ETag"), "identity")
			if missing.Code != 404 || missing.Header().Get("ETag") != "" {
				t.Fatalf("removed source answered with old validator: %d %v", missing.Code, missing.Header())
			}
		})
	}
}
