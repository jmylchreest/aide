import type { ReactNode } from "react";
type Activity = (session: string, turn?: string) => ReactNode;
import { accounting } from "../../lib/liveSessions";
import { useState } from "react";
import {
  histogram,
  totals,
  parseReport,
  type Counts,
  type Report,
  type Conversation,
} from "../../lib/sessionReport";
import "./sessions.css";

const names = ["Cache read", "Uncached input", "Cache write", "Output"];
const fmt = (n: number) => n.toLocaleString("en-GB");
const date = (n: number) =>
  new Date(n).toLocaleString("en-GB", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
function turnLabel(s: Conversation) {
  const n = s.turns.filter((t) => !t.kind).length;
  if (!n && s.observed) return "Turn IDs unavailable";
  return n === 1 ? "1 turn" : n + " turns";
}
function usageText(values: Counts) {
  return values.map((v, i) => names[i] + " " + fmt(v)).join(" · ");
}
function Stack({ values }: { values: Counts }) {
  const total = values.reduce((a, b) => a + b, 0);
  return (
    <span className="usage-stack" role="img" aria-label={usageText(values)}>
      {values.map((n, i) => (
        <span
          key={names[i]}
          style={{ width: (total ? (n / total) * 100 : 0) + "%" }}
          title={
            names[i] +
            " · " +
            fmt(n) +
            " tokens · " +
            (total ? (100 * n) / total : 0).toFixed(1) +
            "%"
          }
        />
      ))}
    </span>
  );
}
const usd = (v?: number) =>
  v === undefined
    ? "Unavailable"
    : v.toLocaleString("en-US", {
        style: "currency",
        currency: "USD",
        maximumFractionDigits: 8,
      });
function Reconciliation({ session }: { session: Conversation }) {
  const { seen, gap, total, cost, pricedGap } = accounting(session);
  return (
    <section className="reconciliation">
      <dl>
        <div>
          <dt>Observed tokens</dt>
          <dd>{fmt(seen)}</dd>
        </div>
        <div>
          <dt>Unattributed</dt>
          <dd>{gap === undefined ? "Unknown" : fmt(gap)}</dd>
        </div>
        <div>
          <dt>Session total</dt>
          <dd>{gap === undefined ? "Unknown" : fmt(total)}</dd>
        </div>
        <div>
          <dt>Reported cost</dt>
          <dd>{usd(cost)}</dd>
        </div>
      </dl>
      <small>
        {gap === undefined
          ? "No consistent session total for these records."
          : gap === 0
            ? "The recorded responses match the session total."
            : "The difference can include background requests or missing responses. It stays separate from turns."}
        {pricedGap !== undefined &&
          pricedGap > 1e-10 &&
          " Unattributed cost " + usd(pricedGap) + "."}
      </small>
    </section>
  );
}
function Notebook({
  session,
  onBack,
  activity,
}: {
  activity?: Activity;
  session: Conversation;
  onBack: () => void;
}) {
  const [selected, select] = useState<string | number>(
    session.turns[0].key ?? 0,
  );
  const position =
    typeof selected === "number"
      ? selected
      : session.turns.findIndex((t) => t.key === selected);
  const set = (i: number) => select(session.turns[i].key ?? i);
  if (position < 0)
    return (
      <p>
        This turn is outside the recent event window.{" "}
        <button onClick={onBack}>Back to sessions</button>
      </p>
    );
  const t = session.turns[position];
  const { bins, width } = histogram(session.turns);
  const peak = Math.max(1, ...bins.map((b) => b.indices.length));
  const { sum, measured } = totals(session.turns);
  return (
    <>
      <div className="session-heading">
        <button onClick={onBack}>← Sessions</button>
        <h2>{session.host}</h2>
        <span>{date(session.turns[0].start)}</span>
      </div>
      <p>
        {turnLabel(session)} · {session.turns.filter((t) => t.kind).length}{" "}
        other records · {measured} with usage
      </p>
      {session.observed && <Reconciliation session={session} />}
      <p>Observed · {usageText(sum)}</p>
      {session.turns.some((row) => !row.kind) && (
        <>
          <div className="activity-bins">
            {bins.map((b) => (
              <button
                key={b.time}
                disabled={!b.indices.length}
                aria-pressed={b.indices.includes(position)}
                title={date(b.time) + " · " + b.indices.length + " turns"}
                aria-label={date(b.time) + " · " + b.indices.length + " turns"}
                onClick={() => set(b.indices[0])}
              >
                <span
                  style={{ height: (b.indices.length / peak) * 100 + "%" }}
                />
              </button>
            ))}
          </div>
          <div className="session-heading">
            <small>{date(bins[0].time)}</small>
            <small>
              Turns per{" "}
              {width % 60000 === 0
                ? width / 60000 + " min"
                : width / 1000 + " s"}
            </small>
            <small>{date(bins[23].time + width)}</small>
          </div>
        </>
      )}
      <div className="turn-notebook">
        <nav aria-label="Turn index">
          {session.turns.map((row, i) => (
            <button
              key={i}
              aria-pressed={i === position}
              onClick={() => set(i)}
            >
              <b>{i + 1}</b>
              <span>{row.kind || row.prompt || date(row.start)}</span>
              <small>
                {row.usage ? fmt(row.usage.reduce((a, b) => a + b, 0)) : "—"}
              </small>
            </button>
          ))}
        </nav>
        <article>
          <h3>
            {t.kind === "unlinked"
              ? "Responses without turn IDs"
              : t.kind || "Turn"}{" "}
            {t.kind !== "unlinked" && position + 1}
          </h3>
          <p>
            {date(t.start)} ·{" "}
            {session.observed
              ? t.model || "Model unknown"
              : t.calls + " tool calls"}{" "}
            · {t.replies} assistant records
            {t.cost !== undefined && " · " + usd(t.cost)}{" "}
            {t.end !== null
              ? " · " + ((t.end - t.start) / 1000).toFixed(1) + " s"
              : ""}{" "}
            {t.failures ? " · " + t.failures + " reported errors" : ""}
            {t.aborted ? " · interrupted" : ""}
          </p>
          {t.usage ? (
            <>
              <Stack values={t.usage} />
              <dl>
                {t.usage.map((v, i) => (
                  <div key={i}>
                    <dt>{names[i]}</dt>
                    <dd>{fmt(v)}</dd>
                  </div>
                ))}
              </dl>
            </>
          ) : (
            <p>Usage unavailable</p>
          )}
          {!!t.tools?.length && (
            <>
              <h4>Tools called</h4>
              <div className="flex flex-wrap gap-2">
                {Array.from(new Set(t.tools)).map((name) => (
                  <code className="text-xs" key={name}>
                    {name} × {t.tools?.filter((v) => v === name).length}
                  </code>
                ))}
              </div>
            </>
          )}
          {t.prompt || t.answer ? (
            <>
              <h4>Request</h4>
              <p>{t.prompt || "Unavailable"}</p>
              <h4>Response</h4>
              <p>{t.answer || "Unavailable"}</p>
            </>
          ) : (
            <p>
              {session.observed
                ? "Times mark the first recorded response."
                : "Transcript text omitted from this report."}
            </p>
          )}
        </article>
      </div>
      {session.key &&
        activity?.(session.key.slice(session.key.indexOf("/") + 1), t.key)}
    </>
  );
}
export function SessionsPage({
  initial,
  recent,
  activity,
}: {
  activity?: Activity;
  initial?: Report;
  recent?: Report;
}) {
  const [fileReport, load] = useState(initial);
  const report = fileReport ?? recent;
  const [choice, set] = useState<Conversation>();
  const selected = choice?.key
    ? report?.sessions.find((s) => s.key === choice.key)
    : choice;
  const [error, fail] = useState(false);
  const [host, filter] = useState("");
  const rows = report?.sessions.filter((s) => !host || s.host === host) ?? [];
  return (
    <div className="sessions">
      {selected ? (
        <Notebook
          activity={fileReport ? undefined : activity}
          session={selected}
          onBack={() => set(undefined)}
        />
      ) : (
        <>
          <div className="session-heading">
            <h2>Sessions</h2>
            {report && (
              <span>
                {report.project} ·{" "}
                {fileReport ? "local snapshot" : "recent activity"}
              </span>
            )}
            {fileReport && recent && (
              <button
                onClick={() => {
                  load(undefined);
                  filter("");
                }}
              >
                Back to project
              </button>
            )}
            {!initial && (
              <label>
                Open local report{" "}
                <input
                  type="file"
                  accept=".json"
                  onChange={async (e) => {
                    const file = e.target.files?.[0];
                    if (!file) return;
                    e.target.value = "";
                    try {
                      load(parseReport(await file.text()));
                      fail(false);
                      filter("");
                    } catch {
                      fail(true);
                    }
                  }}
                />
              </label>
            )}
          </div>
          {error && <p role="alert">Could not read this session report.</p>}
          {!report ? (
            <>
              <p>
                Run from the repository root and open the JSON file above. The
                report stays in this browser tab.
              </p>
              <code>
                python3 aide-web/session_report.py &gt; ~/aide-sessions.json
              </code>
            </>
          ) : (
            <>
              <div className="session-heading">
                <select
                  aria-label="Host"
                  value={host}
                  onChange={(e) => filter(e.target.value)}
                >
                  <option value="">All hosts</option>
                  {Array.from(new Set(report.sessions.map((s) => s.host))).map(
                    (h) => (
                      <option key={h}>{h}</option>
                    ),
                  )}
                </select>
                <div className="usage-legend">
                  {names.map((n) => (
                    <span key={n}>{n}</span>
                  ))}
                </div>
              </div>
              <div className="session-row">
                <span>Session</span>
                <span>Observed tokens</span>
                <span>Observed mix</span>
                <span>Session total</span>
              </div>
              {rows.map((s, i) => {
                const { sum, measured } = totals(s.turns);
                const { seen, gap, total, cost } = accounting(s);
                return (
                  <button
                    key={i}
                    className="session-row"
                    onClick={() => set(s)}
                    title={measured ? usageText(sum) : "No usage recorded"}
                  >
                    <span>
                      <b>{s.host}</b>
                      <small>
                        {date(s.turns[0].start)} · {turnLabel(s)}
                      </small>
                    </span>
                    <span>
                      {measured ? fmt(seen) : "—"}
                      <small>
                        {gap === undefined
                          ? measured + " / " + s.turns.length + " measured"
                          : gap
                            ? "+" + fmt(gap) + " unattributed"
                            : "Matched"}
                      </small>
                    </span>
                    <Stack values={sum} />
                    <span>
                      {gap === undefined ? "—" : fmt(total)}
                      <small>
                        {cost === undefined ? "Cost unavailable" : usd(cost)}
                      </small>
                    </span>
                  </button>
                );
              })}
              {!rows.length && <p>No sessions found.</p>}
              <p>
                Bars show recorded responses. Session totals come from the host.
                Costs reflect host rates and may differ from billing. Hosts
                differ in cache accounting. Reasoning is not added separately.
              </p>
            </>
          )}
        </>
      )}
    </div>
  );
}
