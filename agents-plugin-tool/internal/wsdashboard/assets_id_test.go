package wsdashboard

import (
	"encoding/json"
	"regexp"
	"testing"
)

// dataAssets is the page root's data-assets value; empty when it has none.
func dataAssets(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`<html [^>]*data-assets="([^"]*)"`).FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return m[1]
}

// firstAssets reads a stream's first event, which must be "assets", and
// returns its id.
func firstAssets(t *testing.T, url string) string {
	t.Helper()
	ev, ok := <-openSSE(t, url)
	if !ok {
		t.Fatalf("stream %s closed before its first event", url)
	}
	if ev.name != "assets" {
		t.Fatalf("stream %s sent %q first, want assets", url, ev.name)
	}
	var got assetsEvent
	if err := json.Unmarshal([]byte(ev.data), &got); err != nil {
		t.Fatal(err)
	}
	return got.ID
}

// TestPagesAndStreamsCarryTheAssetID pins the delivery: every page kind that
// inlines dashboard.js and holds a stream (the iframe shell, the session
// page it frames, the index) carries the identity on its root, and each
// stream's first event names the same one, on every connect.
func TestPagesAndStreamsCarryTheAssetID(t *testing.T) {
	f := startPageFixture(t)
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ page, stream string }{{"/s/livesession", railEventsRoute}, {"/s/livesession?frame=1", "/s/livesession/events?frame=1"}, {"/", "/events"}} {
		_, body := get(t, f.base+c.page)
		if got := dataAssets(t, body); got != a.data.ID {
			t.Errorf("page %s carries data-assets %q, want %q", c.page, got, a.data.ID)
		}
		for range 2 {
			if got := firstAssets(t, f.base+c.stream); got != a.data.ID {
				t.Errorf("stream %s names assets %q first, want %q", c.stream, got, a.data.ID)
			}
		}
	}
	// A stream that names its regions (the support chat) still names the
	// assets first; its page ignores the event.
	if got := firstAssets(t, f.base+"/s/livesession/events?regions=entries"); got != a.data.ID {
		t.Errorf("a region-filtered stream names assets %q first, want %q", got, a.data.ID)
	}
}
