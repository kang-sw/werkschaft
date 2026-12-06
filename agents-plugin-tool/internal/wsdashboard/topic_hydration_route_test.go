package wsdashboard

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type hydrationRouteFake struct {
	*pageFake
	limit  int
	lang   string
	names  []string
	calls  int
	frames template.HTML
}

func (s *hydrationRouteFake) ReadTopicTail(reg Registration, lang string, names []string, limit int) ([]wswhiteboard.TopicFragment, bool) {
	s.calls++
	s.limit, s.lang, s.names = limit, lang, names
	if reg.ReplyID != "boardsession" {
		return nil, false
	}
	if names[0] == "missing" {
		return nil, true
	}
	return []wswhiteboard.TopicFragment{{Name: names[0], HTML: s.frames}}, true
}

func (s *hydrationRouteFake) ReadTopicEntry(reg Registration, lang, name, entry string) (TopicEntry, bool) {
	s.calls++
	s.lang = lang
	if reg.ReplyID != "boardsession" || name != "x" || entry != "e1" {
		return TopicEntry{}, false
	}
	return TopicEntry{Topic: name, Entry: entry, BodyHTML: s.frames, Incarnation: "instance", Revision: 23}, true
}

func TestTopicHydrationValidation(t *testing.T) {
	f := startPageFixture(t)
	fake := &hydrationRouteFake{pageFake: f.src}
	d := &Daemon{source: agentSessions{inner: fake}, index: f.d.index}
	request := func(q string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		d.handleTopicHistory(w, httptest.NewRequest("GET", "/topic?"+q, nil), "boardsession")
		return w
	}
	for _, q := range []string{
		"tail=5", "name=&tail=5", "name=x&tail=no", "name=x&tail=1.5", "name=x&tail=999999999999999999999999",
		"name=x&tail=1&tail=2", "name=x&tail=1&entry=e1", "name=x&tail=1&target=", "name=x&tail=1&before=",
		"name=x&tail=1&after=0", "name=x&tail=1&limit=2",
		"entry=e1", "name=&entry=e1", "name=x&name=y&entry=e1", "name=x&entry=e1&entry=e2",
		"name=x&entry=", "name=x&entry=p1", "name=x&entry=e0", "name=x&entry=e-1", "name=x&entry=e1x",
		"name=x&entry=e1&target=", "name=x&entry=e1&before=", "name=x&entry=e1&after=0", "name=x&entry=e1&limit=",
		strings.Repeat("name=x&", 257) + "tail=50",
	} {
		if w := request(q); w.Code != 400 {
			t.Errorf("%s => %d %s", q, w.Code, w.Body.String())
		}
	}
	if fake.calls != 0 {
		t.Fatalf("invalid queries reached source %d times", fake.calls)
	}
	for _, tc := range []struct {
		q     string
		limit int
	}{
		{"name=x&tail", 50}, {"name=x&tail=50", 50}, {"name=x&tail=0", 1}, {"name=x&tail=-5", 1},
		{"name=x&tail=1", 1}, {"name=x&tail=200", 200}, {"name=x&tail=201", 200},
		{strings.Repeat("name=x&", 256) + "tail=50", 50},
	} {
		w := request(tc.q)
		if w.Code != 200 || fake.limit != tc.limit {
			t.Fatalf("%s => %d limit %d", tc.q, w.Code, fake.limit)
		}
	}
	if len(fake.names) != 256 {
		t.Fatalf("forwarded %d names", len(fake.names))
	}
	if w := request("name=missing&tail=50"); w.Code != 200 || w.Body.String() != `{"topics":[]}` {
		t.Fatalf("empty tail: %d %s", w.Code, w.Body.String())
	}
	for _, q := range []string{"name=missing&entry=e1", "name=x&entry=e2"} {
		if w := request(q); w.Code != 404 {
			t.Fatalf("%s => %d", q, w.Code)
		}
	}
}

func TestTopicHydrationThemeAndRevalidation(t *testing.T) {
	f := startPageFixture(t)
	fake := &hydrationRouteFake{pageFake: f.src, frames: template.HTML(`<div data-srcdoc="&lt;!DOCTYPE html&gt;&lt;html&gt;body"></div>`)}
	d := &Daemon{source: agentSessions{inner: fake}, index: f.d.index}
	for _, mode := range []string{"tail=50", "entry=e1"} {
		var prior string
		for _, theme := range []string{"light", "dark"} {
			req := httptest.NewRequest("GET", "/topic?name=x&"+mode, nil)
			req.AddCookie(&http.Cookie{Name: themeCookie, Value: theme})
			req.Header.Set("Accept-Language", "ko")
			w := httptest.NewRecorder()
			d.handleTopicHistory(w, req, "boardsession")
			if w.Code != 200 || fake.lang != "ko" {
				t.Fatalf("%s => %d lang %s", mode, w.Code, fake.lang)
			}
			var html string
			if mode == "entry=e1" {
				var out TopicEntry
				if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				if out.Topic != "x" || out.Entry != "e1" || out.Incarnation != "instance" || out.Revision != 23 {
					t.Fatalf("entry envelope: %+v", out)
				}
				html = string(out.BodyHTML)
			} else {
				var out struct{ Topics []struct{ Name, HTML string } }
				if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				if len(out.Topics) != 1 || out.Topics[0].Name != "x" {
					t.Fatalf("tail envelope: %+v", out)
				}
				html = out.Topics[0].HTML
			}
			if !strings.Contains(html, "data-theme=&#34;"+theme+"&#34;") {
				t.Fatalf("unthemed: %s", html)
			}
			etag := w.Header().Get("ETag")
			if etag == "" || etag == prior || w.Header().Get("Cache-Control") != "private, no-cache" {
				t.Fatalf("headers: %v", w.Header())
			}
			prior = etag
			req.Header.Set("If-None-Match", etag)
			again := httptest.NewRecorder()
			d.handleTopicHistory(again, req, "boardsession")
			if again.Code != 304 || again.Body.Len() != 0 {
				t.Fatalf("revalidation: %d %s", again.Code, again.Body.String())
			}
		}
	}
	if strings.Contains(string(fake.frames), "data-theme") {
		t.Fatal("source HTML was mutated")
	}
}

func TestTopicHydrationMissingSourceAndForwarders(t *testing.T) {
	f := startPageFixture(t)
	fake := &hydrationRouteFake{pageFake: f.src}
	for _, source := range []SessionSource{f.src, agentSessions{inner: f.src}, agentSessions{inner: fake}} {
		d := &Daemon{source: source, index: f.d.index}
		for _, id := range []string{"boardsession", "nosuchsession", "bad/id"} {
			for _, mode := range []string{"tail=50", "entry=e1"} {
				w := httptest.NewRecorder()
				d.handleTopicHistory(w, httptest.NewRequest("GET", "/topic?name=x&"+mode, nil), id)
				want := 404
				if id == "boardsession" {
					if _, ok := source.(TopicTailSource); ok {
						if a, ok := source.(agentSessions); ok && a.inner == fake {
							want = 200
						}
					}
				}
				if w.Code != want {
					t.Fatalf("%T %s %s => %d want %d", source, id, mode, w.Code, want)
				}
			}
		}
	}
	wrapper := agentSessions{inner: fake}
	calls := fake.calls
	if _, ok := wrapper.ReadTopicTail(Registration{Agent: true}, "", []string{"x"}, 50); ok {
		t.Fatal("agent has tail")
	}
	if _, ok := wrapper.ReadTopicEntry(Registration{Agent: true}, "", "x", "e1"); ok {
		t.Fatal("agent has entry")
	}
	if fake.calls != calls {
		t.Fatal("agent request forwarded")
	}
}
