/**
 * What aide adds to a model call without touching persisted history.
 *
 * V2 persists and renders both prompt-hook edits and tool results, so anything
 * aide writes there appears in the user's chat window. The `session.context`
 * hook instead receives the messages assembled for one model call, and its
 * edits are never persisted. This store remembers what aide would have written
 * per user message and per tool call, and replays it there on every model call,
 * because each call re-assembles its messages from persisted history.
 */

import type { V2Message } from "./v2-types.js";

/**
 * A tool-result change is stored as a suffix when aide only appended to the
 * host's text, and as a replacement when pruning rewrote it. Keeping the suffix
 * avoids holding a second copy of every large tool output.
 */
interface ToolAttachment {
  append?: string;
  replace?: string;
}

export interface HiddenContext {
  /** True once a context hook proved this host assembles messages per model call. */
  available(): boolean;
  /** Record whether the host assembles messages, from a context hook payload. */
  observe(messages: V2Message[] | undefined): void;
  /** Return false if a replay already owns the message. */
  attachMessage(sessionId: string, messageId: string, text: string): boolean;
  /** Record how aide changed one tool result's text for the model. */
  attachTool(sessionId: string, callId: string, original: string, final: string): void;
  /** Reapply both kinds of attachment to one assembled message list. */
  replay(sessionId: string, messages: V2Message[] | undefined): { messages: number; tools: number };
  forget(sessionId: string): void;
  clear(): void;
}

export function createHiddenContext(): HiddenContext {
  const messages = new Map<string, Map<string, string>>();
  const tools = new Map<string, Map<string, ToolAttachment>>();
  let assembled = false;

  /** Idempotent: a host that reuses message objects must not collect a second copy. */
  const appendText = (message: V2Message, text: string): boolean => {
    const content = message.content;
    if (typeof content === "string") {
      if (content.endsWith(text)) return false;
      message.content = `${content}\n\n${text}`;
      return true;
    }
    if (!Array.isArray(content)) return false;
    if (content.some((part) => part?.type === "text" && part.text === text)) return false;
    content.push({ type: "text", text });
    return true;
  };

  const applyTool = (part: { id?: string; result?: { type?: string; value?: unknown } }, attachment: ToolAttachment): boolean => {
    const result = part.result;
    if (!result || result.type !== "text" || typeof result.value !== "string") return false;
    if (attachment.replace !== undefined) {
      if (result.value === attachment.replace) return false;
      result.value = attachment.replace;
      return true;
    }
    if (!attachment.append || result.value.endsWith(attachment.append)) return false;
    result.value = result.value + attachment.append;
    return true;
  };

  return {
    available: () => assembled,
    observe: (list) => {
      if (Array.isArray(list)) assembled = true;
    },
    attachMessage: (sessionId, messageId, text) => {
      const known = messages.get(sessionId) ?? new Map<string, string>();
      messages.set(sessionId, known);
      // A retried or concurrent admission must not rewrite an existing block:
      // only the first successful admission reaches the model.
      if (known.has(messageId)) return false;
      // Kept for the whole session: the first message carries the complete
      // context set that later deltas edit, so nothing may age out early.
      known.set(messageId, text);
      return true;
    },
    attachTool: (sessionId, callId, original, final) => {
      if (final === original) return;
      const known = tools.get(sessionId) ?? new Map<string, ToolAttachment>();
      tools.set(sessionId, known);
      if (known.has(callId)) return;
      const append = final.startsWith(original) ? final.slice(original.length) : "";
      known.set(callId, append.length > 0 && append.length < final.length ? { append } : { replace: final });
    },
    replay: (sessionId, list) => {
      const applied = { messages: 0, tools: 0 };
      if (!Array.isArray(list)) return applied;
      const knownMessages = messages.get(sessionId);
      const knownTools = tools.get(sessionId);
      for (const message of list) {
        if (message.role === "tool") {
          if (!knownTools?.size || !Array.isArray(message.content)) continue;
          for (const part of message.content) {
            if (part?.type !== "tool-result" || typeof part.id !== "string") continue;
            const attachment = knownTools.get(part.id);
            if (attachment && applyTool(part, attachment)) applied.tools++;
          }
          continue;
        }
        if (!knownMessages?.size || !message.id) continue;
        const text = knownMessages.get(message.id);
        if (text && appendText(message, text)) applied.messages++;
      }
      return applied;
    },
    forget: (sessionId) => {
      messages.delete(sessionId);
      tools.delete(sessionId);
    },
    clear: () => {
      messages.clear();
      tools.clear();
    },
  };
}
