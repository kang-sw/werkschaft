import assert from "node:assert/strict";
import { test } from "node:test";
import * as f from "./dsl.ts";
import { TestDocument } from "./test-dom.ts";
import { prepareMermaidSource } from "./mermaid-helpers.ts";

test('raw DSL attributes decode entities once and preserve inert literal markup', () => {
  const attrs=f.parseTagAttrs('title="&lt;ws:view&gt; &amp; &quot;x&quot; &#39;y&#39; &#60; &#x3E;" summary="&amp;lt;script&amp;gt;" subtitle="<b>literal</b>"');
  assert.equal(attrs.title, '<ws:view> & "x" \'y\' < >');
  assert.equal(attrs.summary, '&lt;script&gt;');
  assert.equal(attrs.subtitle, '<b>literal</b>');
});

test('term block bodies stay outside the HTML parser until compiled as definitions', () => {
  const body='<p>definition</p><svg viewBox="0 0 10 10"><circle r="2"/></svg>';
  const p=f.preprocessDsl('<p>before <v:term label="term">'+body+'</v:term> after</p><v:mermaid>flowchart LR; A-->B<v:node for="A"><v:term label="nested">detail</v:term></v:node></v:mermaid>');
  assert.deepEqual(Array.from(p.termBodies),[body]);
  assert.match(p.html,/<p>before <v:term label="term" data-wsv-term-idx="0"><\/v:term> after<\/p>/);
  assert.doesNotMatch(p.html,/<svg|definition/);
  assert.match(p.mmdBlocks[0]!.nodes[0]!.detailHtml,/<v:term label="nested">detail<\/v:term>/);

  // Self-closing terms and quoted '>' attributes must not swallow following terms or text.
  const sc=f.preprocessDsl('<p>Self <v:term label="a" title="x > 0" formula="x^2" data-wsv-term-idx="0"/> text <v:term label="b" title="p > q"><p>def</p></v:term> end</p>');
  assert.deepEqual(Array.from(sc.termBodies),['<p>def</p>']);
  assert.equal(sc.html,'<p>Self <v:term label="a" title="x > 0" formula="x^2"></v:term> text <v:term label="b" title="p > q" data-wsv-term-idx="0"></v:term> end</p>');
});

test('flowchart 3-tier node sizing defaults to 340px, honors explicit w and treats h as minimum floor', () => {
  const src = `<v:mermaid>
flowchart LR
  A --> B --> C --> D --> E
  <v:node for="A" title="Rich" summary="Line two"><p>Body</p></v:node>
  <v:node for="B" title="Summary only" summary="Line two"/>
  <v:node for="C" title="Title only"/>
  <v:node for="D" title="Wide floor" w="420" h="260"><p>Short</p></v:node>
  <v:node for="E" title="Narrow clamped" w="90" h="40"><p>Body</p></v:node>
</v:mermaid>`;
  const prep = f.preprocessDsl(src);
  assert.equal(prep.mmdBlocks.length, 1);
  const byId = Object.fromEntries(prep.mmdBlocks[0]!.nodes.map(n => [n.id, n]));
  assert.deepEqual({ explicitW: byId.A!.explicitW, explicitH: byId.A!.explicitH, w: byId.A!.w, h: byId.A!.h }, { explicitW: 0, explicitH: 0, w: 340, h: 140 });
  assert.deepEqual({ explicitW: byId.B!.explicitW, explicitH: byId.B!.explicitH, w: byId.B!.w, h: byId.B!.h }, { explicitW: 0, explicitH: 0, w: 340, h: 74 });
  assert.deepEqual({ explicitW: byId.C!.explicitW, explicitH: byId.C!.explicitH, w: byId.C!.w, h: byId.C!.h }, { explicitW: 0, explicitH: 0, w: 340, h: 52 });
  assert.deepEqual({ explicitW: byId.D!.explicitW, explicitH: byId.D!.explicitH, w: byId.D!.w, h: byId.D!.h }, { explicitW: 420, explicitH: 260, w: 420, h: 260 });
  assert.deepEqual({ explicitW: byId.E!.explicitW, explicitH: byId.E!.explicitH, w: byId.E!.w, h: byId.E!.h }, { explicitW: 90, explicitH: 40, w: 160, h: 140 });

  const prepared = prepareMermaidSource(prep.mmdBlocks[0]!.source, prep.mmdBlocks[0]!.nodes);
  assert.match(prepared, /data-wsv-node='A' style='display:block;width:284px;height:112px;'/);
  assert.match(prepared, /data-wsv-node='D' style='display:block;width:364px;height:232px;'/);
  assert.match(prepared, /data-wsv-node='E' style='display:block;width:104px;height:112px;'/);
});


test("state grammar is data-only, with quoting, empty tests, conjunction and disjunction", () => {
  const state = { x: "yes", empty: "", choice: "b", ws: "  " };
  for (const expr of ["", "x", "!empty", "empty empty", "empty empty && x", "not-empty x", "x not-empty", "!empty x", "x !empty", "x == yes", "x != no", "choice in a,b,c", "missing || x", "empty ws"]) assert.equal(f.evalExpr(expr, state), true, expr);
  for (const expr of ["missing", "!x", "empty x", "not-empty empty", "x == no", "choice in a,c", "x && missing", "globalThis.bad = true"]) assert.equal(f.evalExpr(expr, state), false, expr);
  assert.equal(f.evalAtom(" ", state), false);
  assert.equal(f.evalAtom('choice == "b"', state), true);
  assert.equal(f.evalAtom("missing != ''", state), false);
  const parsed = f.parseStateSpec('a="quoted"; b = \'two\';flag; empty=; eq=a=b;;');
  assert.equal(Object.getPrototypeOf(parsed), null);
  assert.deepEqual({ ...parsed }, { a: "quoted", b: "two", flag: "", empty: "", eq: "a=b" });
  assert.deepEqual({ ...f.parseStateSpec(null) }, {});
  for (const [value, expected] of [['"abc"', "abc"], ["'abc'", "abc"], ["abc", "abc"], ['"a', '"a']]) assert.equal(f.stripQuotes(value!), expected);
  assert.equal(f.extractPrimaryKey("not-empty a.b && c"), "a.b");
  assert.equal(f.extractPrimaryKey("!item-one == x"), "item-one");
  assert.equal(f.extractPrimaryKey(null), "");
});

test("dedent, scanners and self-closing expansion honor quoted tag boundaries", () => {
  assert.equal(f.dedent("\r\n    one\r\n      two\r    three\n\n"), "one\n  two\nthree");
  assert.equal(f.dedent("\n \n"), "");
  assert.equal(f.scanTagEnd('x=">" y=\'>\'>tail', 0), 11);
  assert.equal(f.scanTagEnd('x="unclosed>', 0), -1);
  assert.equal(f.stripNamedAttr(' a="inside data-key=x" DATA-KEY="drop" disabled b=last', "data-key"), ' a="inside data-key=x" disabled b=last');
  assert.equal(f.stripNamedAttr(" x='>' data-key=one  ", "data-key"), " x='>'  ");
  assert.equal(f.stripNamedAttr(' data-key bare=ok data-key = \'two\'', "data-key"), " bare=ok");
  assert.equal(f.expandSelfClosing('<v:card title="a > b"/><ws:act id="x" /><hr/><v:node>ok</v:node>'), '<v:card title="a > b"></v:card><ws:act id="x" ></ws:act><hr/><v:node>ok</v:node>');
  assert.equal(f.expandSelfClosing('<v:card title="oops/>'), '<v:card title="oops/>');
  assert.equal(f.escapeRegExp("a.b[0]+(x)?^$|{}\\"), "a\\.b\\[0\\]\\+\\(x\\)\\?\\^\\$\\|\\{\\}\\\\");
  assert.deepEqual(f.splitCsv(" A, , B, C "), ["A", "B", "C"]);
  assert.deepEqual(f.splitCsv(undefined), []);
});

test("attribute parsing decodes named, decimal and hex entities once in Node", () => {
  assert.deepEqual(f.parseTagAttrs('TITLE="&amp; &lt; &gt; &quot; &#39; &apos; &#65; &#x1f600;" on bare=word single=\'value\' summary="&amp;lt;"'), {
    title: '& < > " \' \' A 😀', on: "true", bare: "word", single: "value", summary: "&lt;"
  });
  assert.deepEqual(f.parseTagAttrs(undefined), {});
});

test("attribute parsing uses the textarea decoder when a document is available", () => {
  let received = "";
  const original = Object.getOwnPropertyDescriptor(globalThis, "document");
  Object.defineProperty(globalThis, "document", { configurable: true, value: {
    createElement(tag: string) {
      assert.equal(tag, "textarea");
      return { set innerHTML(value: string) { received = value; }, value: "browser-decoded" };
    }
  } });
  try {
    assert.deepEqual(f.parseTagAttrs('title="<b>&copy;</b>"'), { title: "browser-decoded" });
    assert.equal(received, "&lt;b>&copy;&lt;/b>");
  } finally {
    if (original) Object.defineProperty(globalThis, "document", original);
    else Reflect.deleteProperty(globalThis, "document");
  }
});

test("preprocessing retains the complete node, scene, beat and Mermaid attribute contracts", () => {
  const prep = f.preprocessDsl([
    '<ws:view><v:mermaid title="A &amp; B" height="480">',
    '    graph TD',
    '      A-->B',
    '    <v:node node="A" subtitle="Summary" badge="Badge" tone="ok" w="180" h="200"><p>Detail</p></v:node>',
    '    <v:node for="B" />',
    '    <v:scene label="All" focus="A, B"/>',
    '    <v:scene></v:scene>',
    '    <v:beat title="Step" focus="B,A" badge="1" tone="amber"><b>Body</b></v:beat>',
    '    <v:beat />',
    '  </v:mermaid><v:badge/><v:term label="x">definition</v:term></ws:view>'
  ].join("\n"));
  assert.deepEqual(Object.keys(prep).sort(), ["chartBlocks", "html", "mmdBlocks", "termBodies"]);
  assert.deepEqual(prep.chartBlocks, []);
  const block = prep.mmdBlocks[0]!;
  assert.deepEqual(block.attrs, { title: "A & B", height: "480" });
  assert.equal(block.source, "graph TD\n  A-->B");
  assert.deepEqual(block.nodes, [
    { id: "A", title: "", summary: "Summary", badge: "Badge", tone: "ok", explicitW: 180, explicitH: 200, w: 180, h: 200, detailHtml: "<p>Detail</p>" },
    { id: "B", title: "B", summary: "", badge: "", tone: "default", explicitW: 0, explicitH: 0, w: 340, h: 52, detailHtml: "" }
  ]);
  assert.deepEqual(block.scenes, [{ label: "All", focus: ["A", "B"] }, { label: "보기", focus: [] }]);
  assert.deepEqual(block.beats, [
    { focus: ["B", "A"], title: "Step", badge: "1", tone: "amber", bodyHtml: "<b>Body</b>" },
    { focus: [], title: "", badge: "", tone: "blue", bodyHtml: "" }
  ]);
  assert.deepEqual(prep.termBodies, ["definition"]);
  assert.match(prep.html, /data-wsv-mmd-idx="0"/);
  assert.match(prep.html, /<v:badge><\/v:badge>/);
});

test("chart bodies are lifted verbatim before Mermaid, term and HTML passes", () => {
  const json = '{"title":"a <v:node for=\\"x\\"> \'q\' </v:mermaid> </v:term>","data":{"values":[{"k":"</v:","v":"<b>*$x$*</b>"}]},"mark":"bar"}';
  const prep = f.preprocessDsl('<ws:view><p>pre</p><v:chart title="T > 1" height="360" data-wsv-chart-idx="9">\n' + json + '\n</v:chart><v:mermaid>flowchart LR; A-->B</v:mermaid><v:term label="t">def</v:term></ws:view>');
  assert.equal(prep.chartBlocks.length, 1);
  assert.deepEqual(prep.chartBlocks[0]!.attrs, { title: "T > 1", height: "360" });
  assert.equal(prep.chartBlocks[0]!.source, "\n" + json + "\n");
  assert.match(prep.html, /<v:chart title="T > 1" height="360" data-wsv-chart-idx="0"><\/v:chart><v:mermaid data-wsv-mmd-idx="0">/);
  assert.doesNotMatch(prep.html, /data-wsv-chart-idx="9"|<v:node|<\/v:"/);
  assert.equal(prep.mmdBlocks.length, 1);
  assert.deepEqual(prep.termBodies, ["def"]);
});

test("chart extraction handles self-closing, multiple and unclosed charts linearly", () => {
  const blocks: Array<{ attrs: Record<string, string>; source: string }> = [];
  const out = f.extractChartBodies('<v:chart title="a"/> mid <v:chart>{"mark":"line"}</v:chart > tail <v:charts>x</v:charts>', blocks);
  assert.equal(out, '<v:chart title="a" data-wsv-chart-idx="0"></v:chart> mid <v:chart data-wsv-chart-idx="1"></v:chart> tail <v:charts>x</v:charts>');
  assert.deepEqual(blocks, [{ attrs: { title: "a" }, source: "" }, { attrs: {}, source: '{"mark":"line"}' }]);

  const unclosed: typeof blocks = [];
  assert.equal(f.extractChartBodies('<p>x</p><v:chart data-wsv-chart-idx="3" title="open">{"mark":"bar"} tail <v:chart/>', unclosed),
    '<p>x</p><v:chart title="open">{"mark":"bar"} tail <v:chart/>');
  assert.deepEqual(unclosed, []);
  assert.equal(f.extractChartBodies("<p>no charts</p>", unclosed), "<p>no charts</p>");
});

test("chart extraction mirrors Go literal, comment and Mermaid-source contexts", () => {
  type Blocks = Array<{ attrs: Record<string, string>; source: string }>;
  const none: Blocks = [];
  // code/pre/script/style/textarea and raw Mermaid source keep <v:chart> literal (Go stackHasLiteral/stackDiagramSource).
  for (const literal of [
    '<pre><v:chart>{"mark":"bar"}</v:chart></pre>',
    '<p><code class="x">a <v:chart title="t">{"mark":"bar"}</v:chart></code></p>',
    '<pre><b><v:chart/></b></pre>',
    '<TEXTAREA><v:chart>{}</v:chart></TEXTAREA>',
    '<v:mermaid>flowchart LR; A-->B %% <v:chart>{"mark":"bar"}</v:chart></v:mermaid>',
    '<!-- <v:chart>{"mark":"bar"}</v:chart> -->'
  ]) {
    assert.equal(f.extractChartBodies(literal, none), literal, literal);
  }
  assert.deepEqual(none, []);
  // Literal charts keep their bytes but never a forged index.
  assert.equal(f.extractChartBodies('<pre><v:chart data-wsv-chart-idx="0" title="t">{}</v:chart></pre>', none),
    '<pre><v:chart title="t">{}</v:chart></pre>');
  assert.deepEqual(none, []);
  const mmd = f.preprocessDsl('<v:mermaid>flowchart LR; A-->B %% <v:chart>{"mark":"bar"}</v:chart></v:mermaid>');
  assert.deepEqual(mmd.chartBlocks, []);
  assert.doesNotMatch(mmd.html, /data-wsv-chart-idx/);

  // Closed literal contexts re-enable extraction; v:node bodies inside Mermaid are HTML, not source;
  // an end tag pops through unclosed literal children as in the Go stack.
  const blocks: Blocks = [];
  const out = f.extractChartBodies(
    '<pre>x</pre><v:chart>{"a":1}</v:chart><v:mermaid>flowchart LR; A<v:node for="A"><v:chart>{"b":2}</v:chart></v:node></v:mermaid>' +
    '<div><pre></div><v:chart>{"c":3}</v:chart><p>a<b it\'s fine</p><V:CHART>{"d":4}</V:CHART >', blocks);
  assert.equal(out,
    '<pre>x</pre><v:chart data-wsv-chart-idx="0"></v:chart><v:mermaid>flowchart LR; A<v:node for="A"><v:chart data-wsv-chart-idx="1"></v:chart></v:node></v:mermaid>' +
    '<div><pre></div><v:chart data-wsv-chart-idx="2"></v:chart><p>a<b it\'s fine</p><v:chart data-wsv-chart-idx="3"></v:chart>');
  assert.deepEqual(blocks.map(b => b.source), ['{"a":1}', '{"b":2}', '{"c":3}', '{"d":4}']);
});

test("chart bodies close only on </v:chart> without attributes or a slash", () => {
  const blocks: Array<{ attrs: Record<string, string>; source: string }> = [];
  const json = '{"title":"</v:chart foo> and </v:chart/> and </v:chartx>","mark":"bar"}';
  assert.equal(f.extractChartBodies('<v:chart>' + json + '</v:chart\n>after', blocks), '<v:chart data-wsv-chart-idx="0"></v:chart>after');
  assert.deepEqual(blocks, [{ attrs: {}, source: json }]);
  const unclosed: typeof blocks = [];
  assert.equal(f.extractChartBodies('<v:chart>{}</v:chart foo>', unclosed), '<v:chart>{}</v:chart foo>');
  assert.deepEqual(unclosed, []);
});

test("term extraction strips forged indices for self-closing and unclosed tags", () => {
  const bodies: string[] = ["existing"];
  assert.equal(f.extractTermBodies('<v:term data-wsv-term-idx="999" title="a > b">body</v:term>', bodies), '<v:term title="a > b" data-wsv-term-idx="1"></v:term>');
  assert.deepEqual(bodies, ["existing", "body"]);
  assert.equal(f.extractTermBodies('<v:term data-wsv-term-idx=999 title="open">tail', bodies), '<v:term title="open">tail');
  assert.equal(f.extractTermBodies('<v:term title="unfinished', bodies), '<v:term title="unfinished');
});

test("locators count each tag independently including dropped scripts and unknown wrappers", () => {
  const doc = new TestDocument();
  const root = doc.createElement("ws:view");
  const article = root.appendChild(doc.createElement("v:article"));
  const beat = article.appendChild(doc.createElement("v:beat"));
  const lead = beat.appendChild(doc.createElement("v:lead"));
  const ul = beat.appendChild(doc.createElement("ul"));
  ul.appendChild(doc.createElement("li"));
  const second = ul.appendChild(doc.createElement("li"));
  const unknown = article.appendChild(doc.createElement("x-unknown"));
  const script = unknown.appendChild(doc.createElement("script"));
  const card = unknown.appendChild(doc.createElement("v:card"));
  const tabs = article.appendChild(doc.createElement("v:tabs"));
  const tab = tabs.appendChild(doc.createElement("v:tab"));
  const drawer = article.appendChild(doc.createElement("v:drawer"));
  const loc = f.assignSourceLocators(root.dom);
  for (const [node, expected] of [
    [root, ""], [article, "v:article[0]"], [beat, "v:article[0]/v:beat[0]"],
    [lead, "v:article[0]/v:beat[0]/v:lead[0]"],
    [second, "v:article[0]/v:beat[0]/ul[0]/li[1]"],
    [script, "v:article[0]/x-unknown[0]/script[0]"], [card, "v:article[0]/x-unknown[0]/v:card[0]"],
    [tabs, "v:article[0]/v:tabs[0]"], [tab, "v:article[0]/v:tabs[0]/v:tab[0]"],
    [drawer, "v:article[0]/v:drawer[0]"]
  ] as const) assert.equal(loc.get(node.dom), expected);
  assert.equal(loc.size, 13);
});

test("exprReferencesStateKey inspects state operands without matching equality or membership literals", () => {
  for (const expr of [
    "tab == a", "tab != b", "tab in a,b", "!tab", "tab", "empty tab", "tab empty",
    "!empty tab", "not-empty tab", "tab not-empty", "mode == x && tab == a", "mode == tab || !empty tab"
  ]) {
    assert.equal(f.exprReferencesStateKey(expr, "tab"), true, expr);
  }
  for (const expr of [
    "", "mode == tab", "mode != tab", "mode in tab,other", "other in a,tab,b",
    "tab2 == a", "mode == tab && other == 1", "empty == tab"
  ]) {
    assert.equal(f.exprReferencesStateKey(expr, "tab"), false, expr);
  }
});
