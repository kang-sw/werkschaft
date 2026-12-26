//go:build browser

package wsdashboard

import (
	"testing"
)

func TestOutboxBubbleHydratesUserCommandCard(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := mustAsset(t, "dashboard.js")
	// Delivery rows use the shared spinner builder from this sibling fragment.
	fns := mustAsset(t, "dashboard-animation.js") +
		composerFunc(t, src, "ucmdUnescapeXml") +
		composerFunc(t, src, "parseUcmdAddBlock") +
		composerFunc(t, src, "parseUcmdBlock") +
		composerFunc(t, src, "splitUcmdParts") +
		composerFunc(t, src, "formatUcmdPreview") +
		composerFunc(t, src, "outboxText") +
		composerFunc(t, src, "outboxRow") +
		composerFunc(t, src, "outboxBubble")
	runNode(t, "outbox ucmd hydration", `
const assert = require("node:assert/strict");
const window = { WsCapsules: { skipAttachment: () => -1 } };
function makeEl(tag) {
  return {
    tagName: tag.toUpperCase(),
    className: "",
    attrs: {},
    children: [],
    _text: "",
    get textContent() {
      if (this.children.length) return this.children.map(c => c.textContent).join("");
      return this._text;
    },
    set textContent(v) { this._text = String(v); this.children = []; },
    get firstChild() { return this.children[0] || null; },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k]; },
    appendChild(c) { this.children.push(c); return c; },
    cloneNode() { return makeEl(tag); },
    addEventListener() {},
    querySelector(sel) {
      for (const c of this.children) {
        if (sel.startsWith(".") && c.className && c.className.split(/\s+/).includes(sel.slice(1))) return c;
        const found = c.querySelector ? c.querySelector(sel) : null;
        if (found) return found;
      }
      return null;
    }
  };
}
const doc = {
  createElement: makeEl,
  createElementNS: (_ns, tag) => makeEl(tag),
  createTextNode: (t) => ({ nodeType: 3, textContent: String(t) }),
  querySelector: () => null
};
function heldAct() { return null; }
function wsT(k) {
  if (k === "js.ucmd.ask.header") return "User command";
  if (k === "js.ucmd.ask.edited") return "(inline edited)";
  return k;
}
function marker(n) { return "[Image #" + n + "]"; }
`+fns+`
const xml = [
  '<ws:ucmd label="Build &amp; Test" edited="true">',
  'User requested execution of the following command.',
  '<cmd cwd="pkg">go test ./... &amp;&amp; echo &lt;ok&gt;</cmd>',
  '<prompt>Verify &amp; report.</prompt>',
  '</ws:ucmd>'
].join("\n");

// 1) outboxRow preview formats cleanly without raw XML.
const row = outboxRow({ back: { text: xml }, pics: [] });
const rowText = row.querySelector(".d-outbox-text");
assert.equal(rowText.textContent, "[Build & Test] go test ./... && echo <ok>");

// 2) outboxBubble hydrates into .ucmd-req card with matching classes and unescaped text.
const bub = outboxBubble({ id: "h1", back: { text: xml }, pics: [] });
const card = bub.querySelector(".ucmd-req");
assert(card, "expected .ucmd-req card in outboxBubble");
assert.equal(card.querySelector(".ucmd-req-label").textContent, "Build & Test");
assert.equal(card.querySelector(".ucmd-req-edited").textContent, "inline edited");
assert.equal(card.querySelector(".ucmd-req-cwd").textContent, "pkg");
assert.equal(card.querySelector(".ucmd-req-cmd").textContent, "go test ./... && echo <ok>");
assert.equal(card.querySelector(".ucmd-req-prompt").textContent, "Verify & report.");
assert.equal(bub.textContent.includes("<ws:ucmd"), false);

// 3) Malformed <ws:ucmd> falls back to plain text without .ucmd-req card.
const bad = "<ws:ucmd label=\"Broken\">\n<cmd>echo hi</cmd>";
const badBub = outboxBubble({ id: "h2", back: { text: bad }, pics: [] });
assert.equal(badBub.querySelector(".ucmd-req"), null);
assert.equal(badBub.textContent.includes("<ws:ucmd"), true);
`)
}

// TestOutboxParsesUserCommandAddBlock: the client mirror of the Go parser reads
// a <ws:ucmd-add> turn as an add request and previews it as the request text.
func TestOutboxParsesUserCommandAddBlock(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := mustAsset(t, "dashboard.js")
	// Delivery rows use the shared spinner builder from this sibling fragment.
	fns := mustAsset(t, "dashboard-animation.js") +
		composerFunc(t, src, "ucmdUnescapeXml") +
		composerFunc(t, src, "parseUcmdAddBlock") +
		composerFunc(t, src, "parseUcmdBlock") +
		composerFunc(t, src, "splitUcmdParts") +
		composerFunc(t, src, "formatUcmdPreview")
	runNode(t, "outbox ucmd-add parse", fns+`
const assert = require("node:assert/strict");
const window = { WsCapsules: { skipAttachment: () => -1 } };
const xml = [
  '<ws:ucmd-add scope="worktree" tool="session.register_user_command">',
  '  <request>run &lt;go test&gt; &amp; report</request>',
  '  <mcp-guidance>',
  'call it with {id}',
  '  </mcp-guidance>',
  '</ws:ucmd-add>'
].join("\n");
const parts = splitUcmdParts("hello\n" + xml + "\nbye");
const add = parts.filter(p => p.ucmd)[0];
assert.ok(add && add.ucmd.add, "add block parsed");
assert.equal(add.ucmd.request, "run <go test> & report");
assert.equal(formatUcmdPreview(xml), "run <go test> & report");
const bad = xml.replace("<mcp-guidance>", "<x>").replace("</mcp-guidance>", "</x>");
assert.equal(splitUcmdParts(bad).filter(p => p.ucmd).length, 0, "no guidance is not an add block");
`)
}
