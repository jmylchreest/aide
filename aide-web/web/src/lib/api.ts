import type {
  InstanceInfo,
  MemoryItem,
  DecisionItem,
  TaskItem,
  MessageItem,
  StateItem,
  FindingItem,
  SurveyItem,
  SurveyCallGraph,
  TopReferencedSymbol,
  CodeSymbolHit,
  SearchResult,
  DetailedStatus,
  TokenEventItem,
  TokenStats,
  ObserveEventItem,
  InstinctProposalItem,
  InstinctStatus,
  SwarmAgentItem,
} from "./types";

const BASE = "/api";

async function get<T>(path: string, params?: Record<string, string>): Promise<T> {
  const url = new URL(path, window.location.origin);
  if (params) {
    Object.entries(params).forEach(([k, v]) => {
      if (v) url.searchParams.set(k, v);
    });
  }
  const res = await fetch(url.toString());
  if (!res.ok) {
    throw new Error(`API ${res.status}: ${res.statusText}`);
  }
  return res.json();
}

async function post(path: string, body: unknown): Promise<void> {
  const res = await fetch(new URL(path, window.location.origin).toString(), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    throw new Error(`API ${res.status}: ${res.statusText}`);
  }
}

async function postJson<T>(path: string, body?: unknown): Promise<T> {
  const res = await fetch(new URL(path, window.location.origin).toString(), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) {
    throw new Error(`API ${res.status}: ${res.statusText}`);
  }
  return res.json();
}

async function del(path: string): Promise<void> {
  const res = await fetch(new URL(path, window.location.origin).toString(), {
    method: "DELETE",
  });
  if (!res.ok) {
    throw new Error(`API ${res.status}: ${res.statusText}`);
  }
}

export const api = {
  getVersion: () =>
    get<{ version: string }>(`${BASE}/version`).then((r) => r.version),

  listInstances: () =>
    get<{ instances: InstanceInfo[] }>(`${BASE}/instances`).then(
      (r) => r.instances ?? []
    ),

  deleteInstance: (project: string) =>
    del(`${BASE}/instances/${encodeURIComponent(project)}`),

  getStatus: (project: string) =>
    get<{ status: string; version?: string }>(
      `${BASE}/instances/${encodeURIComponent(project)}/status`
    ),

  getDetailedStatus: (project: string) =>
    get<DetailedStatus>(
      `${BASE}/instances/${encodeURIComponent(project)}/status/detailed`
    ),

  listMemories: (project: string, category?: string) =>
    get<{ memories: MemoryItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/memories`,
      category ? { category } : undefined
    ).then((r) => r.memories ?? []),

  getMemory: (project: string, id: string) =>
    get<{ memory: MemoryItem }>(
      `${BASE}/instances/${encodeURIComponent(project)}/memories/${encodeURIComponent(id)}`
    ).then((r) => r.memory),

  createMemory: (project: string, data: { category: string; content: string; tags?: string[] }) =>
    post(`${BASE}/instances/${encodeURIComponent(project)}/memories`, data),

  deleteMemory: (project: string, id: string) =>
    del(`${BASE}/instances/${encodeURIComponent(project)}/memories/${encodeURIComponent(id)}`),

  listDecisions: (project: string) =>
    get<{ decisions: DecisionItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/decisions`
    ).then((r) => r.decisions ?? []),

  createDecision: (project: string, data: { topic: string; decision: string; rationale?: string; details?: string; references?: string[]; decided_by?: string; precedence?: number }) =>
    post(`${BASE}/instances/${encodeURIComponent(project)}/decisions`, data),

  deleteDecision: (project: string, topic: string) =>
    del(`${BASE}/instances/${encodeURIComponent(project)}/decisions/${encodeURIComponent(topic)}`),

  listTasks: (project: string, status?: string) =>
    get<{ tasks: TaskItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/tasks`,
      status ? { status } : undefined
    ).then((r) => r.tasks ?? []),

  createTask: (project: string, data: { title: string; description?: string }) =>
    post(`${BASE}/instances/${encodeURIComponent(project)}/tasks`, data),

  deleteTask: (project: string, id: string) =>
    del(`${BASE}/instances/${encodeURIComponent(project)}/tasks/${encodeURIComponent(id)}`),

  listMessages: (project: string, agent?: string) =>
    get<{ messages: MessageItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/messages`,
      agent ? { agent } : undefined
    ).then((r) => r.messages ?? []),

  listState: (project: string, agent?: string) =>
    get<{ states: StateItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/state`,
      agent ? { agent } : undefined
    ).then((r) => r.states ?? []),

  deleteState: (project: string, key: string) =>
    del(`${BASE}/instances/${encodeURIComponent(project)}/state/${encodeURIComponent(key)}`),

  acceptFindings: (project: string, ids: string[]) =>
    post(`${BASE}/instances/${encodeURIComponent(project)}/findings/accept`, { ids }),

  listFindings: (project: string, analyzer?: string, severity?: string, includeAccepted = false, id?: string) =>
    get<{ findings: FindingItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/findings`,
      { ...(id && { id }), ...(analyzer && { analyzer }), ...(severity && { severity }), ...(includeAccepted && { include_accepted: "true" }) }
    ).then((r) => r.findings ?? []),

  codeTopReferences: (project: string, limit = 10, kind = "function") =>
    get<{ symbols: TopReferencedSymbol[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/code/top-references`,
      { limit: String(limit), kind }
    ).then((r) => r.symbols ?? []),

  // Send filters with the query so the daemon applies them before ranking.
  codeSearchSymbols: (project: string, q: string, kind = "", language = "") =>
    get<{ symbols: CodeSymbolHit[] }>(
      `/instances/${encodeURIComponent(project)}/code/search.json`,
      { q, kind, language }
    ).then((r) => r.symbols ?? []),

  surveyGraph: (
    project: string,
    symbol: string,
    direction = "both",
    maxDepth = 1,
    maxNodes = 80,
    origin?: { file: string; line: number },
  ) =>
    get<SurveyCallGraph>(
      `${BASE}/instances/${encodeURIComponent(project)}/survey/graph`,
      {
        symbol,
        direction,
        max_depth: String(maxDepth),
        max_nodes: String(maxNodes),
        ...(origin && { file: origin.file, line: String(origin.line) }),
      },
    ),

  refreshSurvey: (project: string) =>
    postJson<{ ref: string }>(`${BASE}/instances/${encodeURIComponent(project)}/survey/refresh`),
  listSurvey: (project: string, {
    analyzer, kind, limit = 5000, id,
  }: { analyzer?: string; kind?: string; limit?: number; id?: string } = {}) =>
    get<{ entries: SurveyItem[]; head: string }>(
      `${BASE}/instances/${encodeURIComponent(project)}/survey`,
      { limit: String(limit), ...(id && { id }), ...(analyzer && { analyzer }), ...(kind && { kind }) }
    ).then((r) => ({ head: r.head, entries: r.entries ?? [] })),

  getTokenStats: (project: string, session?: string, since?: string, until?: string) =>
    get<TokenStats>(
      `${BASE}/instances/${encodeURIComponent(project)}/tokens/stats`,
      { ...(session && { session }), ...(since && { since }), ...(until && { until }) },
    ),

  listTokenEvents: (project: string, session?: string, limit?: number, since?: string, until?: string) =>
    get<{ events: TokenEventItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/tokens/events`,
      { ...(session && { session }), ...(limit && { limit: String(limit) }), ...(since && { since }), ...(until && { until }) },
    ).then((r) => r.events ?? []),

  listObserveEvents: (
    project: string,
    filters: {
      kind?: string;
      name?: string;
      category?: string;
      session?: string;
      limit?: number;
      since?: string;
      until?: string;
    } = {},
  ) =>
    get<{ events: ObserveEventItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/observe/events`,
      {
        ...(filters.kind && { kind: filters.kind }),
        ...(filters.name && { name: filters.name }),
        ...(filters.category && { category: filters.category }),
        ...(filters.session && { session: filters.session }),
        ...(filters.limit && { limit: String(filters.limit) }),
        ...(filters.since && { since: filters.since }),
        ...(filters.until && { until: filters.until }),
      },
    ).then((r) => r.events ?? []),

  observeWatchUrl: (
    project: string,
    filters: {
      kind?: string;
      category?: string;
      session?: string;
      since_id?: string;
    } = {},
  ) => {
    const url = new URL(
      `${BASE}/instances/${encodeURIComponent(project)}/observe/watch`,
      window.location.origin,
    );
    Object.entries(filters).forEach(([k, v]) => {
      if (v) url.searchParams.set(k, v);
    });
    return url.toString();
  },

  listInstinctProposals: (
    project: string,
    filters: { status?: InstinctStatus | ""; shape?: string; session?: string; limit?: number } = {},
  ) =>
    get<{ proposals: InstinctProposalItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/instincts`,
      {
        ...(filters.status && { status: filters.status }),
        ...(filters.shape && { shape: filters.shape }),
        ...(filters.session && { session: filters.session }),
        ...(filters.limit && { limit: String(filters.limit) }),
      },
    ).then((r) => r.proposals ?? []),

  getInstinctProposal: (project: string, id: string) =>
    get<InstinctProposalItem>(
      `${BASE}/instances/${encodeURIComponent(project)}/instincts/${encodeURIComponent(id)}`,
    ),

  acceptInstinctProposal: (project: string, id: string, contentOverride?: string) =>
    postJson<{ proposal_id: string; memory_id?: string; status: string }>(
      `${BASE}/instances/${encodeURIComponent(project)}/instincts/${encodeURIComponent(id)}/accept`,
      contentOverride ? { content_override: contentOverride } : {},
    ),

  rejectInstinctProposal: (project: string, id: string, reason?: string) =>
    postJson<{ proposal_id: string; status: string; rejection_count: number }>(
      `${BASE}/instances/${encodeURIComponent(project)}/instincts/${encodeURIComponent(id)}/reject`,
      reason ? { reason } : {},
    ),

  instinctWatchUrl: (
    project: string,
    filters: { status?: InstinctStatus | ""; shape?: string; session?: string; since_id?: string } = {},
  ) => {
    const url = new URL(
      `${BASE}/instances/${encodeURIComponent(project)}/instincts/watch`,
      window.location.origin,
    );
    Object.entries(filters).forEach(([k, v]) => {
      if (v) url.searchParams.set(k, v);
    });
    return url.toString();
  },

  search: (query: string) =>
    get<{ results: SearchResult[] | null; connected: number; unavailable?: string[] }>(
      `${BASE}/search`, { q: query }
    ),

  readFile: (project: string, path: string) =>
    get<{ path: string; content: string; language: string; lines: number }>(
      `${BASE}/instances/${encodeURIComponent(project)}/code/file`,
      { path }
    ),

  runCodeIndex: (project: string) =>
    postJson<{ files_indexed: number; symbols_indexed: number; files_skipped: number }>(
      `${BASE}/instances/${encodeURIComponent(project)}/code/index`
    ),

  swarmIntegration: (project: string, session: string) =>
    get<import("./swarm").Integration>(
      `${BASE}/instances/${encodeURIComponent(project)}/swarm/integration`, { session },
    ),

  listSwarmAgents: (project: string, parentSession?: string, includeStale = false) =>
    get<{ agents: SwarmAgentItem[] }>(
      `${BASE}/instances/${encodeURIComponent(project)}/swarm/agents`,
      {
        ...(parentSession ? { parent_session: parentSession } : {}),
        ...(includeStale ? { include_stale: "1" } : {}),
      },
    ).then((r) => r.agents ?? []),

  swarmTasksWatchUrl: (
    project: string,
    filters: { parent_session?: string; status?: string } = {},
  ) => {
    const url = new URL(
      `${BASE}/instances/${encodeURIComponent(project)}/swarm/tasks/watch`,
      window.location.origin,
    );
    Object.entries(filters).forEach(([k, v]) => {
      if (v) url.searchParams.set(k, v);
    });
    return url.toString();
  },

  swarmMessagesWatchUrl: (
    project: string,
    filters: { parent_session?: string; agent?: string; priority?: string } = {},
  ) => {
    const url = new URL(
      `${BASE}/instances/${encodeURIComponent(project)}/swarm/messages/watch`,
      window.location.origin,
    );
    Object.entries(filters).forEach(([k, v]) => {
      if (v) url.searchParams.set(k, v);
    });
    return url.toString();
  },

  swarmStateWatchUrl: (
    project: string,
    filters: { agent?: string; key_prefix?: string } = {},
  ) => {
    const url = new URL(
      `${BASE}/instances/${encodeURIComponent(project)}/swarm/state/watch`,
      window.location.origin,
    );
    Object.entries(filters).forEach(([k, v]) => {
      if (v) url.searchParams.set(k, v);
    });
    return url.toString();
  },

  agentControl: (
    project: string,
    body: { agent: string; action: "halt" | "pause" | "resume" | "deadline"; reason?: string; duration?: string },
  ) =>
    post(
      `${BASE}/instances/${encodeURIComponent(project)}/swarm/agent/control`,
      body,
    ),
};
