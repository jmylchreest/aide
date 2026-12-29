import { randomUUID } from "node:crypto";
import { readFileSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import {
  ContextDelivery,
  startupSnapshot,
  type DeliveryState,
} from "./context-delivery.js";
import { contextScope } from "./context-window.js";
import { disclosedLookup } from "./disclosure-lookup.js";
import {
  progressiveConfigured,
  PROJECT_BRIEF_GUIDE,
  readSessionContext,
} from "./session-init.js";
import { hookCommandTimeout } from "../lib/hook-budget.js";
import { injectionBatchEvent } from "./read-tracking.js";
import type { MemoryInjection } from "./types.js";
import { debug } from "../lib/logger.js";

// Persist only the latest window's fingerprints. Hook processes are short-lived,
// and adding state CLI round trips to every prompt would spend the hook budget.
interface WindowState {
  version: 1;
  epoch: string;
  delivery: DeliveryState;
}

export class HookDisclosure {
  private readonly path: string;
  private prior?: string;
  private state?: WindowState;
  private delivery: ContextDelivery;

  constructor(
    private readonly root: string,
    host: string,
    sessionId: string,
    actorId?: string,
  ) {
    const scope = contextScope({
      host,
      sessionId,
      actorId: actorId || sessionId,
    });
    this.path = scope
      ? join(root, ".aide", "state", `disclosure-${scope}-state.json`)
      : "";
    if (this.path) {
      try {
        this.prior = readFileSync(this.path, "utf8");
        const saved: WindowState = JSON.parse(this.prior);
        if (
          saved.version === 1 &&
          typeof saved.epoch === "string" &&
          Number.isSafeInteger(saved.delivery.turn) &&
          Object.entries(saved.delivery.records).every(
            ([id, entry]) =>
              /^[0-9a-f]{16}$/.test(id) &&
              /^[0-9a-f]{64}$/.test(entry?.revision) &&
              Number.isSafeInteger(entry.lastTurn) &&
              Number.isSafeInteger(entry.relevantTurn),
          )
        ) {
          this.state = saved;
        }
      } catch {
        // No state is normal in complete mode and on a new session.
      }
    }
    this.delivery = new ContextDelivery(this.state?.delivery);
  }

  get active() {
    return !!this.state;
  }

  // Recovery after stale-state cleanup must not depend on the lost marker.
  shouldRefresh() {
    return !!this.path && (this.active || progressiveConfigured(this.root));
  }

  private save(epoch: string, delivery: ContextDelivery, reset = false) {
    if (!this.path) return;
    const temp = this.path + "." + randomUUID();
    try {
      const state: WindowState = {
        version: 1,
        epoch,
        delivery: delivery.snapshot(),
      };
      // A late lookup or slow prompt must not resurrect an earlier window.
      if (
        !reset &&
        this.prior !== undefined &&
        readFileSync(this.path, "utf8") !== this.prior
      )
        return;
      const serialized = JSON.stringify(state);
      writeFileSync(temp, serialized, { mode: 0o600, flag: "wx" });
      renameSync(temp, this.path);
      this.prior = serialized;
      this.state = state;
      this.delivery = delivery;
    } catch (error) {
      try {
        unlinkSync(temp);
      } catch {
        /* No file created. */
      }
      debug("disclosure", `Delivery state unavailable: ${error}`);
    }
  }

  // A reset invalidates previous delivery even though the host session ID
  // survives. Restoration runs at the next supported prompt boundary.
  reset(epoch: string = randomUUID()) {
    if (this.active) this.save(epoch, new ContextDelivery(), true);
  }

  start(context: MemoryInjection, epoch: string = randomUUID()) {
    if (!this.path || !context.brief) {
      if (this.active) {
        try {
          unlinkSync(this.path);
        } catch {
          /* Best effort cleanup. */
        }
      }
      return { welcome: context, text: "", acknowledge: () => {} };
    }
    // File guidance uses the separate native loaded-file evidence path.
    const welcome = {
      ...startupSnapshot(context),
      personalContext: context.personalContext,
    };
    const initial = new ContextDelivery();
    const update = initial.prepare({ ...context, personalContext: [] });
    return {
      welcome,
      text: update.text,
      acknowledge: () => {
        update.acknowledge();
        this.save(epoch, initial, true);
      },
    };
  }

  /** A single bounded read for hosts without a file-guidance refresh on this event. */
  refresh(binary: string, prompt: string) {
    const context = readSessionContext(
      binary,
      this.root,
      "",
      0,
      undefined,
      undefined,
      hookCommandTimeout(800),
      "decisions",
    );
    return this.prepare(context, prompt);
  }

  prepare(context: MemoryInjection | null, prompt: string) {
    if (!this.path || !context?.brief || context.decisionsUnavailable) return;
    const epoch = this.state?.epoch ?? randomUUID();
    const restore = !this.state?.delivery.turn;
    // Only compare the authoritative decision set when reading for a prompt.
    // Ranked preview rotation and file guidance have independent lifetimes.
    const snapshot: MemoryInjection = {
      ...context,
      static: {
        ...context.static,
        project: [],
        global: [],
        projectOverflow: false,
      },
      decisionsOnly: true,
      personalContext: [],
    };
    const update = this.delivery.prepare(snapshot, prompt);
    const text = restore
      ? [PROJECT_BRIEF_GUIDE, update.text].filter(Boolean).join("\n\n")
      : update.text;
    const reason = restore
      ? "decision-restore"
      : update.isReminder
        ? "decision-reminder"
        : "decision-update";
    return {
      text,
      epoch,
      reason,
      event: (sessionId?: string) =>
        injectionBatchEvent({
          source: "progressive-disclosure",
          subtype: "decision",
          sessionId,
          delivery: { channel: "prompt", reason },
          content: text,
          contentBoundary: "appended_text",
          redactPreview: true,
          attrs: {
            context_epoch: epoch,
            record_count: String(update.sources.length),
          },
        }),
      acknowledge: () => {
        update.acknowledge();
        this.save(epoch, this.delivery);
      },
    };
  }

  lookup(tool: string, input: unknown, output: unknown) {
    if (!this.state) return;
    const lookup = disclosedLookup(tool, input, output);
    if (lookup && this.delivery.noteLookup(lookup))
      this.save(this.state.epoch, this.delivery);
  }
}
