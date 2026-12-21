# Adding or Upgrading a Harness

AIDE translates host events at the adapter boundary. This register covers the host hook surfaces, maps the events AIDE wires to its handlers, and records the available payloads and instruction-file evidence. The installed host and the AIDE adapter have separate versions. Check both when changing an integration.

The current register is based on [AIDE main at `e640d08`](https://github.com/jmylchreest/aide/tree/e640d08). Both OpenCode adapters are on main. The Loom section describes extensions under development in issue #140.

## Context delivery and cache diagnostics

Use `planSkillInjection` in `src/core/skill-injection.ts` for automatic matches. Claude Code and Codex return its output through `UserPromptSubmit`. OpenCode persists it with the triggering message. Deliver tool advice with the matching result. Keep session-wide system text stable until compaction.

OpenCode reads the current decisions, memories and guidance once per submitted prompt. Its Loom hash covers only part of this data. The first prompt in each window establishes the current set. Subsequent prompts replace or remove individual records by ID. The adapter advances the snapshot after appending the update. Earlier versions remain in stored conversation history. OpenCode claims dependency warnings when it can append them to a successful text result. A retry or the next prompt can deliver pending warnings after an error, missing callback or non-text result.

Each automatic match supplies the full skill on first use. A repeated match in the same context window supplies a short reminder. AIDE compares the skill name, path, description and body. Changed skills, explicit commands and new context windows receive full instructions. When a hook cannot establish an active window it supplies the full skill. OpenCode tracks matches in memory per session. Claude Code and Codex use actor-specific fingerprints because each hook starts a new process.

Inspect `injection_channel` and `injection_reason` on prepared context events alongside `payload_bytes` and `content_boundary`. OpenCode reports `prefix_status` for AIDE system blocks and a zero-based `first_changed_block` when they change. For repeated skills, `suppressed_skill_count` counts the bodies replaced by reminders. Compare these observations with provider usage separately. The adapter sees only its own blocks, and the host may add or transform other content.

## How events flow

```mermaid
flowchart LR
    C["Claude Code hooks"] --> A["Command hook adapter"]
    X["Codex hooks"] --> A
    O["OpenCode hooks"] --> B["Plugin adapter"]
    A --> H["Shared AIDE handlers"]
    B --> H
    A -.-> E["Proposed Loom input: request-scoped loaded paths"]
    B -.-> E
    F["Loom config and files"] --> W["Daemon watch set"]
    W --> S["Loom snapshot"]
    S --> R["Session context"]
    E --> R
    R --> P["Guidance for this request"]
```

## Hook and listener register

### Claude Code and Codex

Claude Code runs the commands in [the Claude plugin manifest](https://github.com/jmylchreest/aide/blob/e640d08/.claude-plugin/plugin.json) with JSON on stdin. Codex's [hook generator](https://github.com/jmylchreest/aide/blob/e640d08/src/cli/codex-config.ts) registers `aide-plugin hook <handler>` commands. Its [dispatcher](https://github.com/jmylchreest/aide/blob/e640d08/src/cli/hook.ts) normalizes known aliases, sets `AIDE_PLATFORM=codex`, and invokes the shared scripts under `src/hooks/`.

Sources by number are **1** Claude Code documentation, **2** Claude Agent SDK type, **3** Codex documentation, **4** Codex source, **5** AIDE registration.

| Host event | Claude Code handlers | Codex handlers | Data and behavior |
| --- | --- | --- | --- |
| `SessionStart`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#sessionstart" aria-label="SessionStart, Claude Code documentation">1</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#sessionstart" aria-label="SessionStart, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L114" aria-label="SessionStart, Codex source">4</a></sup> | `session-start`, `usage-catchup` | Same | Use `session_id`, `cwd`, and available startup and transcript data. Resolve the project, initialize session state, and emit initial context. Usage catch-up reads available transcript usage. |
| `UserPromptSubmit`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#userpromptsubmit" aria-label="UserPromptSubmit, Claude Code documentation">1</a>, <a class="hook-citation" href="https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L424" aria-label="UserPromptSubmit, Claude Agent SDK type">2</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#userpromptsubmit" aria-label="UserPromptSubmit, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L116" aria-label="UserPromptSubmit, Codex source">4</a></sup> | `skill-injector`, `usage-catchup` | Same | Use `prompt`, `session_id`, and `cwd`. Match and emit skills for the current prompt. The prompt text gives no native file inventory. |
| `PreToolUse`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#pretooluse" aria-label="PreToolUse, Claude Code documentation">1</a>, <a class="hook-citation" href="https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L388" aria-label="PreToolUse, Claude Agent SDK type">2</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#pretooluse" aria-label="PreToolUse, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L104" aria-label="PreToolUse, Codex source">4</a></sup> | `tool-tracker`, `write-guard`, `pre-tool-enforcer`, `context-guard`, `search-enrichment`, `agent-signals` | Same except `agent-signals` | Use `tool_name`, `tool_input`, caller identity, and the host's correlation IDs when present. Track calls, enforce write and role policy, and supply applicable context. Return guard decisions in the host's format. |
| `PostToolUse`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#posttooluse" aria-label="PostToolUse, Claude Code documentation">1</a>, <a class="hook-citation" href="https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L397" aria-label="PostToolUse, Claude Agent SDK type">2</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#posttooluse" aria-label="PostToolUse, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L108" aria-label="PostToolUse, Codex source">4</a></sup> | `tool-observe`, `hud-updater`, `comment-checker`, `context-pruning` | Same | Use tool identity, input, and result where available. Observe success, update HUD state, and inspect eligible output. The adapter must check which output changes the host can apply. |
| `PostToolUseFailure`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#posttoolusefailure" aria-label="PostToolUseFailure, Claude Code documentation">1</a>, <a class="hook-citation" href="https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L410" aria-label="PostToolUseFailure, Claude Agent SDK type">2</a>, <a class="hook-citation" href="https://github.com/jmylchreest/aide/blob/e640d08/src/cli/codex-config.ts#L330" aria-label="PostToolUseFailure, AIDE registration">5</a></sup> | `tool-observe` | Generated `tool-observe` registration. The current public Codex hook reference does not list this event. | Keep tool failures linked to the original call when the host emits a failure event. Check delivery against the target Codex version. |
| `SubagentStart`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#subagentstart" aria-label="SubagentStart, Claude Code documentation">1</a>, <a class="hook-citation" href="https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L518" aria-label="SubagentStart, Claude Agent SDK type">2</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#subagentstart" aria-label="SubagentStart, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L118" aria-label="SubagentStart, Codex source">4</a></sup> | `subagent-tracker` | Same | Use the parent session and `agent_id` or role from the host. Track the child and supply its context when supported. |
| `SubagentStop`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#subagentstop" aria-label="SubagentStop, Claude Code documentation">1</a>, <a class="hook-citation" href="https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L485" aria-label="SubagentStop, Claude Agent SDK type">2</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#subagentstop" aria-label="SubagentStop, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L120" aria-label="SubagentStop, Codex source">4</a></sup> | `subagent-tracker` | Unregistered | Claude Code closes child tracking using the child identifier. Codex supports this host event and the current AIDE generator leaves it unregistered. |
| `PreCompact`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#precompact" aria-label="PreCompact, Claude Code documentation">1</a>, <a class="hook-citation" href="https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L501" aria-label="PreCompact, Claude Agent SDK type">2</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#precompact" aria-label="PreCompact, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L110" aria-label="PreCompact, Codex source">4</a></sup> | `pre-compact` | Same | Use the session or actor and compaction trigger when supplied. Save state and suspend context comparisons while compaction is pending. |
| `PostCompact`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#postcompact" aria-label="PostCompact, Claude Code documentation">1</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#postcompact" aria-label="PostCompact, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L112" aria-label="PostCompact, Codex source">4</a></sup> | Unregistered | `post-compact` | Codex confirms the actor's context reset. AIDE only treats a completed compaction as a reset. |
| `Stop`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#stop" aria-label="Stop, Claude Code documentation">1</a>, <a class="hook-citation" href="https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L470" aria-label="Stop, Claude Agent SDK type">2</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#stop" aria-label="Stop, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L122" aria-label="Stop, Codex source">4</a></sup> | `persistence`, `session-summary`, `agent-cleanup`, `reflect` | `persistence`, `session-summary`, `agent-cleanup`, `session-end` | Use stop state and the available transcript. Handle continuation decisions separately from observational work. |
| `SessionEnd`<sup><a class="hook-citation" href="https://code.claude.com/docs/en/hooks#sessionend" aria-label="SessionEnd, Claude Code documentation">1</a>, <a class="hook-citation" href="https://learn.chatgpt.com/docs/hooks#sessionend" aria-label="SessionEnd, Codex documentation">3</a>, <a class="hook-citation" href="https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L828" aria-label="SessionEnd, Codex source">4</a></sup> | `session-end`, `usage-catchup` | Unregistered | End session-scoped state and record final usage where available. The generated Codex config calls its cleanup from `Stop`. |

Common command-hook fields are `hook_event_name`, `session_id`, `cwd`, and, where available, `transcript_path`, `agent_id`, `agent_name`, `permission_mode`, and `tool_use_id`. The [normalizer](https://github.com/jmylchreest/aide/blob/e640d08/src/lib/hook-utils.ts) accepts known camel-case aliases such as `sessionId`, `toolInput`, and `workingDirectory`. Preserve the distinction between the session and a child actor. Use the launch checkout for file and project attribution. Treat missing correlation fields as unknown.

Keep stdout reserved for the host output protocol. Send diagnostics to the AIDE debug log. AIDE's [hook policy](https://github.com/jmylchreest/aide/blob/e640d08/src/lib/hook-policy.ts) identifies observational handlers that can run in the background. Guard and context handlers need the host's synchronous response boundary. Consult the host's schemas for allowed outputs and differences between the CLI, managed app server, and IDE. [Claude Code hooks](https://code.claude.com/docs/en/hooks) · [Codex hooks](https://learn.chatgpt.com/docs/hooks)

#### Additional Claude Code command hooks

The following public command-hook events have no AIDE registration on main. The payload descriptions identify what an adapter could consume. The [Claude Code event reference](https://code.claude.com/docs/en/hooks#hook-events) defines their full schemas and response rules.

| Host events | Information available |
| --- | --- |
| [`Setup`](https://code.claude.com/docs/en/hooks#setup) | Initialization or maintenance trigger for an explicitly requested setup run. |
| [`InstructionsLoaded`](https://code.claude.com/docs/en/hooks#instructionsloaded) | The loaded instruction file, its scope, and the load reason. See [Loaded instruction evidence](#loaded-instruction-evidence). |
| [`UserPromptExpansion`](https://code.claude.com/docs/en/hooks#userpromptexpansion), [`PreSkillShellCommand`](https://code.claude.com/docs/en/hooks#preskillshellcommand) | Expansion of a typed command or a skill's embedded shell invocation before execution. |
| [`PermissionRequest`](https://code.claude.com/docs/en/hooks#permissionrequest) · [Claude SDK type](https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L526), [`PermissionDenied`](https://code.claude.com/docs/en/hooks#permissiondenied) | Permission request details or an auto-mode denial. Use the distinct host policies and response schemas. |
| [`PostToolBatch`](https://code.claude.com/docs/en/hooks#posttoolbatch) | Correlation and outcomes for a resolved batch of tool calls. |
| [`Notification`](https://code.claude.com/docs/en/hooks#notification) · [Claude SDK type](https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L509), [`MessageDisplay`](https://code.claude.com/docs/en/hooks#messagedisplay) | A host notification or streamed display text. Display transformations do not establish model-visible instructions. |
| [`TaskCreated`](https://code.claude.com/docs/en/hooks#taskcreated), [`TaskCompleted`](https://code.claude.com/docs/en/hooks#taskcompleted), [`TeammateIdle`](https://code.claude.com/docs/en/hooks#teammateidle) | Host task and teammate lifecycle information. |
| [`StopFailure`](https://code.claude.com/docs/en/hooks#stopfailure) | A turn that ended after a host or API failure. |
| [`ConfigChange`](https://code.claude.com/docs/en/hooks#configchange), [`CwdChanged`](https://code.claude.com/docs/en/hooks#cwdchanged), [`DirectoryAdded`](https://code.claude.com/docs/en/hooks#directoryadded), [`FileChanged`](https://code.claude.com/docs/en/hooks#filechanged) | Configuration, working directory, added directory, or watched file changes. These can invalidate earlier evidence. |
| [`WorktreeCreate`](https://code.claude.com/docs/en/hooks#worktreecreate), [`WorktreeRemove`](https://code.claude.com/docs/en/hooks#worktreeremove) | Host worktree creation and removal. Creation can be delegated to a hook using the host worktree response. |
| [`PostCompact`](https://code.claude.com/docs/en/hooks#postcompact) | Completion of context compaction. |
| [`PreModelSwitch`](https://code.claude.com/docs/en/hooks#premodelswitch), [`PostModelSwitch`](https://code.claude.com/docs/en/hooks#postmodelswitch) | A requested model change or the new selected model. |
| [`Elicitation`](https://code.claude.com/docs/en/hooks#elicitation), [`ElicitationResult`](https://code.claude.com/docs/en/hooks#elicitationresult) | An MCP request for user input or the corresponding result. |

Claude Code also exposes [in-process mod events](https://code.claude.com/docs/en/plugins/mods/events) with a separate runtime API. AIDE currently uses the command-hook manifest. The public [Claude Agent SDK hook types](https://github.com/anthropics/claude-agent-sdk-python/blob/57b4e4bec917aa2f040e0c4d904b121759abe55e/src/claude_agent_sdk/types.py#L324) describe the subset available to Python SDK clients.

#### Additional Codex hooks

The public Codex hook reference also documents these events with no current AIDE registration. `SubagentStop` and `SessionEnd` are in the main matrix. Host availability can vary by installed version. [Codex hook reference](https://learn.chatgpt.com/docs/hooks)

| Host events | Information available |
| --- | --- |
| [`PermissionRequest`](https://learn.chatgpt.com/docs/hooks#permissionrequest) ([source](https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L106)) | Tool identity, arguments, and permission request context. |
| [`Interrupt`](https://learn.chatgpt.com/docs/hooks#interrupt) ([source](https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/schema.rs#L124)) | An active main-thread interruption with its turn identity. |
| [`PreModelRequest`](https://learn.chatgpt.com/docs/hooks#premodelrequest-and-postmodelrequest) ([source](https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/events/model_request.rs#L25)), [`PostModelRequest`](https://learn.chatgpt.com/docs/hooks#premodelrequest-and-postmodelrequest) ([source](https://github.com/openai/codex/blob/34368316335c814f682414747902b8c30ecb27f4/codex-rs/hooks/src/events/model_request.rs#L26)) | Diagnostic events per request attempt. They expose request identity and model information. The post event adds outcome and any reported usage. Their output cannot amend the model request, and the payload gives no instruction-file paths. |

### OpenCode V1

The [OpenCode V1 adapter](https://github.com/jmylchreest/aide/blob/e640d08/src/opencode/v1.ts) registers plugin callbacks. It keeps the host session identifier and location and translates the payload into AIDE's shared behavior. Hook and event names below link to the V1 SDK declarations. [V1 plugin documentation](https://opencode.ai/v1/docs/plugins/#events)

| OpenCode hook or event | AIDE listener | Data and behavior |
| --- | --- | --- |
| [`config`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L225) | `registerCommands` | Register AIDE commands and skill discovery paths in the host config. |
| [`chat.params`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L247) | `sessionAgent` | Record the session’s agent for role-based tool checks. |
| [`command.execute.before`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L262) | `activateSkill` | Use command name, arguments, and session ID to prepare a skill invocation. |
| event [`session.created`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L563) | `sessionStarted` | Use `properties.info.id`; initialize session tracking and prepare welcome context. |
| event [`session.compacted`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L483) | `compacted` | Use the session ID to confirm that compaction completed. |
| event [`session.idle`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L476) | `persistenceReason`, `sessionStopped` | Re-prompt an idle session when persistence requires it, then queue the session summary and reflection. |
| event [`session.deleted`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L577) | `sessionEnded` | Use the session ID to clean up tracked session state. |
| [`chat.message`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L234) | `userPrompt` | Match the submitted user text once and append context as a synthetic part. |
| event [`message.part.updated`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L407) | `openCodeUsageEvent` | Observe usage from streamed parts. |
| [`tool.execute.before`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L266) | `toolBefore` | Use tool name, call ID, session ID, and arguments for policy and tracking. |
| [`tool.execute.after`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L274) | `toolAfter` | Use the completed tool's identity and output for observation and supported output adjustments. |
| [`permission.ask`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L261) | `permission` | Check host permission requests against AIDE's agent-role policy. |
| [`shell.env`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L270) | `shellEnv` | Add the AIDE session and actor environment to the host shell boundary. |
| [`experimental.session.compacting`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L305) | `compaction` | Preserve context and prepare a partial summary before compaction. |
| [`experimental.chat.system.transform`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L291) | `systemTransform` | Receives system text blocks, session context, and model identity. Appends the stable welcome snapshot. The registered interface supplies no typed loaded-file paths. |

#### Additional OpenCode V1 hooks and events

The rest of the [OpenCode 1.19.6 plugin callback interface](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts) is unwired in AIDE's V1 adapter.

| Unwired SDK callbacks | Information or control |
| --- | --- |
| [`dispose`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L223) | Plugin unload. AIDE tracks session deletion through the event listener. |
| [`tool`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L226), [`auth`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L229), [`provider`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L230), [`tool.definition`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L334) | Tool definitions, authentication, provider behavior, and tool schema transforms. |
| [`chat.headers`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L257) | Request headers. |
| [`experimental.chat.messages.transform`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L282), [`experimental.text.complete`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L327) | Transform conversation messages or completed text. |
| [`experimental.provider.small_model`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L297) | Small-model selection. |
| [`experimental.compaction.autocontinue`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/plugin/src/index.ts#L316) | Automatic continuation after compaction. |

The generic `event` callback can receive the following additional V1 SDK events. AIDE main falls through without handling them. Some 1.x releases add or rename events, so capture the payload from the exact host build. [V1 SDK event union](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts)

| Group | Additional V1 SDK events |
| --- | --- |
| Server and installation | [`server.connected`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L698), [`server.instance.disposed`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L4), [`installation.updated`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L11), [`installation.update-available`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L18) |
| Session and messages | [`session.status`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L468), [`session.updated`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L570), [`session.diff`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L584), [`session.error`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L592), [`message.removed`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L153), [`message.part.removed`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L415) |
| Permissions and commands | [`permission.updated`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L440), [`permission.replied`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L445), [`command.executed`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L524), [`todo.updated`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L516) |
| Workspace and language servers | [`file.edited`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L490), [`file.watcher.updated`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L600), [`vcs.branch.updated`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L608), [`lsp.updated`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L33), [`lsp.client.diagnostics`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L25) |
| Terminal and UI | [`pty.created`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L669), [`pty.updated`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L676), [`pty.exited`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L683), [`pty.deleted`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L691), [`tui.prompt.append`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L615), [`tui.command.execute`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L622), [`tui.toast.show`](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/sdk/js/src/gen/types.gen.ts#L646) |

### OpenCode V2

The V2 adapter registers hooks and transforms once per OpenCode location and routes each session to the shared engine. [V2 adapter source](https://github.com/jmylchreest/aide/blob/e640d08/src/opencode/v2.ts) Hook and event names below link to the V2 SDK and event schemas. [Server plugin documentation](https://opencode.ai/docs/build/plugins/server)

| OpenCode V2 boundary | AIDE behavior |
| --- | --- |
| [`session.prompt`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L210) | Initialize the session and append matched skills and guidance updates after the original text to preserve attachment offsets. |
| [`session.context`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L211) | Ensure the session is started, run the shared system transform, and append text to `event.system` before a model request. |
| [`session.compaction`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L212) | Run the shared compaction handler and add preserved context. |
| [`session.experimental.idle`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L223) | Apply V2 persistence while the current execution is still active. The adapter can queue synthetic continuation input. |
| [`tool.execute.before`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/tool.ts#L26), [`tool.execute.after`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/tool.ts#L36) | Map tool identity, parameters, results, and failures into the shared engine. |
| [`permission.evaluate`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/permission.ts#L22), [`shell.create.before`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/shell.ts#L12) | Apply permission policy and pass shell environment at the V2 boundaries. |
| [`command.transform`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/command.ts#L25), [`skill.transform`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/skill.ts#L15) | Register AIDE commands and publish skills through V2 transforms. |
| [`session.execution.succeeded`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/schema/src/session-event.ts#L248), [`session.execution.failed`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/schema/src/session-event.ts#L252), [`session.execution.interrupted`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/schema/src/session-event.ts#L259) | Mark the tracked execution stopped. |
| [`session.compaction.ended`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/schema/src/session-event.ts#L620), [`session.step.ended`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/schema/src/session-event.ts#L372) | Confirm compaction and record per-step usage, respectively. |
| [`session.deleted`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/schema/src/session-event.ts#L183), [location teardown](https://opencode.ai/docs/build/plugins/server#lifecycle) | Drain observations and end tracked session state; dispose registrations at teardown. |

The adapter scopes events to the sessions it started in its own location. The captured V2 fixtures include [`session.instructions.updated`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/schema/src/session-event.ts#L267). The adapter does not yet consume it for Loom. [V2 plugin migration](https://opencode.ai/docs/build/plugins/migrate-v1)

#### Additional OpenCode V2 runtime hooks

These are the remaining runtime hook callbacks in the [OpenCode 2.4.4 SDK](https://github.com/anomalyco/opencode/tree/v2.4.4/packages/plugin/src/effect). They have no AIDE registration on main. Domain names below qualify their event names.

| Unwired runtime hooks | Information or control |
| --- | --- |
| [`session.fork`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L209) | Child session and the inherited context boundary. |
| [`session.generate`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L213), [`session.title`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L214) | Auxiliary model calls. Each needs its own registration if an adapter adds context there. |
| [`session.experimental.model.resolve`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L215), [`session.model.request`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L216) | Model selection and request configuration. |
| [`session.http.request`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L217), [`session.http.response`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L218) | Provider HTTP request and response. |
| [`session.experimental.ws.handshake`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L219), [`session.experimental.ws.send`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L220), [`session.experimental.ws.receive`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L221) | Native WebSocket provider traffic. |
| [`session.retry`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/session.ts#L222) | Retry lifecycle. |
| [`aisdk.sdk`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/aisdk.ts#L6), [`aisdk.language`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/aisdk.ts#L12) | AI SDK provider and language-model construction. |
| [`push.send`](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/plugin/src/effect/push.ts#L34) | Push delivery. |

V2 also has domain transforms, actions, and a generic event stream. These are separate from the runtime hook domains above. The adapter registers `command.transform` and `skill.transform`, plus the event cases in its table. All other transforms and bus events have no AIDE listener in this adapter. Use the [versioned SDK domains](https://github.com/anomalyco/opencode/tree/v2.4.4/packages/plugin/src/effect) and the [OpenCode event API](https://opencode.ai/docs/build/api) when mapping an additional callback or bus event. AIDE does not currently implement GUI or TUI plugin hooks.

## Loaded instruction evidence

Report only files the host has actually placed in the relevant model context. A configured glob, a file-change notification, a normal tool read, and a transcript path are different kinds of evidence. Keep evidence scoped to the host, location, session, and applicable actor or request. When the host exposes deltas, apply removals and clear or rebuild the inventory when context is replaced, compacted, or moved. A later file edit by itself gives no assurance that the host has read the new contents.

| Harness boundary | What it exposes | What an adapter can report |
| --- | --- | --- |
| **Claude Code `InstructionsLoaded`** | Absolute `file_path`, scope (`memory_type`), `load_reason`, and optional `globs`, `trigger_file_path`, and `parent_file_path`. It covers native Claude files, imported files, and lazy or conditional rules. | Report the event's `file_path`. Use the trigger and parent fields only for provenance. The event is asynchronous, so the first startup injection may run before evidence arrives. Direct `AGENTS.md` loading through Claude's Project instructions setting gives no event. AIDE main has no listener registered for it. [Claude Code event schema](https://code.claude.com/docs/en/hooks#instructionsloaded) |
| **Claude Code `SessionStart`, `UserPromptSubmit`, `FileChanged`** | Session data, a prompt, or a changed path, respectively. | Use those events to refresh context or invalidate old evidence. They provide no loaded-file inventory. [Claude Code hook schemas](https://code.claude.com/docs/en/hooks) |
| **Codex `SessionStart`, `UserPromptSubmit`, and compaction hooks** | Session, checkout, prompt or trigger, and optional transcript path. | Request fresh context at a supported injection boundary. The documented payloads give no native file list to populate `already_injected`. Keep native discovery rules and transcript formats out of the evidence path. [Codex hook schemas](https://learn.chatgpt.com/docs/hooks) |
| **OpenCode V1 system transform** | An array of system strings, without typed filepath metadata in AIDE's adapter interface. | Keep the inventory empty until a supported version exposes authoritative files. Text found in a prompt is insufficient to identify a configured local source uniquely. |
| **OpenCode V2 `session.context`** | Experimental `metadata.experimental.instructions` gives `{key, text}` per assembled source. In v2.4.4, the `core/instructions` source renders local paths or URLs in its text. This is a grouped, version-specific rendering. | Prefer a structured path inventory when the host provides one. Any adapter that extracts paths from the v2.4.4 rendering needs version-pinned fixtures, strict source and format checks, and a fail-open path for ambiguous input. A key alone is insufficient. Skip URLs for local path matching. [V2 model request hooks](https://opencode.ai/docs/build/plugins/server#model-requests) · [OpenCode v2.4.4 rendering](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/core/src/instruction-discovery.ts) |
| **OpenCode V2 `session.instructions.updated`** | A session-scoped delta from source keys to content hashes or a removal marker. The v2.4.4 discovery source uses `core/instructions` for the whole group. | Invalidate or refresh evidence for changed sources. The group delta contains no per-file absolute paths. Rendered updates can mention removed files or show diffs, so a path mentioned in an update is insufficient evidence by itself. [OpenCode instruction state](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/core/src/instructions/index.ts) · [V2 event fixture](https://github.com/jmylchreest/aide/blob/e640d08/src/test/fixtures/opencode/v2/event_session.instructions.updated.json) |

## Loom refresh contract

On main, `aide session context` returns project context without running startup cleanup or shared-data import. [Command implementation](https://github.com/jmylchreest/aide/blob/e640d08/aide/cmd/aide/cmd_session.go#L336-L356)

The watch set, path suppression, and hash comparison below belong to the Loom development branch. Both `--harness-context-stdin` and `--if-loom-unchanged` require a binary built with the Loom changes. [Loom issue #140](https://github.com/jmylchreest/aide/issues/140)

- The AIDE daemon owns the configured watch set. It watches parent directories for exact files, configured roots and subdirectories for globs, eligible symlink targets, and managed decision and memory stores. Discovery applies the glob and file-safety rules before publishing a snapshot. Ordinary one-shot `aide-loom` commands take a snapshot and exit. The explicit `watch` command is the standalone long-running mode.
- Any adapter can request a fresh render with `aide session context`. With `--harness-context-stdin` it can pass an `already_injected` array of absolute local file paths. Resolve aliases to real paths on both sides. Filter matching guidance and references for that request. Keep the watched inventory and structured decision and memory records available.
- `--if-loom-unchanged=HASH` uses the previous response's `loom_context_hash` for the same context request. The comparison includes the effect of suppression. A change in either the current sources or the evidence can require a new result. When debug logging is enabled, log the skipped source and path without logging its contents.
- A filepath is evidence of what the adapter says is currently loaded. If an adapter has only an old observation after a source edit, it should drop that observation until it has fresh evidence. If a host only supports appending context, future requests can stop receiving a duplicate from AIDE. Earlier copies can remain in host history.

With a Loom-enabled build, pass the loaded paths on stdin.

```sh
printf '%s\n' '{"already_injected":["/absolute/path/to/AGENTS.md"]}' |
  aide session context --harness-context-stdin
```

## Adding or upgrading an adapter

1. Identify the host version, entry point, config scope, transport, and supported hook interface. Record what happens for existing, new, and resumed sessions.
2. Capture representative payload fixtures from that version. Include startup, tool success and failure, child actors, compaction, and termination. Normalize aliases at the boundary and preserve host correlation IDs and permission semantics.
3. Wire existing shared handlers where the event semantics match. Separate side effects from request-time context rendering. Only startup runs initialization; use the read-only context request to refresh instructions.
4. Identify which payloads prove a file was actually loaded. Verify session and actor isolation, alias resolution, edits and removals, and uncertain evidence. Keep the inventory empty on versions that cannot supply it reliably.
5. Test against the real host and update the installer, plugin manifest or generator, this register, and the platform's getting-started page where their behavior changes. Exercise an upgrade with existing config and compare tool names, shell environment, policy responses, prompt injection, and cleanup. Test the host's failure and timeout behavior without corrupting stdout.

Use [Hooks](hooks.md) for the user-facing behavior and [Platform Comparison](platform-comparison.md) for the feature overview.
