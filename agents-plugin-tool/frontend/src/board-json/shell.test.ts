import assert from "node:assert/strict";
import test from "node:test";
import { patchBoardShell, shellChanges } from "./shell.ts";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";

test("shell diff changes counters without claiming unchanged lazy history or topics", () => {
  const previous = [
    { key: "closed", html: "closed cursor" },
    { key: "history:old", html: "deferred old" },
    { key: "reply", html: "idle controls" },
  ];
  const next = previous.map(node => node.key === "reply" ? { ...node, html: "answerable controls" } : node);
  assert.deepEqual(shellChanges(previous, next), { changed: [next[2]], removed: [] });
  assert.deepEqual(shellChanges(next, next), { changed: [], removed: [] });
});

test("shell diff adds and removes deferred roots by identity with equal bytes", () => {
  const old = { key: "history:old", html: "same" };
  const next = { key: "history:new", html: "same" };
  assert.deepEqual(shellChanges([old], [next]), { changed: [next], removed: [old] });
  assert.deepEqual(shellChanges([old], []), { changed: [], removed: [old] });
});

test("production history-image marker is shell-owned and updates in place", () => {
  const doc = new TestDocument(), create = doc.createElement.bind(doc);
  // Supply the shared fixture's template parsing and serialization operations
  // used by the controlled insertion boundary; no runtime fallback is needed.
  doc.createElement = (tag: string): TestElement => {
    const el = create(tag);
    if (tag === "template") {
      const content = doc.createDocumentFragment();
      Object.defineProperty(el, "content", { value: content });
      Object.defineProperty(el, "innerHTML", { set(html: string) {
        content.innerHTML = html;
        for (const node of content.querySelectorAll("*")) {
          Object.defineProperty(node, "outerHTML", { get() {
            return "<" + node.tagName.toLowerCase() +
              Array.from(node.attributes, ([name, value]) => " " + name + '="' + value + '"').join("") +
              "></" + node.tagName.toLowerCase() + ">";
          } });
        }
      } });
    }
    return el;
  };
  const root = create("div"), topic = create("section"), marker = create("template");
  topic.setAttribute("data-topic", "unchanged");
  marker.setAttribute("data-history-images", "images-1");
  marker.setAttribute("data-board-incarnation", "incarnation-1");
  root.appendChild(topic);
  root.appendChild(marker);
  const first = '<template data-history-images="images-1" data-board-incarnation="incarnation-1"></template>';
  const second = '<template data-history-images="images-2" data-board-incarnation="incarnation-2"></template>';
  const third = '<template data-history-images="images-3"></template>';
  let hydrated = 0;
  assert.equal(patchBoardShell(root.dom, first, second, () => { hydrated++; }), true);
  assert.equal(root.children[0], topic, "topic is outside the shell ownership");
  assert.equal(root.children[1], marker, "marker keeps its connected identity");
  assert.equal(marker.getAttribute("data-history-images"), "images-2");
  assert.equal(marker.getAttribute("data-board-incarnation"), "incarnation-2");
  assert.equal(patchBoardShell(root.dom, second, third), true);
  assert.equal(marker.hasAttribute("data-board-incarnation"), false);
  assert.equal(hydrated, 0, "attribute-only marker changes need no hydration");
  assert.equal(patchBoardShell(root.dom, third, third + "<aside></aside>"), false, "unknown roots still require fallback");
});
