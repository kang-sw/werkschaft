//go:build browser

package wsdashboard

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestOutboxBubbleInlineHydrationParityNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := mustAsset(t, "dashboard.js")
	runNode(t, "outbox inline hydration parity", selectionCodecSource(t)+composerToastPrelude+outboxDOM+composerFunc(t, src, "heldAct")+composerFunc(t, src, "outboxBubble")+`
function findAll(el, pred, out) {
  out = out || [];
  if (pred(el)) out.push(el);
  (el.children || []).forEach(function (c) { findAll(c, pred, out); });
  return out;
}
function textOf(el) {
  if (!el) return "";
  if (el.tagName === "TEMPLATE") return "";
  return (el.textContent || "") + (el.children || []).map(textOf).join("");
}
var sel = { mentions: [{ topic: "plan", id: "3", entry: "e7", text: "line one\n<script>alert(1)</script>" }], comment: "memo\n</template>", images: [] };
var back = {
  text: "Check (81)=a and {{p3}} and [pick:#save] and [console:http://localhost:5173]\n\n" + selectionBlock(sel) + "\n\nplus literal (99)=z [Image #1]",
  chips: [{ id: "81", answer: "a", note: "multi\nline note" }, { id: "82", answer: "b", note: "" }],
  topics: [{ topic: "unanchored", note: "stays in hchips" }],
  mentions: [{ topic: "plan", entry: "e7", text: "p3 · Recap snippet" }],
  picks: [{ url: "http://localhost:5173", selector: "#save", text: "Save" }],
  consoles: [{ url: "http://localhost:5173", lines: ["err1", "err2"] }]
};
var bubble = outboxBubble({ id: "held", back: back, pics: [] });
var hchips = findAll(bubble, function (e) { return e.className === "hchips"; })[0];
var remaining = textOf(hchips);
check("unanchored items remain in hchips", remaining.indexOf("(82)") >= 0 && remaining.indexOf("[unanchored]") >= 0, true);
check("anchored items deduplicated from hchips", remaining.indexOf("(81)") < 0 && remaining.indexOf("Recap") < 0 && remaining.indexOf("#save") < 0 && remaining.indexOf("console") < 0, true);
var pills = findAll(bubble, function (e) { return (e.className || "").split(/\s+/).indexOf("icapsule") >= 0; });
check("5 inline pills rendered in prose (81, p3, pick, console, selection)", pills.length, 5);
check("selection pill keeps escaped template without innerHTML", pills.every(function (p) { return !p.innerHTML; }), true);
var imgTags = findAll(bubble, function (e) { return e.className === "imgtag"; });
check("image tag rendered inline", imgTags.length, 1);
process.stdout.write(bad.join("\n"));
`)
}

func TestInlineCapsulesRealDashboardBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run real dashboard inline capsule browser acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	dir := f.attachDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(dir, "0123456789abcdef-1.png")
	realPNG, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAABQAAAAUCAYAAACNiR0NAAAAFklEQVR42mP8z8Dwn4GKgHHU0FFDAwAN3wP9M4q1UQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, realPNG, 0o600); err != nil {
		t.Fatal(err)
	}

	selBlock, err := wsinbox.SelectionBlock(wsinbox.Selection{
		Mentions: []wsinbox.Mention{
			{
				Topic: "ship-gate",
				ID:    "81",
				Entry: "e7",
				Text:  "func hydrateProse(prose string) template.HTML {\n  // preserves literal prose when header has no match\n  return markedText(lang, prose)\n}",
			},
			{
				Topic: "ship-gate",
				Entry: "e8",
				Text:  "Verify dark and light popover contrast and viewport clamping.",
			},
		},
		Comment: "Let's check the multi-line code snippet and keep the inline pill single-line.",
		Images:  []int{1},
	})
	if err != nil {
		t.Fatal(err)
	}

	userMsg := wsinbox.Entry{
		SentAt: testNow.Add(-2 * time.Minute).UnixMilli(),
		Chips: []wsinbox.Chip{
			{ID: "81", Answer: "a", Note: "Owner approved inline capsules\nwith multi-line detail popover."},
			{ID: "82", Answer: "ok"},
		},
		Topics: []wsinbox.TopicNote{
			{Topic: "ship-gate", Note: "Keep T0 compatibility; zero wire changes."},
		},
		Mentions: []wsinbox.Mention{
			{Topic: "ship-gate", Entry: "e7", Text: "p3 · Hydration Architecture\nMatches composer anchors against header items."},
		},
		Picks: []wsinbox.Pick{
			{URL: "http://localhost:5173/settings", Selector: "#save-btn", Text: "Save Settings"},
		},
		Consoles: []wsinbox.Console{
			{URL: "http://localhost:5173/settings", Lines: []string{"TypeError: Cannot read properties of null", "at dashboard.js:142"}},
		},
		Images:    []string{imgPath},
		ImageNums: []int{1},
		Parts: []string{
			"Proceed with (81)=a and [note:ship-gate]. Check {{p3}} and this code:\n\n" + selBlock + "\n\nAlso inspect [pick:#save-btn], [console:http://localhost:5173/settings], and [Image #1]. Literal (99)=z stays plain.",
		},
	}
	legacyMsg := wsinbox.Entry{
		SentAt: testNow.Add(-4 * time.Minute).UnixMilli(),
		Chips:  []wsinbox.Chip{{ID: "44", Answer: "b", Note: "Historical unanchored answer"}},
		Parts:  []string{"Legacy unanchored message keeps its header chip above."},
	}
	ringDir := wslive.RingDir(SessionDir(f.dir, "livesession"))
	if err := wslive.AppendRing(ringDir, []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: legacyMsg.Text()},
		{Kind: wslive.RingReply, Text: "Understood — inline capsules hydrated at exact prose positions with single-line pills and floating detail popovers."},
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: userMsg.Text()},
	}); err != nil {
		t.Fatal(err)
	}

	shotsDir := os.Getenv("WS_INLINE_CAPSULE_SHOTS")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	args := []string{"testdata/inline-capsules.browser.cjs", f.base + "/s/livesession"}
	if shotsDir != "" {
		args = append(args, shotsDir)
	}
	out, err := exec.CommandContext(ctx, node, args...).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("inline capsules browser test failed: %v", err)
	}
}
