export type InstanceStatus =
  "connected" | "disconnected" | "connecting" | "idle";

export interface InstanceInfo {
  /** Disambiguated routing id (project_name + short root hash). Use for links/keys. */
  slug: string;
  project_root: string;
  project_name: string;
  checkout?: "worktree" | "submodule";
  ref?: string;
  owner_root?: string;
  worktrees?: { slug: string; root: string; ref: string; indexed: boolean }[];
  shared_index?: boolean;
  socket_path: string;
  status: InstanceStatus;
  version: string;
  /** Anchor-chain ancestor roots, nearest first. Match against other
   *  instances' project_root to build estate relationships. */
  parents?: string[];
  /** Surveyed child scopes under this root — present even when the child
   *  has no live daemon (read straight from the survey store). */
  subprojects?: SubprojectInfo[];
}

export interface SubprojectInfo {
  name: string;
  /** Relative to the owning instance's project_root. */
  path?: string;
  evidence?: string;
  has_store?: boolean;
}

export interface MemoryItem {
  id: string;
  category: string;
  content: string;
  tags: string[];
  created_at: string;
}

export interface DecisionItem {
  context?: {
    applicability?: string | {
      kind: "project" | "context";
      any_of?: {
        language?: string;
        framework?: string;
        tools?: string[];
        component?: string;
        concern?: string;
        paths?: string[];
      }[];
    };
    supersedes?: string[];
  };
  topic: string;
  decision: string;
  rationale: string;
  details?: string;
  references?: string[];
  decided_by: string;
  /** Injection weight; >= 100 overrides ordinary decisions. */
  precedence?: number;
  created_at: string;
}

export interface TaskItem {
  id: string;
  title: string;
  description?: string;
  status: string;
  claimed_by?: string;
  result?: string;
}

export interface MessageItem {
  id: number;
  from: string;
  to: string;
  content: string;
  type: string;
}

export interface StateItem {
  key: string;
  value: string;
  agent?: string;
}

export interface FindingItem {
  evidence?: string;
  decision?: string;
  id: string;
  analyzer: string;
  severity: string;
  category: string;
  file_path: string;
  line: number;
  title: string;
  accepted: boolean;
}

export interface SurveyItem {
  id: string;
  analyzer: string;
  kind: string;
  name: string;
  file_path: string;
  title: string;
  detail?: string;
  metadata?: Record<string, string>;
}

export interface SurveyGraphNode {
  name: string;
  kind: string;
  file: string;
  line: number;
  endLine?: number;
  lang?: string;
}

export interface SurveyGraphEdge {
  from: string;
  to: string;
  kind: string;
  file: string;
  line: number;
}

export interface CodeSymbolHit {
  name: string;
  kind: string;
  language: string;
  file: string;
  line: number;
  signature: string;
}

export interface TopReferencedSymbol {
  symbol: string;
  count: number;
  kind?: string;
  file?: string;
}

export interface SurveyCallGraph {
  root: string;
  nodes: SurveyGraphNode[];
  edges: SurveyGraphEdge[];
  depth: number;
}

export interface SearchResult {
  instance: string;
  type: string;
  title: string;
  detail: string;
  link?: string;
}

export interface TokenEventItem {
  attrs?: Record<string, string>;
  display_path?: string;
  id: string;
  session_id: string;
  timestamp: string;
  event_type: string;
  tool: string;
  file_path: string;
  tokens: number;
  tokens_saved: number;
  /** 1-based start line within file_path; 0 = no range available. */
  start_line?: number;
  /** 1-based end line (inclusive); 0 = no range. */
  end_line?: number;
}

export interface ObserveEventItem {
  display_path?: string;
  id: string;
  timestamp: string;
  kind: string;
  name: string;
  category?: string;
  subtype?: string;
  duration_ms?: number;
  tokens?: number;
  tokens_saved?: number;
  file_path?: string;
  parent?: string;
  session_id?: string;
  error?: string;
  attrs?: Record<string, string>;
}

export interface TokenQuantity {
  bytes: number;
  estimated_tokens: number;
  events: number;
}
export interface TokenActivityBucket {
  start: string;
  by_stage: Record<string, TokenQuantity>;
  unmeasured: number;
}
export interface TokenWorkQuantity {
  calls: number;
  returned: number;
  reported_errors: number;
  unknown_outcomes: number;
  elapsed_ms: number;
  measured_durations: number;
  missing_durations: number;
  unassigned_sessions: number;
  returned_text: TokenQuantity;
  missing_payload: number;
}
export interface TokenWork extends TokenWorkQuantity {
  version: number;
  by_tool: Record<string, TokenWorkQuantity>;
}
export interface TokenAccounting {
  model_usage?: ModelUsage | null;
  work?: TokenWork | null;
  retrievals?: TokenRetrievals;
  transformations?: TokenTransformations;
  activity?: { interval_seconds: number; buckets: TokenActivityBucket[] };
  version: number;
  estimator: string;
  by_stage: Record<string, TokenQuantity>;
  arguments: TokenQuantity;
  legacy_events: number;
  missing_payload: number;
  missing_identity: number;
}
export interface ModelUsageSource {
  host: string;
  source: string;
  model?: string;
  provider?: string;
  observations: number;
  source_timed: number;
  observed_timed: number;
  counters: Record<string, { tokens: number; observations: number }>;
}
export interface ModelUsage {
  version: number;
  observations: number;
  conflicts: number;
  invalid: number;
  by_source: ModelUsageSource[];
}
export interface RetrievalWindow {
  host: string;
  session_id: string;
  actor_id: string;
  epoch: string;
  first: string;
  last: string;
  boundary: string;
  events: number;
  observed: TokenQuantity;
  unattributed: TokenQuantity;
  reference: TokenQuantity;
  comparison?: TokenChange;
  full_read_events: number;
  search_events: number;
  failed_events: number;
  missing_payload: number;
  clipped: boolean;
  issues: string[];
  sources: { file: string; sha256: string; bytes: number }[];
  steps: {
    id: string;
    invocation_id: string;
    at: string;
    tool: string;
    status: string;
    target?: string;
    text?: TokenQuantity;
  }[];
  steps_limited: boolean;
}
export interface TokenRetrievals {
  windows: RetrievalWindow[];
  windows_limited: boolean;
  unwindowed_events: number;
}
export interface TokenChange {
  before_bytes: number;
  after_bytes: number;
  delta_bytes: number;
  estimated_token_delta: number;
  events: number;
}
export interface TokenTransformations {
  by_stage: Record<string, TokenChange>;
  windows: {
    host: string;
    session_id: string;
    actor_id: string;
    epoch: string;
    stage: string;
    first: string;
    last: string;
    change: TokenChange;
  }[];
  windows_limited: boolean;
  unwindowed_events: number;
  invalid_events: number;
}
export interface TokenStats {
  accounting?: TokenAccounting;
  total_read: number;
  total_saved: number;
  total_written: number;
  total_delivered: number;
  event_count: number;
  by_tool: Record<string, number>;
  calls_by_tool: Record<string, number>;
  saved_by_tool: Record<string, number>;
  by_saving_type: Record<string, number>;
  by_delivery: Record<string, number>;
  sessions: number;
  read_count: number;
  code_tool_count: number;
}

export interface DetailedStatus {
  version: string;
  uptime: string;
  server_running: boolean;
  watcher?: {
    enabled: boolean;
    paths: string[];
    dirs_watched: number;
    debounce: string;
    pending: number;
    subscribers: string[];
  };
  code_indexer?: {
    available: boolean;
    status: string;
    symbols: number;
    references: number;
    files: number;
  };
  findings?: {
    available: boolean;
    total: number;
    by_analyzer: Record<string, number>;
    by_severity: Record<string, number>;
    analyzers: Record<
      string,
      {
        status: string;
        scope: string;
        last_run: string;
        findings: number;
        last_duration: string;
      }
    >;
  };
  survey?: {
    available: boolean;
    total: number;
    by_analyzer: Record<string, number>;
    by_kind: Record<string, number>;
  };
  stores?: Array<{
    name: string;
    path: string;
    size: number;
  }>;
  grammars?: Array<{
    name: string;
    version?: string;
    built_in: boolean;
  }>;
}

export interface InstinctProposedMemory {
  category: string;
  content: string;
  tags?: string[];
  priority?: number;
}

export interface InstinctEvidence {
  observe_event_ids?: string[];
  cross_session_ids?: string[];
  snapshot?: ObserveEventItem[];
}

export type InstinctStatus = "open" | "accepted" | "rejected" | "expired";

export interface InstinctProposalItem {
  id: string;
  shape: string;
  session_id?: string;
  proposed_at: string;
  summary: string;
  status: InstinctStatus;
  rejection_count?: number;
  rejection_reason?: string;
  accepted_memory_id?: string;
  last_reproposal_at?: string;
  expires_at?: string;
  evidence: InstinctEvidence;
  proposed_instinct: InstinctProposedMemory;
}

export interface SwarmAgentItem {
  agent: string;
  parent_session?: string;
  namespace?: string;
  status?: string;
  type?: string;
  started_at?: string;
  halt?: boolean;
  halt_reason?: string;
  paused?: boolean;
  deadline?: string;
}

export interface SwarmTaskUpdate {
  id: string;
  title: string;
  status: string;
  claimed_by?: string;
  parent_session_id?: string;
  worktree?: string;
  result?: string;
  created_at?: string;
  claimed_at?: string;
  completed_at?: string;
}

export interface SwarmMessageUpdate {
  id: number;
  from: string;
  to?: string;
  content: string;
  type?: string;
  priority?: string;
  parent_session_id?: string;
  created_at?: string;
}

export interface SwarmStateUpdate {
  key: string;
  value?: string;
  agent?: string;
  change: "set" | "delete";
  updated_at?: string;
}
