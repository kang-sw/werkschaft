package wsdashboard

import (
	"html"
	"html/template"
	"net/http"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestEntryCacheLiveSourceSwap(t *testing.T) {
	wsdevassets.Revert()
	t.Cleanup(func() { wsdevassets.Revert() })
	cache := newEntryCache()
	render := func() string {
		t.Helper()
		a, err := loadDashboardAssetsFor(wsdevassets.Current())
		if err != nil {
			t.Fatal(err)
		}
		cv := ConversationView{Lang: "en", Entries: []ConvEntry{{Key: "same", RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "hello"}}}}
		if err := renderEntries(a, cache, "session", &cv); err != nil {
			t.Fatal(err)
		}
		return string(cv.Entries[0].Rendered)
	}
	embedded := render()
	for _, marker := range []string{"source-A", "source-B"} {
		dash, _ := devSource(t)
		editFile(t, dash("dashboard.tmpl"), `{{define "entry"}}`, `{{define "entry"}}`+marker)
		if got := render(); !strings.Contains(got, marker) {
			t.Fatalf("swap to %s returned %s", marker, got)
		}
	}
	wsdevassets.Revert()
	if got := render(); got != embedded {
		t.Fatalf("revert: got %s, want %s", got, embedded)
	}
}

func TestEntryCacheOldGenerationCannotPoisonNew(t *testing.T) {
	cache := newEntryCache()
	entry := ConvEntry{Key: "same"}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _ = cache.renderFor(1, "session", entry, func() (template.HTML, error) { close(entered); <-release; return "old", nil })
	}()
	<-entered
	fresh := func() (template.HTML, error) { return "new", nil }
	got, err := cache.renderFor(2, "session", entry, fresh)
	close(release)
	<-done
	if err != nil || got != "new" {
		t.Fatalf("new render: %q %v", got, err)
	}
	got, err = cache.renderFor(2, "session", entry, func() (template.HTML, error) { t.Error("new generation was evicted"); return "", nil })
	if err != nil || got != "new" {
		t.Fatalf("old render poisoned new: %q %v", got, err)
	}
}

func TestDevLiveRigStudioErrors(t *testing.T) {
	f := startPageFixture(t)
	local := viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}
	for _, file := range []string{"companion-rig-studio.tmpl", "dashboard-companion-rig-studio.css", "generated/companion-rig-studio-author.mjs"} {
		t.Run(file, func(t *testing.T) {
			dash, _ := devSource(t)
			if file == "companion-rig-studio.tmpl" {
				if err := writeLiveAsset(t, dash(file), []byte("{{if}}"), 0644); err != nil {
					t.Fatal(err)
				}
			} else if err := removeLiveAsset(t, dash(file)); err != nil {
				t.Fatal(err)
			}
			snap := wsdevassets.Current()
			_, _, buildErr := renderCompanionRigStudioPageFor(snap, companionRigStudioBoot{Lang: "en"})
			if buildErr == nil {
				t.Fatal("broken studio rendered")
			}
			w := serve(f.d, local, http.MethodGet, companionRigStudioRoute, "")
			if w.Code != 500 || !strings.Contains(w.Body.String(), html.EscapeString(buildErr.Error())) || !strings.Contains(w.Body.String(), `href="/dev/ems"`) {
				t.Fatalf("live error: %d %s", w.Code, w.Body.String())
			}
			if last := lastLiveBuildError(); last == nil || last.Generation != snap.Gen || last.Message != buildErr.Error() {
				t.Fatalf("last_error: %#v", last)
			}
			wsdevassets.Revert()
			w = serve(f.d, local, http.MethodGet, companionRigStudioRoute, "")
			if w.Code != 200 || strings.Contains(w.Body.String(), "Open emergency recovery") {
				t.Fatalf("embedded studio: %d %s", w.Code, w.Body.String())
			}
		})
	}
}
