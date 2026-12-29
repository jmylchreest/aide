/**
 * Minimal structural types for the OpenCode V2 plugin API (`@opencode/plugin`
 * 2.4.x) — only what aide uses. Hand-written so the plugin has no runtime or
 * type dependency on @opencode/*; shapes verified against live payloads in
 * src/test/fixtures/opencode/v2/.
 */

export interface V2Disposable {
  dispose(): Promise<void>;
}

export type V2Hook<E> = (e: E) => void | Promise<void>;

export interface V2SystemPart {
  type: string;
  text?: string;
  [k: string]: unknown;
}

interface V2Prompt {
  text: string;
  files?: { uri: string }[];
  agents?: { name: string }[];
  skills?: { id: string; name: string }[];
}

export interface V2SessionPrompt {
  readonly sessionID: string;
  readonly messageID: string;
  prompt: V2Prompt;
  metadata?: Record<string, unknown>;
  delivery?: string;
}

export interface V2MessagePart {
  type: string;
  text?: string;
  /** Tool-result parts carry the call ID aide keys its annotations by. */
  id?: string;
  result?: { type?: string; value?: unknown; [k: string]: unknown };
  [k: string]: unknown;
}

export interface V2Message {
  id?: string;
  role?: string;
  content?: string | V2MessagePart[];
  [k: string]: unknown;
}

export interface V2SessionContext {
  readonly sessionID: string;
  readonly agent?: string;
  system: V2SystemPart[];
  /**
   * Messages assembled for this one model call. Edits reach the model and are
   * never persisted, so they stay out of the user's transcript.
   */
  messages?: V2Message[];
}

export interface V2SessionIdle {
  readonly sessionID: string;
  readonly background: ReadonlyArray<{ kind: string; sessionID: string }>;
}

export interface V2ToolBefore {
  tool: string;
  readonly sessionID: string;
  readonly id: string;
  readonly agent?: string;
  input: unknown;
}

export type V2ToolAfter = {
  readonly tool: string;
  readonly sessionID: string;
  readonly id: string;
  readonly input: unknown;
} & (
  | {
      readonly status: "completed";
      result: {
        output?: unknown;
        content?: Array<{ type: string; text?: string; [k: string]: unknown }>;
        metadata?: Record<string, unknown>;
      };
    }
  | { readonly status: "error"; error: { message?: string; _tag?: string } }
);

export interface V2PermissionEvaluate {
  readonly sessionID: string;
  readonly agent?: string;
  readonly action: string;
  readonly resources: readonly string[];
  effect: "allow" | "deny" | "ask";
}

export interface V2ShellCreate {
  readonly command: string;
  readonly cwd: string;
  env: Record<string, string | undefined>;
}

export interface V2CommandInvocation {
  readonly sessionID: string;
  readonly prompt: V2Prompt;
  readonly delivery?: string;
}

export interface V2CommandEditor {
  add(def: {
    name: string;
    description?: string;
    execute: (input: V2CommandInvocation) => Promise<void>;
  }): void;
}

export interface V2SkillInfo {
  id: string;
  name: string;
  description?: string;
  path: string;
  content: string;
}

export interface V2SkillEditor {
  list(): readonly V2SkillInfo[];
  get(id: string): V2SkillInfo | undefined;
  add(skill: V2SkillInfo): void;
}

export interface V2Event {
  type: string;
  data?: Record<string, unknown>;
  [k: string]: unknown;
}

export interface V2Context {
  readonly app?: { name: string; version: string };
  readonly location: {
    directory: string;
    project?: { id?: string; directory?: string; canonical?: string };
  };
  readonly session: {
    hook(name: "prompt", fn: V2Hook<V2SessionPrompt>): Promise<V2Disposable>;
    hook(name: "context" | "compaction", fn: V2Hook<V2SessionContext>): Promise<V2Disposable>;
    hook(name: "experimental.idle", fn: V2Hook<V2SessionIdle>): Promise<V2Disposable>;
    synthetic(input: {
      sessionID: string;
      text: string;
      delivery?: string;
      description?: string;
    }): Promise<unknown>;
    prompt(input: V2Prompt & {
      sessionID: string;
      delivery?: string;
      metadata?: Record<string, unknown>;
    }): Promise<unknown>;
  };
  readonly tool: {
    hook(name: "execute.before", fn: V2Hook<V2ToolBefore>): Promise<V2Disposable>;
    hook(name: "execute.after", fn: V2Hook<V2ToolAfter>): Promise<V2Disposable>;
  };
  readonly permission: {
    hook(name: "evaluate", fn: V2Hook<V2PermissionEvaluate>): Promise<V2Disposable>;
  };
  readonly shell: {
    hook(name: "create.before", fn: V2Hook<V2ShellCreate>): Promise<V2Disposable>;
  };
  readonly command: {
    transform(fn: (ed: V2CommandEditor) => void): Promise<V2Disposable>;
  };
  readonly skill: {
    transform(fn: (ed: V2SkillEditor) => void): Promise<V2Disposable>;
  };
  readonly event: {
    subscribe(opts?: { signal?: AbortSignal }): AsyncIterable<V2Event>;
  };
}
