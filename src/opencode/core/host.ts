/**
 * HostPort — the only things aide needs *from* an OpenCode host that differ
 * between V1 and V2. Everything else in the plugin talks to aide core/binary.
 *
 * Implementations must never throw: logging and continuation are best-effort
 * and callers treat failure as non-fatal.
 */

export type HostLogLevel = "debug" | "info" | "warn" | "error";

export interface HostPort {
  /** Write to the host's log (V1: client.app.log; V2: no host API, own logger). */
  log(level: HostLogLevel, message: string): Promise<void>;
  /**
   * Ask the host to keep working in a session (persistence/autopilot).
   * Returns true when the host accepted the continuation.
   */
  continueSession(sessionId: string, text: string): Promise<boolean>;
}
