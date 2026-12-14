import assert from "node:assert/strict";
import test from "node:test";
import { applyViewFallbacks } from "./view-fallbacks.ts";

test("views without mermaid or formula terms are returned unchanged", () => {
  const plain = "<ws:view state=\"tab=a\"><v:card title=\"x\">hello <b>bold</b> a < b</v:card><v:term label=\"T\">def</v:term></ws:view>";
  assert.equal(applyViewFallbacks(plain, "en"), plain);
  assert.equal(applyViewFallbacks("", "ko"), "");
});

test("mermaid becomes a collapsed details card with title, badge, note and escaped source", () => {
  const src = "<ws:view><p>before</p><v:mermaid title=\"Flow &amp; data\">\n    graph TD\n      A-->B\n</v:mermaid><p>after</p></ws:view>";
  assert.equal(applyViewFallbacks(src, "en"),
    "<ws:view><p>before</p><details><summary><span>Flow &amp; data</span> <v:badge tone=\"purple\">Fallback</v:badge></summary>" +
    "<p class=\"wsv-muted\">Diagram renderer arrives later; showing the source.</p>" +
    "<pre><code>graph TD\n  A--&gt;B</code></pre></details><p>after</p></ws:view>");
});

test("mermaid title falls back to label, then a localized generic title; Korean strings for ko", () => {
  const labeled = applyViewFallbacks("<v:mermaid label='Seq'>x</v:mermaid>", "en");
  assert.match(labeled, /<summary><span>Seq<\/span>/);
  const ko = applyViewFallbacks("<v:mermaid>x</v:mermaid>", "ko-KR");
  assert.match(ko, /<summary><span>다이어그램<\/span> <v:badge tone="purple">폴백<\/v:badge><\/summary>/);
  assert.match(ko, /<p class="wsv-muted">다이어그램 렌더러는 후속 단계에서 제공됩니다\. 지금은 소스를 보여줘요\.<\/p>/);
  assert.match(applyViewFallbacks("<v:mermaid>x</v:mermaid>", "kok"), /<span>Diagram<\/span>/);
});

test("several mermaid blocks and case-insensitive close tags are all rewritten", () => {
  const out = applyViewFallbacks("<V:Mermaid>a</V:MERMAID ><v:mermaid>b</v:mermaid>", "en");
  assert.equal(out.split("<details>").length - 1, 2);
  assert.ok(!/v:mermaid/i.test(out));
});

test("script markup inside mermaid source ends up escaped text", () => {
  const out = applyViewFallbacks("<v:mermaid>A[\"</script><script>alert(1)</script>\"]</v:mermaid>", "en");
  assert.ok(!out.includes("<script"));
  assert.ok(!out.includes("</script"));
  assert.match(out, /&lt;\/script&gt;&lt;script&gt;alert\(1\)&lt;\/script&gt;/);
});

test("formula terms become a label, an escaped code pill and a fallback badge", () => {
  assert.equal(applyViewFallbacks("x <v:term label=\"Loss\" formula=\"L = a<b & c\">body <b>x</b></v:term> y", "en"),
    "x <span>Loss</span> <code>L = a&lt;b &amp; c</code> <v:badge tone=\"purple\">formula</v:badge> y");
  assert.equal(applyViewFallbacks("<v:term formula='E=mc^2' />!", "ko"),
    "<code>E=mc^2</code> <v:badge tone=\"purple\">수식 폴백</v:badge>!");
  const keep = "<v:term label=\"plain\">def</v:term>";
  assert.equal(applyViewFallbacks(keep, "en"), keep);
});

test("tags inside attribute values and comments are not matched", () => {
  const inAttr = "<v:card title=\"<v:mermaid>x</v:mermaid>\">body</v:card><v:kv k='a' v='<v:term formula=\"x\"/>'/>";
  assert.equal(applyViewFallbacks(inAttr, "en"), inAttr);
  const inComment = "<!-- <v:mermaid>x</v:mermaid> --><p>ok</p>";
  assert.equal(applyViewFallbacks(inComment, "en"), inComment);
});

test("unterminated tags leave the text unchanged", () => {
  for (const src of [
    "<v:mermaid>graph TD",
    "<v:mermaid title=\"open",
    "<v:term formula=\"x\">never closed",
    "<v:card title=\"unterminated <v:mermaid>x</v:mermaid>",
    "<!-- <v:mermaid>x</v:mermaid>",
  ]) assert.equal(applyViewFallbacks(src, "en"), src);
  // A later closed block still converts after an unclosed formula term.
  assert.match(applyViewFallbacks("<v:term formula=\"x\">open <v:mermaid>m</v:mermaid>", "en"), /^<v:term formula="x">open <details>/);
});

test("many unclosed openers stay unchanged (linear scan)", () => {
  const src = "<v:mermaid>".repeat(20000) + "<v:term formula=\"x\">".repeat(20000);
  assert.equal(applyViewFallbacks(src, "en"), src);
});
