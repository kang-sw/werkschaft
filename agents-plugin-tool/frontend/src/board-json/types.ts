// Board JSON v1 wire contract (ticket 261210). Mirrors
// internal/wswhiteboard/board_json.go; JSON names are the contract.
//
// Nodes are content-addressed Go-rendered markup. A shell node's HTML holds
// exactly one CHILDREN_MARKER where its ordered children go; a leaf node may
// hold SLOT markers (`<wb-frag data-ref="HASH"></wb-frag>`), each the sole
// child of its host, naming body fragments. Assembling a topic (children and
// slots substituted) reproduces the legacy SSR section bytes without data-th;
// `th` is the legacy data-th, inserted before the section's first '>'.

export const BOARD_JSON_QUERY = "board_json_v1";
export const BOARD_JSON_REV_QUERY = "board_json_rev";
export const BOARD_JSON_SNAPSHOT_EVENT = "board-json-snapshot";
export const BOARD_JSON_DELTA_EVENT = "board-json-delta";
export const BOARD_JSON_REGION = "board-json";
export const BOARD_JSON_REV_PREFIX = "bj1:";
export const CHILDREN_MARKER = "<wb-children></wb-children>";
export const SLOT_OPEN = '<wb-frag data-ref="';
export const SLOT_CLOSE = '"></wb-frag>';

export type ShellKind = "topic" | "stream" | "row" | "fold" | "asks" | "group";
export type LeafKind =
  | "head"
  | "recap"
  | "doc"
  | "gap"
  | "input"
  | "ask"
  | "answer"
  | "entry"
  | "card"
  | "static";
export type NodeKind = ShellKind | LeafKind;

export type FragmentKind =
  | "node"
  | "inline"
  | "block"
  | "panel"
  | "panel_diff"
  | "reply"
  | "framed_doc";

export interface BoardJsonSnapshot {
  rev: string;
  board_shell: BoardShellState;
  topic_order: string[];
  topics: Record<string, TopicProjection>;
  content_dict: Record<string, RenderedFragment>;
}

// Atomic patch against base_rev. topic_order is absent when unchanged.
export interface BoardJsonDelta {
  base_rev: string;
  rev: string;
  board_shell?: BoardShellState;
  topic_order?: string[];
  topic_upserts?: Record<string, TopicDelta>;
  topic_removes?: string[];
  content_dict?: Record<string, RenderedFragment>;
  content_evict?: string[];
}

export interface BoardShellState {
  ref: string;
  mermaid: boolean;
  math: boolean;
  count_policy: number;
  count_acks: number;
  lazy_history: boolean;
}

// A delta upsert replaces the whole topic projection.
export type TopicDelta = TopicProjection;

export interface TopicProjection {
  name: string;
  label: string;
  state: string;
  owner?: string;
  eta?: TopicEtaState;
  waiting_on?: string;
  updated_at: string;
  closed?: boolean;
  headline_ref?: string;
  counts: TopicCounts;
  relations: TopicRelations;
  th: string;
  after: string;
  root: string;
  nodes: Record<string, NodeProjection>;
  entries_order: string[];
  entries: Record<string, EntryProjection>;
  items_order: string[];
  items: Record<string, ItemProjection>;
  settled_items: HistoryItemProjection[];
  pairings: Record<string, ReplyPairFact>;
  lazy_history?: LazyHistoryMeta;
  mermaid?: boolean;
  math?: boolean;
}

export interface NodeProjection {
  kind: NodeKind;
  ref: string;
  // Compound selector for the node's root among its parent's element
  // children (`:scope > ${match}`).
  match: string;
  children?: string[];
  slots?: string[];
}

export interface TopicEtaState {
  minutes?: number;
  started_at?: string;
  due_at?: string;
}

export interface TopicCounts {
  open: number;
  answered: number;
  held: number;
  ack: number;
}

export interface TopicRelations {
  agents: KeyedChip[];
  tickets: KeyedChip[];
  topics: KeyedChip[];
  deps: KeyedChip[];
}

export interface KeyedChip {
  key: string;
  label: string;
  status?: string;
  anchor?: string;
}

export interface EntryProjection {
  node: string;
  kind: string;
  parent?: string;
  fold?: string;
  panel?: string;
  item?: string;
  historical?: boolean;
  current?: boolean;
}

export interface ItemProjection {
  node: string;
  class: string;
  status: string;
  held?: boolean;
  entry?: string;
}

export interface HistoryItemProjection {
  id: string;
  node?: string;
  status: string;
  class: string;
}

export interface ReplyPairFact {
  reply: string;
  panel: string;
  panel_entry: string;
  anchor: string;
}

export interface LazyHistoryMeta {
  gaps: number;
  hidden: number;
  more?: boolean;
}

export interface RenderedFragment {
  hash: string;
  kind: FragmentKind;
  html?: string;
  frame?: FramedDocSpec;
}

export interface FramedDocSpec {
  key: string;
  topic: string;
  entry?: string;
  sandbox: string;
  relay?: string[];
}
