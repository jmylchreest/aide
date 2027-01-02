/**
 * V1 HostPort: wraps the OpenCode V1 SDK client. The only module that touches
 * `client.*` directly.
 */

import type { HostLogLevel, HostPort } from "../core/engine/host.js";
import type { OpenCodeClient } from "./types.js";
import { debug } from "../lib/logger.js";

const SOURCE = "opencode-v1-host";

export function createV1Host(client: OpenCodeClient): HostPort {
  return {
    async log(level: HostLogLevel, message: string): Promise<void> {
      // Mirror into aide's debug log so V1 and V2 traces read the same.
      debug("opencode-v1", `[${level}] ${message}`);
      try {
        await client.app.log({ body: { service: "aide", level, message } });
      } catch (err) {
        // Client may not be ready yet, or absent in tests.
        debug(SOURCE, `host log failed (non-fatal): ${err}`);
      }
    },

    async continueSession(sessionId: string, text: string): Promise<boolean> {
      try {
        await client.session.prompt({
          path: { id: sessionId },
          body: { parts: [{ type: "text", text }] },
        });
        return true;
      } catch (err) {
        debug(SOURCE, `session prompt failed: ${err}`);
        return false;
      }
    },
  };
}
