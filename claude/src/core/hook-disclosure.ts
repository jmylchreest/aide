import { randomUUID } from "node:crypto";
import {
  mkdirSync,
  readdirSync,
  readFileSync,
  renameSync,
  rmdirSync,
  statSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { join } from "node:path";
import {
  ContextDelivery,
  startupSnapshot,
  type DeliveryState,
} from "./context-delivery.js";
import { contextScope } from "./context-window.js";
import {
  bytes,
  contextByteLimit,
  joinContext,
  remainingBytes,
} from "./context-budget.js";
import { disclosedLookup } from "./disclosure-lookup.js";
import {
  progressiveConfigured,
  PROJECT_BRIEF_GUIDE,
  readSessionContext,
} from "./session-init.js";
import { hookCommandTimeout } from "../lib/hook-budget.js";
import { injectionBatchEvent } from "./read-tracking.js";
import { reportContextFailure } from "./context-fetch.js";
import type { MemoryInjection } from "./types.js";
import { debug } from "../lib/logger.js";

// Persist only the latest window's fingerprints. Hook processes are short-lived,
// and adding state CLI round trips to every prompt would spend the hook budget.
interface WindowState {
  version: 1;
  epoch: string;
  delivery: DeliveryState;
}

function readWindow(path: string) {
  try {
    return readFileSync(path, "utf8");
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
  }
}

function parseWindow(serialized?: string) {
  if (!serialized) return;
  const saved: WindowState = JSON.parse(serialized);
  if (
    saved?.version === 1 &&
    typeof saved.epoch === "string" &&
    Number.isSafeInteger(saved.delivery.turn) &&
    Object.entries(saved.delivery.records).every(
      ([id, entry]) =>
        /^[0-9a-f]{16}$/.test(id) &&
        /^[0-9a-f]{64}$/.test(entry?.revision) &&
        Number.isSafeInteger(entry.count) &&
        Number.isSafeInteger(entry.lastAt) &&
        Number.isSafeInteger(entry.lastTurn) &&
        Number.isSafeInteger(entry.relevantTurn),
    )
  )
    return saved;
}

// The staged file doubles as a unique owner marker. Never remove a lock
// recursively: another observer may already have acquired it.
function recoverLock(dir: string) {
  try {
    const names = readdirSync(dir);
    if (!names.length && Date.now() - statSync(dir).mtimeMs > 10_000) {
      rmdirSync(dir);
      return;
    }
    const owner = names.length === 1 && /^(\d+)-[a-f0-9-]+$/.exec(names[0]);
    if (!owner) return;
    try {
      process.kill(Number(owner[1]), 0);
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "ESRCH") return;
      unlinkSync(join(dir, names[0]));
      rmdirSync(dir);
    }
  } catch {
    // The owner released the lock, or another waiter cleaned up first.
  }
}

// Hook processes share a window. Serialize only the local read/merge/rename,
// never the context query, rendering or delivery to the host.
function withWindowLock(path: string, write: (temp: string) => void) {
  const dir = path + ".lock";
  const temp = join(dir, `${process.pid}-${randomUUID()}`);
  const deadline = performance.now() + 100;
  for (;;) {
    try {
      mkdirSync(dir, { mode: 0o700 });
      break;
    } catch (error) {
      if (
        (error as NodeJS.ErrnoException).code !== "EEXIST" ||
        performance.now() >= deadline
      )
        throw error;
      recoverLock(dir);
      Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 2);
    }
  }
  try {
    writeFileSync(temp, "", { mode: 0o600, flag: "wx" });
    write(temp);
  } finally {
    try {
      unlinkSync(temp);
    } catch {
      // Usually renamed into place already.
    }
    rmdirSync(dir);
  }
}

// Only prompts advance turns. Fold concurrent lookup deltas into the prompt's
// authoritative set, never reviving a removed or superseded revision.
function mergeObservations(
  base: DeliveryState,
  current: DeliveryState,
  incoming: DeliveryState,
) {
  const prompt = incoming.turn > base.turn;
  if (prompt && current.turn !== base.turn) return;
  const target = prompt ? incoming : current;
  const observations = prompt ? current : incoming;
  for (const [id, observed] of Object.entries(observations.records)) {
    const previous = base.records[id];
    const record = target.records[id];
    if (
      observed.depth !== "full" ||
      previous?.revision !== observed.revision ||
      record?.revision !== observed.revision ||
      observed.count <= previous.count
    )
      continue;
    target.records[id] = {
      ...record,
      depth: "full",
      count: record.count + observed.count - previous.count,
      lastAt: Math.max(record.lastAt, observed.lastAt),
      lastTurn: Math.max(record.lastTurn, observed.lastTurn),
      relevantTurn: Math.max(record.relevantTurn, observed.relevantTurn),
    };
  }
  return target;
}

export class HookDisclosure {
  private readonly path: string;
  private prior?: string;
  private state?: WindowState;
  private delivery: ContextDelivery;

  constructor(
    private readonly root: string,
    private readonly host: string,
    private readonly sessionId: string,
    actorId?: string,
    private readonly launchCwd = root,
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
        this.prior = readWindow(this.path);
        this.state = parseWindow(this.prior);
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
    try {
      withWindowLock(this.path, (temp) => {
        const state: WindowState = {
          version: 1,
          epoch,
          delivery: delivery.snapshot(),
        };
        const latest = reset ? this.prior : readWindow(this.path);
        if (latest !== this.prior) {
          const current = parseWindow(latest);
          const prior = parseWindow(this.prior);
          if (current?.epoch !== epoch || prior?.epoch !== epoch) return;
          const merged = mergeObservations(
            prior.delivery,
            current.delivery,
            state.delivery,
          );
          if (!merged) return;
          state.delivery = merged;
          delivery = new ContextDelivery(merged);
        }
        const serialized = JSON.stringify(state);
        writeFileSync(temp, serialized);
        renameSync(temp, this.path);
        this.prior = serialized;
        this.state = state;
        this.delivery = delivery;
      });
    } catch (error) {
      debug("disclosure", `Delivery state unavailable: ${error}`);
    }
  }

  // A reset invalidates previous delivery even though the host session ID
  // survives. Restoration runs at the next supported prompt boundary.
  reset(epoch: string = randomUUID()) {
    if (this.active) this.save(epoch, new ContextDelivery(), true);
  }

  start(
    context: MemoryInjection,
    epoch: string = randomUUID(),
    render: (welcome: MemoryInjection) => string = () => "",
  ) {
    const limit = contextByteLimit(
      context.injectionTokenBudget,
      this.host,
      this.launchCwd,
    );
    const clear = () => {
      if (!this.active) return;
      try {
        withWindowLock(this.path, () => unlinkSync(this.path));
        this.state = undefined;
        this.prior = undefined;
        this.delivery = new ContextDelivery();
      } catch {
        /* Best effort cleanup. */
      }
    };
    if (!context.brief) {
      const prefix = render(context);
      if (bytes(prefix) <= limit)
        return {
          welcome: context,
          prefix,
          text: "",
          sources: context.sources,
          epoch,
          limit,
          sourceIds: undefined,
          deferredCount: 0,
          acknowledge: clear,
        };
    }
    // Decisions take priority over orientation and history. In complete mode
    // use this record-aware fallback only when the full rendering would spill.
    const welcome = startupSnapshot(context);
    const initial = new ContextDelivery();
    let prefix = render(welcome);
    let update = initial.prepare(context, "", remainingBytes(limit, prefix));
    if (bytes(prefix) > limit || update.delivery.deferredCount) {
      const guide = context.brief ? PROJECT_BRIEF_GUIDE : "";
      prefix = bytes(guide) <= limit ? guide : "";
      welcome.sources = [];
      update = initial.prepare(context, "", remainingBytes(limit, prefix));
      if (prefix && update.delivery.deferredCount && !update.sources.length) {
        prefix = "";
        update = initial.prepare(context, "", limit);
      }
    }
    return {
      welcome,
      prefix,
      epoch,
      limit,
      text: update.text,
      sources: [...(welcome.sources ?? []), ...update.sources],
      sourceIds: update.sourceIds,
      deferredCount: update.delivery.deferredCount,
      acknowledge: () => {
        if (!context.brief) return clear();
        update.acknowledge();
        this.save(epoch, initial, true);
      },
    };
  }

  /** A single bounded read for hosts without a file-guidance refresh on this event. */
  refresh(binary: string, cwd: string, prompt: string, adjacent = "") {
    const context = readSessionContext(
      binary,
      cwd,
      "",
      0,
      {
        timeoutMs: hookCommandTimeout(800),
        refresh: "decisions",
        onFailure: reportContextFailure(binary, this.root, this.sessionId, "prompt"),
      },
    );
    return this.prepare(context, prompt, adjacent);
  }

  prepare(context: MemoryInjection | null, prompt: string, adjacent = "") {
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
    const limit = contextByteLimit(
      context.injectionTokenBudget,
      this.host,
      this.launchCwd,
      "skill-injector",
    );
    const room = remainingBytes(limit, adjacent);
    const guide =
      restore && bytes(PROJECT_BRIEF_GUIDE) <= room ? PROJECT_BRIEF_GUIDE : "";
    const update = this.delivery.prepare(
      snapshot,
      prompt,
      remainingBytes(room, guide),
    );
    const text = joinContext(guide, update.text);
    const reason = restore
      ? "decision-restore"
      : update.isReminder
        ? "decision-reminder"
        : "decision-update";
    return {
      text,
      epoch,
      limit,
      reason,
      event: (sessionId?: string) =>
        injectionBatchEvent({
          source: "progressive-disclosure",
          subtype: "decision",
          sessionId,
          delivery: {
            channel: "prompt",
            reason,
            ...update.delivery,
            outcome: "emitted",
          },
          content: text,
          contentBoundary: "appended_text",
          redactPreview: true,
          attrs: {
            context_epoch: epoch,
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
