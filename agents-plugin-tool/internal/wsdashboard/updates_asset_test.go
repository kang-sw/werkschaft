package wsdashboard

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

var updatesPopoverName = regexp.MustCompile(`^updates-popover-[0-9a-f]{24}\.mjs$`)

func TestUpdatesPopoverModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	_, err = generatedAssetFrom(root, updatesPopoverModule)
	assertMissingGeneratedModule(t, updatesPopoverModule, err)

	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	if name, data, _ := updatesPopoverAssetFor(wsdevassets.Current()); name != "" || data != nil {
		t.Fatalf("missing live module = %q, %d bytes; want no module", name, len(data))
	}
	const body = "export function mountUpdatesPopover() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, updatesPopoverModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, updatesPopoverModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
	name, data := updatesPopoverAsset()
	if !updatesPopoverName.MatchString(name) || string(data) != body {
		t.Fatalf("live module = %q (%q), want content-hashed name and live body", name, data)
	}
}

func TestUpdatesPopoverAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := updatesPopoverAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !updatesPopoverName.MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.UpdatesPopoverFile != name {
		t.Fatalf("dashboard assets carry %q, want %q", assets.data.UpdatesPopoverFile, name)
	}
}

// TestUpdatesPopoverShellMarkup pins the footer trigger, its popover and the
// module tag the browser leaf drives: the trigger sits between Settings and
// the camera in #slot-bot-left, starts hidden, and frames never carry it.
func TestUpdatesPopoverShellMarkup(t *testing.T) {
	d := startIndexedDaemon(t, t.TempDir(), newPageFake(), time.Hour)
	base := endpointURL(d.Endpoint(), "")
	code, shell := get(t, base+"/")
	if code != http.StatusOK {
		t.Fatalf("shell = %d", code)
	}
	doc, err := html.Parse(strings.NewReader(shell))
	if err != nil {
		t.Fatal(err)
	}
	attr := func(n *html.Node, key string) (string, bool) {
		if n == nil {
			return "", false
		}
		for _, a := range n.Attr {
			if a.Key == key {
				return a.Val, true
			}
		}
		return "", false
	}
	byID := map[string]*html.Node{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if id, ok := attr(n, "id"); ok && id != "" {
				byID[id] = n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	btn, pop, cnt := byID["upbtn"], byID["upop"], byID["upcnt"]
	if btn == nil || pop == nil || cnt == nil {
		t.Fatalf("shell lacks #upbtn/#upop/#upcnt: %v %v %v", btn != nil, pop != nil, cnt != nil)
	}
	if p, _ := attr(btn.Parent, "id"); p != "slot-bot-left" {
		t.Errorf("#upbtn parent = %q, want #slot-bot-left", p)
	}
	prev, next := btn.PrevSibling, btn.NextSibling
	if prevID, _ := attr(prev, "id"); prevID != "gear" {
		t.Errorf("#upbtn must follow #gear, follows %q", prevID)
	}
	if nextID, _ := attr(next, "id"); nextID != "camera" {
		t.Errorf("#upbtn must precede #camera, precedes %q", nextID)
	}
	for node, keys := range map[*html.Node][]string{btn: {"hidden"}, cnt: {"hidden"}, pop: {"hidden", "tabindex"}} {
		for _, key := range keys {
			if _, ok := attr(node, key); !ok {
				t.Errorf("#%s lacks %s", func() string { id, _ := attr(node, "id"); return id }(), key)
			}
		}
	}
	if v, _ := attr(btn, "aria-controls"); v != "upop" {
		t.Errorf("#upbtn aria-controls = %q", v)
	}
	if v, _ := attr(btn, "aria-expanded"); v != "false" {
		t.Errorf("#upbtn aria-expanded = %q", v)
	}
	if v, _ := attr(pop, "role"); v != "dialog" {
		t.Errorf("#upop role = %q", v)
	}
	for p := pop.Parent; p != nil; p = p.Parent {
		if v, _ := attr(p, "data-region"); v != "" {
			t.Errorf("#upop must sit outside live regions, inside %q", v)
		}
	}
	if name, _ := updatesPopoverAsset(); name != "" && !strings.Contains(shell, `<script type="module" src="/s/`+name+`"></script>`) {
		t.Errorf("shell lacks the updates popover module tag for %s", name)
	}
	_, frame := get(t, base+"/?frame=1")
	if strings.Contains(frame, `id="upbtn"`) || strings.Contains(frame, `id="upop"`) || strings.Contains(frame, "updates-popover-") {
		t.Error("frames must not carry the updates popover trigger, dialog or module")
	}
}
