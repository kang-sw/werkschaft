//go:build browser

package wsdashboard

import (
	"bytes"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func canonJSONString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// canonHTMLNode is the structure the client harness serializes too: tag,
// sorted attributes, then children (text nodes as JSON strings).
func canonHTMLNode(n *html.Node) string {
	if n.Type == html.TextNode {
		return canonJSONString(n.Data)
	}
	var attrs []string
	for _, a := range n.Attr {
		attrs = append(attrs, a.Key+"="+canonJSONString(a.Val))
	}
	sort.Strings(attrs)
	var kids []string
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		kids = append(kids, canonHTMLNode(c))
	}
	return n.Data + "[" + strings.Join(attrs, " ") + "]{" + strings.Join(kids, ",") + "}"
}

func canonServerFragment(t *testing.T, fragment string) []string {
	t.Helper()
	nodes, err := html.ParseFragment(strings.NewReader(fragment), &html.Node{Type: html.ElementNode, DataAtom: atom.Div, Data: "div"})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range nodes {
		out = append(out, canonHTMLNode(n))
	}
	return out
}

// TestOutboxBubbleCaptureParityNode compares the optimistic bubble's DOM with
// renderCaptureInlineHTML (the authoritative server markup) structurally.
func TestOutboxBubbleCaptureParityNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	type pic struct {
		N    int    `json:"n"`
		URL  string `json:"url"`
		Name string `json:"name"`
		Path string `json:"path"`
	}
	type parityCase struct {
		Name     string   `json:"name"`
		Text     string   `json:"text"`
		Pics     []pic    `json:"pics"`
		Want     []string `json:"want"`
		Literal  bool     `json:"literal"`
		Loose    int      `json:"loose"`
		Badges   []string `json:"badges,omitempty"`
		Contains string   `json:"contains,omitempty"`
	}
	view := func(c wsinbox.Capture, p *pic) *CaptureView {
		v := &CaptureView{Capture: c}
		if p != nil {
			v.Image = &AttachmentView{Num: p.N, Src: p.URL, Name: p.Name, Path: p.Path}
		} else if c.Image != nil {
			v.Image = &AttachmentView{Num: *c.Image}
		}
		return v
	}
	var cases []parityCase
	for _, fx := range captureHistoryFixtures(t) {
		c := parityCase{Name: fx.Name, Text: fx.Text}
		var p *pic
		if fx.Capture.Image != nil {
			n := *fx.Capture.Image
			p = &pic{N: n, URL: "/a/img-" + fx.Name + ".png", Name: "img-" + fx.Name + ".png", Path: "/attach/img-" + fx.Name + ".png"}
			c.Pics = []pic{*p}
		}
		c.Want = canonServerFragment(t, string(renderCaptureInlineHTML("en", view(fx.Capture, p))))
		cases = append(cases, c)
	}
	byName := map[string]wsinbox.Capture{}
	texts := map[string]string{}
	for _, fx := range captureHistoryFixtures(t) {
		byName[fx.Name] = fx.Capture
		texts[fx.Name] = fx.Text
	}
	frame := byName["frame-full"]
	img := *frame.Image
	// The attachment is absent from the send: the popover keeps its marker.
	cases = append(cases, parityCase{Name: "missing-attachment", Text: texts["frame-full"],
		Want: canonServerFragment(t, string(renderCaptureInlineHTML("en", view(frame, nil))))})
	// One message image binds to the first badge only.
	p := pic{N: img, URL: "/a/dup.png", Name: "dup.png", Path: "/attach/dup.png"}
	second := frame
	second.Note = ""
	secondText := captureHistoryBlock(t, second)
	secondView := &CaptureView{Capture: second}
	cases = append(cases, parityCase{Name: "duplicate-image-binds-once", Text: texts["frame-full"] + "\n" + secondText, Pics: []pic{p},
		Want: append(canonServerFragment(t, string(renderCaptureInlineHTML("en", view(frame, &p)))),
			canonServerFragment(t, string(renderCaptureInlineHTML("en", secondView)))...)})
	// A capture next to a <wb:selection>: both badges render, the capture unchanged.
	selText, err := wsinbox.SelectionBlock(wsinbox.Selection{Mentions: []wsinbox.Mention{{Topic: "plan", ID: "3", Entry: "e7", Text: "quoted"}}})
	if err != nil {
		t.Fatal(err)
	}
	win := byName["window-budget-and-ancestors-truncated"]
	cases = append(cases, parityCase{Name: "beside-selection", Text: "intro\n" + selText + "\n" + texts["window-budget-and-ancestors-truncated"] + "\nouter",
		Want:   canonServerFragment(t, string(renderCaptureInlineHTML("en", view(win, nil)))),
		Badges: []string{"icapsule icapsule-selection", "icapsule icapsule-capture"}, Contains: "intro"})
	// Failed envelopes and the legacy text form stay literal prose.
	data, err := os.ReadFile("../wsinbox/testdata/capture-envelope.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct{ Malformed []struct{ Name, Text string } }
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, m := range fixtures.Malformed {
		cases = append(cases, parityCase{Name: "malformed-" + m.Name, Text: m.Text, Literal: true})
	}
	cases = append(cases, parityCase{Name: "legacy-preview-capture", Text: "Preview capture: /work/site/index.html\nnote", Literal: true})

	labels := map[string]string{}
	for k, v := range wsi18n.Table("en") {
		if strings.HasPrefix(k, "js.capture.badge.") {
			labels[k] = v
		}
	}
	casesJSON, _ := json.Marshal(cases)
	labelsJSON, _ := json.Marshal(labels)

	src := mustAsset(t, "dashboard.js")
	runNode(t, "outbox capture parity", selectionCodecSource(t)+composerToastPrelude+outboxDOM+composerFunc(t, src, "heldAct")+composerFunc(t, src, "outboxBubble")+`
var labels = `+string(labelsJSON)+`;
var cases = `+string(casesJSON)+`;
wsT = function (k, a) { return labels[k] !== undefined ? labels[k] : a === undefined ? k : k + ":" + a; };
var realFake = fakeEl;
doc.createElement = function (tag) { var el = realFake(); el.tag = String(tag).toLowerCase(); return el; };
doc.createTextNode = function (s) { return { nodeText: String(s), parentNode: null }; };
function cls(el) { return el.className || ""; }
function canon(n) {
  if (n.nodeText !== undefined) return JSON.stringify(n.nodeText);
  var attrs = {};
  Object.keys(n.attrs).forEach(function (k) { attrs[k] = n.attrs[k]; });
  if (n.className) attrs["class"] = n.className;
  var a = Object.keys(attrs).sort().map(function (k) { return k + "=" + JSON.stringify(attrs[k]); }).join(" ");
  var kids = n.children.map(canon);
  if (!n.children.length && n.textContent) kids = [JSON.stringify(n.textContent)];
  return n.tag + "[" + a + "]{" + kids.join(",") + "}";
}
function walk(el, fn) { fn(el); (el.children || []).forEach(function (c) { walk(c, fn); }); }
function plainText(el) {
  if (el.nodeText !== undefined) return el.nodeText;
  if (el.tag === "template") return "";
  if (!el.children.length) return el.textContent || "";
  return el.children.map(plainText).join("");
}
cases.forEach(function (c) {
  var bubble = outboxBubble({ id: "held", back: { text: c.text }, pics: c.pics || [] });
  var hpart = null, thumbs = null, all = [];
  walk(bubble, function (e) { all.push(e); if (cls(e) === "hpart") hpart = e; if (cls(e) === "thumbs") thumbs = e; });
  if (!hpart) { bad.push(c.name + ": no hpart"); return; }
  var caps = all.filter(function (e) { return cls(e).indexOf("icapsule ") === 0 || cls(e) === "icapsule"; });
  if (c.literal) {
    check(c.name + " literal: no badge", caps.length, 0);
    check(c.name + " literal: text kept verbatim", plainText(hpart).replace(/\n$/, ""), c.text.replace(/\n$/, ""));
    return;
  }
  var captureEls = hpart.children.filter(function (e) { return cls(e).indexOf("icapsule-capture") >= 0; });
  check(c.name + " parity", captureEls.map(canon), c.want);
  if (c.badges) check(c.name + " badge order", hpart.children.filter(function (e) { return cls(e).indexOf("icapsule ") === 0; }).map(cls), c.badges);
  if (c.contains) check(c.name + " prose kept", plainText(hpart).indexOf(c.contains) >= 0, true);
  var looseThumbs = thumbs ? thumbs.children.length : 0;
  check(c.name + " bound image is not repeated loose", looseThumbs, 0);
  all.forEach(function (e) { if (e.innerHTML) bad.push(c.name + ": innerHTML used"); });
});
process.stdout.write(bad.join("\n"));
`)
}
