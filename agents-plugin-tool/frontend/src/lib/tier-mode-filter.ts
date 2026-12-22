// Pure Tier Routing workflow-mode filter helpers shared by Settings
// (/settings?section=tier_routing) and Tutorial Hub Chapter 4 via
// window.WsWorkflowModeUI. Never mutates the canonical daemon view or routing
// drafts.

export type TierModeFilter = "vanilla" | "wsflow" | "all";

export const TIER_MODE_FILTERS: readonly TierModeFilter[] = ["vanilla", "wsflow", "all"];

export interface TierModeSnapshotLike {
  global_workflow_mode?: { configured_mode?: string | null } | null;
  workspace_workflow_mode?: {
    configured_mode?: string | null;
    effective_mode?: string | null;
  } | null;
}

export interface TierModeNodeLike {
  name: string;
  kind?: string;
  modes?: readonly string[] | null;
  inbound?: readonly string[] | null;
}

export interface TierModeViewLike<TNode extends TierModeNodeLike = TierModeNodeLike> {
  nodes?: readonly TNode[] | null;
}

export interface TierModeRoleCounts {
  vanilla: number;
  wsflow: number;
  all: number;
}

export interface TierFocusLike {
  type?: string;
  name?: string;
  owner?: string;
  key?: string;
  id?: string;
  dest?: string;
}

const DEFAULT_FILTER: TierModeFilter = "wsflow";

function cleanMode(value: unknown): string {
  return typeof value === "string" ? value.trim().toLowerCase() : "";
}

export function normalizeTierModeFilter(
  value: unknown,
  fallback: TierModeFilter = DEFAULT_FILTER,
): TierModeFilter {
  const mode = cleanMode(value);
  if (mode === "vanilla" || mode === "wsflow" || mode === "all") return mode;
  return fallback;
}

export function defaultTierModeFilter(
  snapshot: TierModeSnapshotLike | null | undefined,
): TierModeFilter {
  const ws = snapshot?.workspace_workflow_mode;
  const eff = cleanMode(ws?.effective_mode);
  if (eff === "vanilla") return "vanilla";
  if (eff === "wsflow") return "wsflow";
  const wsCfg = cleanMode(ws?.configured_mode);
  if (wsCfg === "vanilla") return "vanilla";
  if (wsCfg === "wsflow") return "wsflow";
  const globCfg = cleanMode(snapshot?.global_workflow_mode?.configured_mode);
  if (globCfg === "vanilla") return "vanilla";
  return DEFAULT_FILTER;
}

// Packaged role nodes expose additive node.modes from the daemon. Missing or
// empty modes default to ["wsflow"] so older daemons and untagged SW roles
// remain under wsflow. Groups and user-defined nodes are unrestricted ([]).
export function effectiveNodeModes(node: TierModeNodeLike | null | undefined): string[] {
  if (!node || node.kind !== "role") return [];
  if (!Array.isArray(node.modes) || node.modes.length === 0) return [DEFAULT_FILTER];
  const out: string[] = [];
  for (const raw of node.modes) {
    const mode = cleanMode(raw);
    if (mode && !out.includes(mode)) out.push(mode);
  }
  return out.length > 0 ? out : [DEFAULT_FILTER];
}

export function isTierNodeVisible(
  node: TierModeNodeLike | null | undefined,
  filter: TierModeFilter,
): boolean {
  if (!node) return false;
  const active = normalizeTierModeFilter(filter);
  if (active === "all") return true;
  if (node.kind === "user") return true;
  if (node.kind !== "role") {
    // Built-in groups carry nil/empty modes in the daemon DTO (unrestricted).
    // If a future daemon tags a group with explicit modes, honor them.
    if (Array.isArray(node.modes) && node.modes.length > 0) {
      return node.modes.some((raw) => cleanMode(raw) === active);
    }
    return true;
  }
  return effectiveNodeModes(node).includes(active);
}

export function filterTierRoutingNodes<TNode extends TierModeNodeLike>(
  nodes: readonly TNode[] | null | undefined,
  filter: TierModeFilter,
): TNode[] {
  if (!Array.isArray(nodes) || nodes.length === 0) return [];
  const active = normalizeTierModeFilter(filter);
  if (active === "all") return nodes.slice();
  return nodes.filter((node) => isTierNodeVisible(node, active));
}

export function filterTierRoutingView<
  TNode extends TierModeNodeLike,
  TView extends TierModeViewLike<TNode>,
>(view: TView | null | undefined, filter: TierModeFilter): TView | null {
  if (!view) return null;
  const active = normalizeTierModeFilter(filter);
  const visibleNodes = filterTierRoutingNodes(view.nodes, active);
  if (active === "all") {
    return {
      ...view,
      nodes: visibleNodes,
    };
  }
  const visibleNames = new Set(visibleNodes.map((node) => node.name));
  const projectedNodes = visibleNodes.map((node) => {
    if (!Array.isArray(node.inbound)) return node;
    return {
      ...node,
      inbound: node.inbound.filter((src) => visibleNames.has(src)),
    };
  });
  return {
    ...view,
    nodes: projectedNodes,
  };
}

export function countTierRolesByMode(
  nodes: readonly TierModeNodeLike[] | null | undefined,
): TierModeRoleCounts {
  const counts: TierModeRoleCounts = { vanilla: 0, wsflow: 0, all: 0 };
  if (!Array.isArray(nodes)) return counts;
  for (const node of nodes) {
    if (!node || node.kind !== "role") continue;
    counts.all++;
    const modes = effectiveNodeModes(node);
    if (modes.includes("vanilla")) counts.vanilla++;
    if (modes.includes("wsflow")) counts.wsflow++;
  }
  return counts;
}

export function isTierNodeVisibleInView(
  view: TierModeViewLike | null | undefined,
  name: string,
  filter: TierModeFilter,
): boolean {
  if (!view || !Array.isArray(view.nodes) || !name) return false;
  const node = view.nodes.find((n) => n && n.name === name);
  return isTierNodeVisible(node, filter);
}

// Checks whether an edge key ("<sourceNode>><targetId>><selector>") references
// only visible nodes so switching mode filters clears pinned/hovered hidden
// edges without leaving stale traces or highlights.
export function isTierEdgeKeyVisible(
  view: TierModeViewLike | null | undefined,
  edgeKey: string,
  filter: TierModeFilter,
): boolean {
  if (!view || !edgeKey) return false;
  const parts = String(edgeKey).split(">");
  if (parts.length < 2) return false;
  const sourceName = parts[0];
  const targetId = parts[1];
  if (!sourceName || !targetId) return false;
  if (!isTierNodeVisibleInView(view, sourceName, filter)) return false;
  if (targetId.startsWith("n:")) {
    return isTierNodeVisibleInView(view, targetId.slice(2), filter);
  }
  return true;
}

export function isTierFocusVisible(
  view: TierModeViewLike | null | undefined,
  focus: TierFocusLike | null | undefined,
  filter: TierModeFilter,
): boolean {
  if (!focus) return false;
  if (focus.type === "node") {
    return Boolean(focus.name && isTierNodeVisibleInView(view, focus.name, filter));
  }
  if (focus.type === "pin") {
    const owner = focus.owner || "";
    if (owner.startsWith("n:")) {
      return isTierNodeVisibleInView(view, owner.slice(2), filter);
    }
    return true;
  }
  if (focus.type === "edge") {
    return Boolean(focus.key && isTierEdgeKeyVisible(view, focus.key, filter));
  }
  return true;
}
