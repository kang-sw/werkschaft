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

function shellDocument() {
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
  return create;
}

test("closed cursor counts promoted, jumped and docked pages with unchanged shell bytes", () => {
  const create = shellDocument();
  const root = create("div"), page = root.appendChild(create("div"));
  page.className = "closed-page";
  const jumped = page.appendChild(create("section"));
  jumped.className = "topic";
  jumped.setAttribute("data-topic", "jump");
  const slot = page.appendChild(create("span"));
  slot.className = "closed-slot";
  slot.setAttribute("data-slot", "pin");
  const nested = page.appendChild(create("div"));
  nested.className = "closed-page";
  const promoted = nested.appendChild(create("section"));
  promoted.className = "topic";
  promoted.setAttribute("data-topic", "promoted");
  const tail = nested.appendChild(create("button"));
  tail.className = "closed-more";
  const html = '<button class="closed-more" data-closed-next="4" data-closed-more="6"></button>';
  const update = () => patchBoardShell(root.dom, html, html, undefined, String, { jump: true });
  assert.equal(update(), true);
  assert.equal(tail.getAttribute("data-closed-next"), "6");
  assert.equal(tail.textContent, "4");
  root.insertBefore(promoted, page);
  assert.equal(update(), true);
  assert.equal(tail.getAttribute("data-closed-next"), "5");
  assert.equal(tail.textContent, "5");
});

test("production history-image marker is shell-owned and updates in place", () => {
  const create = shellDocument();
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
