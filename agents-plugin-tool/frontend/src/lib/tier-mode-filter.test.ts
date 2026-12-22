import { test } from "node:test";
import assert from "node:assert/strict";
import {
  TIER_MODE_FILTERS,
  countTierRolesByMode,
  defaultTierModeFilter,
  effectiveNodeModes,
  filterTierRoutingNodes,
  filterTierRoutingView,
  isTierEdgeKeyVisible,
  isTierFocusVisible,
  isTierNodeVisible,
  isTierNodeVisibleInView,
  normalizeTierModeFilter,
} from "./tier-mode-filter.ts";

test("defaultTierModeFilter derives from workspace effective mode with wsflow fallback", () => {
  assert.equal(defaultTierModeFilter(null), "wsflow");
  assert.equal(defaultTierModeFilter({}), "wsflow");
  assert.equal(
    defaultTierModeFilter({
      global_workflow_mode: { configured_mode: "vanilla" },
    }),
    "vanilla",
  );
  assert.equal(
    defaultTierModeFilter({
      global_workflow_mode: { configured_mode: "wsflow" },
      workspace_workflow_mode: { configured_mode: "wsflow", effective_mode: "vanilla" },
    }),
    "vanilla",
  );
  assert.equal(
    defaultTierModeFilter({
      global_workflow_mode: { configured_mode: "vanilla" },
      workspace_workflow_mode: { configured_mode: "wsflow", effective_mode: "wsflow" },
    }),
    "wsflow",
  );
  assert.equal(
    defaultTierModeFilter({
      workspace_workflow_mode: { configured_mode: "vanilla", effective_mode: "" },
    }),
    "vanilla",
  );
});

test("normalizeTierModeFilter validates known modes and falls back safely", () => {
  assert.deepEqual(TIER_MODE_FILTERS, ["vanilla", "wsflow", "all"]);
  assert.equal(normalizeTierModeFilter("VANILLA "), "vanilla");
  assert.equal(normalizeTierModeFilter("wsflow"), "wsflow");
  assert.equal(normalizeTierModeFilter("all"), "all");
  assert.equal(normalizeTierModeFilter("unknown", "vanilla"), "vanilla");
  assert.equal(normalizeTierModeFilter(null), "wsflow");
});

test("effectiveNodeModes defaults missing/empty role modes to wsflow only", () => {
  assert.deepEqual(effectiveNodeModes({ name: "ticket-worker", kind: "role" }), ["wsflow"]);
  assert.deepEqual(effectiveNodeModes({ name: "ticket-worker", kind: "role", modes: [] }), ["wsflow"]);
  assert.deepEqual(effectiveNodeModes({ name: "ticket-worker", kind: "role", modes: ["  "] }), ["wsflow"]);
  assert.deepEqual(
    effectiveNodeModes({ name: "file-editor", kind: "role", modes: ["vanilla", "wsflow", "vanilla"] }),
    ["vanilla", "wsflow"],
  );
  assert.deepEqual(effectiveNodeModes({ name: "my-group", kind: "user" }), []);
  assert.deepEqual(effectiveNodeModes({ name: "explore", kind: "group" }), []);
});

test("filtering keeps custom groups and built-in groups visible, filters roles by mode, and never mutates view", () => {
  const nodes = [
    { name: "explore", kind: "group" },
    { name: "review", kind: "group" },
    { name: "my-custom", kind: "user" },
    { name: "file-editor", kind: "role", modes: ["vanilla", "wsflow"] },
    { name: "ticket-worker", kind: "role", modes: ["wsflow"] },
    { name: "legacy-untagged", kind: "role" },
    { name: "vanilla-only", kind: "role", modes: ["vanilla"] },
  ];
  const view = { nodes, bundles: [{ name: "custom-bundle" }], stored: { nodes: { "ticket-worker": { "*": "codex.*" } } } };

  assert.deepEqual(countTierRolesByMode(nodes), { vanilla: 2, wsflow: 3, all: 4 });

  const vanillaView = filterTierRoutingView(view, "vanilla");
  assert.ok(vanillaView);
  assert.deepEqual(
    vanillaView.nodes.map((n) => n.name),
    ["explore", "review", "my-custom", "file-editor", "vanilla-only"],
  );
  assert.equal(vanillaView.bundles, view.bundles, "custom bundles stay intact");
  assert.equal(view.nodes.length, 7, "canonical view.nodes is never mutated");

  const wsflowNodes = filterTierRoutingNodes(nodes, "wsflow");
  assert.deepEqual(
    wsflowNodes.map((n) => n.name),
    ["explore", "review", "my-custom", "file-editor", "ticket-worker", "legacy-untagged"],
  );

  const allNodes = filterTierRoutingNodes(nodes, "all");
  assert.equal(allNodes.length, 7);
  assert.notEqual(allNodes, nodes, "returns a fresh array copy");
  assert.equal(isTierNodeVisible({ name: "my-custom", kind: "user", modes: ["wsflow"] }, "vanilla"), true);
});

test("visibility helpers detect hidden selected nodes, pins, and edges", () => {
  const view = {
    nodes: [
      { name: "explore", kind: "group" },
      { name: "my-custom", kind: "user" },
      { name: "file-editor", kind: "role", modes: ["vanilla", "wsflow"] },
      { name: "ticket-worker", kind: "role", modes: ["wsflow"] },
    ],
  };

  assert.equal(isTierNodeVisibleInView(view, "ticket-worker", "vanilla"), false);
  assert.equal(isTierNodeVisibleInView(view, "ticket-worker", "wsflow"), true);
  assert.equal(isTierNodeVisibleInView(view, "my-custom", "vanilla"), true);

  assert.equal(isTierEdgeKeyVisible(view, "ticket-worker>n:explore>*", "vanilla"), false);
  assert.equal(isTierEdgeKeyVisible(view, "my-custom>n:ticket-worker>*", "vanilla"), false);
  assert.equal(isTierEdgeKeyVisible(view, "file-editor>n:explore>*", "vanilla"), true);
  assert.equal(isTierEdgeKeyVisible(view, "file-editor>h:codex>*", "vanilla"), true);

  assert.equal(isTierFocusVisible(view, { type: "node", name: "ticket-worker" }, "vanilla"), false);
  assert.equal(isTierFocusVisible(view, { type: "node", name: "file-editor" }, "vanilla"), true);
  assert.equal(isTierFocusVisible(view, { type: "pin", owner: "n:ticket-worker" }, "vanilla"), false);
  assert.equal(isTierFocusVisible(view, { type: "pin", owner: "h:codex" }, "vanilla"), true);
  assert.equal(isTierFocusVisible(view, { type: "edge", key: "ticket-worker>n:explore>*" }, "vanilla"), false);
  assert.equal(isTierFocusVisible(view, { type: "terminal", id: "h:codex" }, "vanilla"), true);
});

test("filterTierRoutingView projects group inbound counts without mutating canonical nodes", () => {
  const exploreGroup = { name: "explore", kind: "group", inbound: ["playbook-explore", "ticket-worker"] };
  const canonicalView: { nodes: Array<{ name: string; kind?: string; modes?: string[]; inbound?: string[] }> } = {
    nodes: [
      exploreGroup,
      { name: "playbook-explore", kind: "role", modes: ["vanilla", "wsflow"] },
      { name: "ticket-worker", kind: "role", modes: ["wsflow"] },
    ],
  };

  const vanillaView = filterTierRoutingView(canonicalView, "vanilla");
  assert.ok(vanillaView);
  const projectedGroup = vanillaView.nodes.find((n) => n.name === "explore");
  assert.deepEqual(projectedGroup?.inbound, ["playbook-explore"]);
  // Canonical view and group object remain completely untouched.
  assert.deepEqual(exploreGroup.inbound, ["playbook-explore", "ticket-worker"]);
  assert.equal(canonicalView.nodes.length, 3);
});
