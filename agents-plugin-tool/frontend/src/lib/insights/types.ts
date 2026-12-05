// The /api/insights/overview version-1 contract (insights_overview.go,
// insights_usage.go, insights_projects.go). Nullable fields are null when
// there is no measurement; the page renders them as "—", never zero.

export type Range = "7d" | "30d" | "all";
export type Role = "all" | "lead" | "worker";
export type Tab = "insights" | "gallery" | "viewer";

export interface Span {
  since_ms: number | null;
  until_ms: number | null;
  partial: boolean;
}

export interface Metrics {
  sessions: number;
  inputs: number;
  direct_inputs: number;
  answer_inputs: number;
  voice_inputs: number;
  tool_calls: number;
  tool_failures: number;
  other_tool_calls: number;
  turns: number;
  long_turns: number;
  turn_failures: number;
  compactions: number;
  compaction_failures: number;
  exec_wakes: number;
  exec_failures: number;
  exec_unclassified: number;
  review_pass: number;
  review_needs_fix: number;
  latency: number[];
  lead_sessions: number;
  worker_sessions: number;
  tool_failure_rate: number | null;
  p50_ms: number | null;
  p95_ms: number | null;
  lead_p50_ms: number | null;
  lead_p95_ms: number | null;
  output_tps: number | null;
  interrupt_ratio: number | null;
  compactions_per_session: number | null;
  span: Span;
}

export interface Usage {
  available: boolean;
  scope: string; // "account-wide" | "machine-wide" | "workspace"
  estimate: boolean;
  tokens: number | null;
  input: number | null;
  output: number | null;
  cache_read: number | null;
  cache_write: number | null;
  cache_hit_ratio: number | null;
  estimated_usd: number | null;
  priced_tokens: number;
  unpriced_tokens: number;
  unmatched_model_rows: number;
  span: Span;
  by_workspace: UsageWorkspace[];
}

export interface UsageWorkspace {
  key: string; // "" = unattributed history, never a selector target
  label: string;
  usage: Usage;
}

export interface Tickets {
  idea: number;
  todo: number;
  ready: number;
  done: number;
  dropped: number;
  recent_done: number;
}

export interface GitDay {
  day: string;
  commits: number;
}

export interface Git {
  commits: number;
  reverts: number;
  hotfixes: number;
  reset_backouts: number | null;
  daily: GitDay[];
}

export interface VerdictCounts {
  pass: number;
  needs_fix: number;
  block: number;
}

export interface Project {
  as_of_ms: number | null;
  stale: boolean;
  track: string;
  role_scope: string;
  sources: number;
  tickets: Tickets | null;
  git: Git | null;
  ledger: VerdictCounts | null;
  span: Span;
}

export interface Workspace {
  key: string;
  label: string;
  path: string;
  metrics: Metrics;
  last_activity_ms: number | null;
  project: Project;
}

export interface Day {
  day: string;
  inputs: number;
  turns: number;
  compactions: number;
}

export interface Harness {
  harness: string;
  metrics: Metrics;
  usage: Usage;
  daily: Day[];
}

export interface Tool {
  name: string; // "" = Other / unknown
  calls: number;
  failed: number;
  unattributed_failures: number;
  failure_rate: number | null;
}

export interface Verdicts {
  reviewer: VerdictCounts;
  ledger: VerdictCounts | null;
  total: VerdictCounts;
}

export interface Friction {
  kind: string;
  keyword: string;
  count: number | null;
  capped: boolean;
}

export interface Sync {
  last_sync_ms: number;
  entries: number;
  sessions_covered: number;
  sessions_known: number;
}

export interface Overview {
  version: number;
  range: Range;
  role: Role;
  workspace: string;
  since_ms: number;
  until_ms: number;
  timezone: string;
  sync: Sync;
  coverage_facts: string[];
  harness_attribution: string;
  tool_role_scope: string;
  metrics: Metrics;
  usage: Usage;
  workspaces: Workspace[];
  harnesses: Harness[];
  hours: number[];
  days: Day[];
  tools: Tool[];
  failure_hotspots: Tool[];
  projects: Project;
  verdicts: Verdicts;
  friction: Friction[];
  refresh_pending: boolean;
}

// The static report routes (insights_reports_contract.go): the gallery's
// RAM-only index rows and a generation job's status.

export type Preset = "personal_full" | "shareable";
export type Variant = "full" | "shareable";

export interface ReportTile {
  metric_key: string;
  label: string;
  value: string;
}

export interface ReportTokens {
  input: number;
  output: number;
  cache_read: number;
  cache_write: number;
}

export interface Report {
  id: string;
  title: string;
  created_ms: number;
  range: string;
  scope_label: string;
  workspace_keys: string[];
  preset: string;
  llm: boolean;
  harness: string;
  model: string;
  tokens: ReportTokens | null;
  persona: string;
  teaser: string;
  metrics: ReportTile[];
  size: number;
  sha256: string;
  schema_version: number;
}

// GET /api/insights/llm/options: the harnesses whose medium slot the daemon
// can call, its default pick, and a planning estimate for the scope.
export interface LLMHarness {
  id: string;
  label: string;
  model: string;
  effort: string;
}

export interface LLMEstimate {
  input_tokens: number;
  output_cap_tokens: number;
  seconds: number;
}

export interface LLMOptions {
  harnesses: LLMHarness[];
  default: string;
  estimate: LLMEstimate;
}

export type JobStatus = "queued" | "running" | "failed" | "done";

export interface Job {
  job_id: string;
  status: JobStatus;
  reason?: string;
  report_id?: string;
}

// Translate looks a key up in the page's inlined table and fills {0}, {1}…
export type Translate = (key: string, ...args: (string | number)[]) => string;
