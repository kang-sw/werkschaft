import assert from "node:assert/strict";
import { test } from "node:test";
import { TestDocument, TestElement } from "./test-dom.ts";
import * as f from "./sanitize.ts";

test('URL schemes cannot hide active content in controls or whitespace', () => {
  const safe=f.safeURL;
  for(const url of ['javascript:alert(1)','JaVa\nScRiPt:alert(1)','data:image/svg+xml,x','vbscript:x','file:///secret']) assert.equal(safe(url),false,url);
  for(const url of ['https://example.test/x','#item-123','/image.png','image.png','mailto:x@y.test']) assert.equal(safe(url),true,url);
});

test('inline SVG uses a narrow shape and attribute allowlist', () => {
  for(const tag of ['svg','g','path','circle','ellipse','rect','line','polyline','polygon','text','tspan']) assert(f.SVG_SAFE_TAGS.has(tag),tag);
  for(const tag of ['foreignobject','script','image','use','a','animate','set']) assert(!f.SVG_SAFE_TAGS.has(tag),tag);
  assert(f.DANGEROUS_TAGS.has('foreignobject'),'discard foreignObject subtree');
  for(const attr of ['viewbox','d','cx','fill','stroke-width','stroke-dasharray','font-size','text-anchor','transform']) assert(f.SVG_SAFE_ATTRS.test(attr),attr);
  for(const attr of ['href','xlink:href','style','onclick','onload','onerror','srcdoc']) assert(!f.SVG_SAFE_ATTRS.test(attr),attr);
});



test("tone aliases, defaults and every sanitizer allowlist retain their membership", () => {
  for (const [alias, tone] of Object.entries({ danger: "red", accent: "blue", ok: "green", warn: "amber" })) {
    assert.equal(f.normalizeTone(alias), tone);
    assert.equal(f.normalizeTone(" " + alias.toUpperCase() + " "), tone);
  }
  for (const tone of ["blue", "amber", "green", "purple", "red", "muted", "default"]) assert.equal(f.normalizeTone(tone), tone);
  assert.equal(f.normalizeTone("injected class"), "default");
  assert.equal(f.normalizeTone(null, "blue"), "blue");
  assert.equal(f.toneClass("WARN"), "wsv-tone-amber");
  assert.equal(f.toneClass(undefined, "green"), "wsv-tone-green");
  assert.deepEqual([...f.DANGEROUS_TAGS], "script iframe object embed style link form base meta template foreignobject".split(" "));
  assert.deepEqual([...f.SAFE_TAGS], "a abbr b blockquote br button caption code col colgroup dd del details div dl dt em figcaption figure h1 h2 h3 h4 h5 h6 hr i img kbd li mark ol p pre s samp small span strong sub summary sup table tbody td th thead time tr u ul var".split(" "));
  assert.deepEqual([...f.SVG_SAFE_TAGS], "svg g path circle ellipse rect line polyline polygon text tspan defs marker".split(" "));
  assert.deepEqual([...f.EMBED_BLOCK_TAGS], "v:deep v:mermaid v:chart v:compare v:split v:grid v:figure v:callout v:card v:tabs v:steps v:stack v:row v:drawer v:when v:metric".split(" "));
  for (const attr of "viewbox width height d cx cy r rx ry x y x1 x2 y1 y2 dx dy points fill fill-opacity stroke stroke-width stroke-dasharray stroke-linecap stroke-linejoin stroke-opacity opacity font-size font-family font-weight text-anchor transform aria-hidden role".split(" ")) assert.equal(f.SVG_SAFE_ATTRS.test(attr), true, attr);
});

test("URL schemes also handle HTTP, tel, relative paths and all stripped control ranges", () => {
  for (const value of ["http://example.test", "tel:123", "../asset.svg", "?page=2", ""]) assert.equal(f.safeURL(value), true);
  for (const control of ["\0", "\t", " ", "\x7f", "\x85", "\x9f"]) assert.equal(f.safeURL("java" + control + "script:bad"), false);
});

function chip(missing = false): TestElement {
  const doc = new TestDocument();
  const root = new TestElement(missing ? "span" : "a", doc, {
    class: "wbref", "data-kind": "q",
    ...(missing ? { "data-missing": "true" } : { href: "#item-123", "data-wb-nav": "item-123", "data-wb-topic": "topic-abcd" })
  });
  const icon = root.appendChild(new TestElement("span", doc, { class: "wbref-ico" }));
  icon.appendChild(doc.createElement("svg"));
  root.appendChild(new TestElement("span", doc, { class: "wbref-lbl" }));
  return root;
}

test("validChip checks trusted-shaped links and missing chips, rejecting altered structure", () => {
  assert.equal(f.validChip(null), false);
  assert.equal(f.validChip(chip().dom), true);
  assert.equal(f.validChip(chip(true).dom), true);
  for (const [attr, value] of [
    ["data-kind", "unknown"], ["href", "#item-0"], ["href", "https://example.test"],
    ["data-wb-nav", "item-2"], ["data-wb-topic", "topic-a"], ["class", "other"]
  ]) {
    const root = chip(); root.setAttribute(attr!, value!);
    assert.equal(f.validChip(root.dom), false, attr);
  }
  const altered = chip();
  altered.children[1]!.appendChild(altered.ownerDocument.createElement("b"));
  assert.equal(f.validChip(altered.dom), false);
  const noSvg = chip();
  noSvg.children[0]!.removeChild(noSvg.children[0]!.children[0]!);
  assert.equal(f.validChip(noSvg.dom), false);
  const extraChild = chip();
  extraChild.appendChild(extraChild.ownerDocument.createElement("span"));
  assert.equal(f.validChip(extraChild.dom), false);
  const missing = chip(true);
  missing.setAttribute("href", "#item-1");
  assert.equal(f.validChip(missing.dom), false);
  const notMissing = chip(true);
  notMissing.removeAttribute("data-missing");
  assert.equal(f.validChip(notMissing.dom), false);
  for (const [kind, href] of [["p", "#p1"], ["e", "#e2"], ["topic", "#topic-abcdef"]]) {
    const root = chip(); root.setAttribute("data-kind", kind!); root.setAttribute("href", href!);
    root.setAttribute("data-wb-nav", href!.slice(1));
    assert.equal(f.validChip(root.dom), true);
  }
});

function action(): TestElement {
  const doc = new TestDocument();
  return new TestElement("span", doc, {
    role: "button", tabindex: "0", class: "wsact", "data-ws-act": "document.focus", "data-ws-act-trust": "server-token"
  });
}

test("validAct requires every provenance and shape guard and the complete ID grammar", () => {
  assert.equal(f.validAct(null, "server-token"), false);
  assert.equal(f.validAct(action().dom, undefined), false);
  assert.equal(f.validAct(action().dom, ""), false);
  assert.equal(f.validAct(action().dom, "other-token"), false);
  for (const attr of ["role", "tabindex", "class", "data-ws-act-trust", "data-ws-act"]) {
    const a = action(); a.removeAttribute(attr);
    assert.equal(f.validAct(a.dom, "server-token"), false, attr);
  }
  const a = action();
  a.tagName = "A";
  assert.equal(f.validAct(a.dom, "server-token"), false);
  a.tagName = "SPAN"; a.nodeType = 3;
  assert.equal(f.validAct(a.dom, "server-token"), false);
  for (const id of ["a", "0", "document.focus", "a._:-z9", "a".repeat(64)]) {
    const a = action(); a.setAttribute("data-ws-act", id);
    assert.equal(f.validAct(a.dom, "server-token"), true, id);
  }
  for (const id of ["", "A", "_a", "-a", "a b", "a/b", "a".repeat(65)]) {
    const a = action(); a.setAttribute("data-ws-act", id);
    assert.equal(f.validAct(a.dom, "server-token"), false, id);
  }
});

test("validAct params must be a flat string map of at most 1024 UTF-8 bytes", () => {
  const a = action();
  const valid = (raw: string): boolean => { a.setAttribute("data-ws-act-params", raw); return f.validAct(a.dom, "server-token"); };
  assert.equal(f.validAct(a.dom, "server-token"), true, "absent payload");
  for (const raw of ["{}", '{"x":"y"}', '{"__proto__":"literal"}', JSON.stringify({ x: "a".repeat(1016) }), JSON.stringify({ x: "가".repeat(338) + "ab" })]) {
    assert.equal(valid(raw), true, raw);
  }
  for (const raw of ["", "null", "true", "1", '"string"', "[]", '{"x":1}', '{"x":null}', '{"x":{}}', '{"x":[]}', JSON.stringify({ x: "a".repeat(1017) }), JSON.stringify({ x: "가".repeat(339) })]) {
    assert.equal(valid(raw), false, raw);
  }
});

test("isChipEvent recognizes action and reference descendants but tolerates text targets", () => {
  const a = action(), reference = chip();
  const label = a.appendChild(a.ownerDocument.createElement("span"));
  const svg = label.appendChild(a.ownerDocument.createElement("svg"));
  const path = svg.appendChild(a.ownerDocument.createElement("path"));
  for (const target of [a, label, path, reference, reference.children[0]!]) assert.equal(f.isChipEvent({ target: target.dom }), true);
  assert.equal(f.isChipEvent({ target: new TestDocument().createElement("p").dom }), false);
  assert.equal(f.isChipEvent({ target: null }), false);
  assert.equal(f.isChipEvent({ target: {} as EventTarget }), false);
});
