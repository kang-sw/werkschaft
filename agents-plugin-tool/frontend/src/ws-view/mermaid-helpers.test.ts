import assert from "node:assert/strict";
import { test } from "node:test";
import { TestDocument, TestElement } from "./test-dom.ts";
import * as f from "./mermaid-helpers.ts";

test('flow IDs come from endpoints, ampersand lists, shapes, classes and subgraphs only', () => {
  const source='flowchart LR\nA-->B\nC&D-->E\nF[label]\nG(round)\nH{choice}\nI:::blue\nsubgraph Group [Title]\nJ\nend\nclick Typo callback\nstyle Styled fill:red\nclassDef Classed fill:red\nclass Phantom blue\nlinkStyle 0 stroke:red';
  const ids=Array.from(f.declaredFlowIds(source)).sort();
  assert.deepEqual(ids,['A','B','C','D','E','F','G','Group','H','I','J'].sort());
  const prepared=f.prepareMermaidSource(source,[{id:'A',w:180,h:60},{id:'Typo',w:180,h:60}]);
  assert.match(prepared,/data-wsv-node='A'/);
  assert.doesNotMatch(prepared,/data-wsv-node='Typo'/);
  const native='classDiagram\nclass A';
  assert.equal(f.prepareMermaidSource(native,[{id:'A',w:180,h:60}]),native);
});

test('declaration endpoints exclude labels and retain numeric, Unicode and chained IDs',()=>{
  for(const source of [
    'flowchart LR\nA -- sends --> B -- returns --> C',
    'flowchart LR\nA--sends-->B-->C',
    'flowchart LR; A -->|sends| B; B---C',
    'flowchart LR\nA["sends; not a node"] --> B:::blue\nB -. returns .-> C',
  ]) assert.deepEqual(Array.from(f.declaredFlowIds(source)).sort(),['A','B','C'],source);
  const source='flowchart LR\n1 -- sends --> 2\n노드[Label]-->3';
  assert.deepEqual(Array.from(f.declaredFlowIds(source)).sort(),['1','2','3','노드'].sort());
  const prepared=f.prepareMermaidSource(source,[{id:'1',w:180,h:60},{id:'sends',w:180,h:60}]);
  assert.match(prepared,/data-wsv-node='1'/);assert.doesNotMatch(prepared,/data-wsv-node='sends'/);
});


test("diagramType skips comment lines and keeps Mermaid's native headers", () => {
  for (const [source, type] of [
    ["%% preface\n  %% comment\nflowchart LR", "flowchart"],
    [" \n graph TB", "graph"], ["sequenceDiagram\nparticipant A", "sequencediagram"],
    ["stateDiagram-v2\nA-->B", "statediagram-v2"], ["stateDiagram", "statediagram"],
    ["classDiagram", "classdiagram"], ["erDiagram", "erdiagram"], ["gantt", "gantt"],
    ["%% only comment", ""], ["", ""]
  ]) assert.equal(f.diagramType(source!), type);
  for (const source of ["flowchart LR", "graph TD", "%% comment\nFLOWCHART TB"]) assert.equal(f.isFlowDiagram(source), true);
  for (const source of ["sequenceDiagram", "classDiagram", "stateDiagram-v2", ""]) {
    assert.equal(f.isFlowDiagram(source), false);
    assert.deepEqual([...f.declaredFlowIds(source)], []);
  }
});

test("flow scanners handle nested shapes, escaped labels, classes and every edge family", () => {
  const source = [
    "graph TD",
    'A(("nested \\"label\\"")) --> B{{Decision}}',
    "B ==> C[(Database)]",
    "C -.-> D:::blue",
    "D --- E",
    "E -- labeled --> F",
    "F == heavy ==> G",
    "G o--o H",
    "subgraph Cluster [Group]",
    "Node-one[Title];Other_node-->Final",
    "end",
    "direction LR",
    "%% Ignored --> Phantom"
  ].join("\n");
  assert.deepEqual([...f.declaredFlowIds(source)].sort(), ["A", "B", "C", "D", "E", "F", "G", "H", "Cluster", "Node-one", "Other_node", "Final"].sort());
});

test("prepareMermaidSource reserves exact measured sizes and never fabricates missing nodes", () => {
  const source = "flowchart LR\nA-->B";
  assert.equal(f.prepareMermaidSource(source, []), source);
  const prepared = f.prepareMermaidSource(source, [
    { id: "A", w: 180.2, h: 60.1 }, { id: "B", w: 1, h: 1 },
    { id: "Missing", w: 400, h: 300 }, { id: "", w: 400, h: 300 }
  ]);
  assert.equal(prepared, source + '\n  A["<span data-wsv-node=\'A\' style=\'display:block;width:125px;height:33px;\'></span>"]\n  B["<span data-wsv-node=\'B\' style=\'display:block;width:48px;height:20px;\'></span>"]');
});

test("findNodeHost uses scoped IDs, data-id and native diagram selectors without suffix collisions", () => {
  const doc = new TestDocument();
  const svg = new TestElement("svg", doc, { id: "render1" });
  const unrelated = svg.appendChild(new TestElement("g", doc, { id: "other-A", class: "node" }));
  const cases: Array<[string, string, Record<string, string>]> = [
    ["flowchart", "g", { id: "render1-flowchart-A-1", class: "node" }],
    ["graph", "g", { id: "cluster-x", "data-id": "A", class: "cluster" }],
    ["statediagram-v2", "g", { id: "state-A-2" }],
    ["classdiagram", "g", { id: "classId-A-3" }],
    ["erdiagram", "g", { id: "entity-A-4" }],
    ["sequencediagram", "rect", { id: "actor1", name: "A", class: "actor" }],
    ["gantt", "rect", { id: "A", class: "task" }]
  ];
  for (const [type, tag, attrs] of cases) {
    const el = svg.appendChild(new TestElement(tag, doc, attrs));
    assert.equal(f.findNodeHost(svg.dom, "A", type), el.dom, type);
    svg.removeChild(el);
  }
  assert.equal(f.findNodeHost(svg.dom, "A", "flowchart"), null);
  assert.equal(f.findNodeHost(null, "A", "flowchart"), null);
  assert.equal(f.findNodeHost(svg.dom, "", "flowchart"), null);
  const literal = svg.appendChild(new TestElement("g", doc, { id: "A", class: "node" }));
  const later = svg.appendChild(new TestElement("g", doc, { id: "flowchart-A-2", class: "node" }));
  assert.equal(f.findNodeHost(svg.dom, "A", "flowchart"), literal.dom, "first matching host wins");
  assert.notEqual(unrelated, later);
});

test("parseEdgeEndpoints matches IDs longest first with underscores and retains legacy two-part fallback", () => {
  assert.deepEqual(f.parseEdgeEndpoints("L_source_node_target_node_12", ["source", "source_node", "node_target_node", "target_node"]), { from: "source_node", to: "target_node" });
  assert.deepEqual(f.parseEdgeEndpoints("L_A_B_C_0", ["A", "A_B", "B_C", "C"]), { from: "A_B", to: "C" });
  assert.deepEqual(f.parseEdgeEndpoints("L_A_B_3", []), { from: "A", to: "B" });
  for (const input of ["A_B_3", "L_A_B_x", "L_A_B_C_0", "", null]) assert.equal(f.parseEdgeEndpoints(input, ["A", "B"]), null);
});
