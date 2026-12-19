import { useState } from "react";
import type { Turn, ToolResult } from "../../lib/sessionReport";

export const usd = (v?: number) =>
  v === undefined
    ? "Unavailable"
    : v.toLocaleString("en-US", {
        style: "currency",
        currency: "USD",
        maximumFractionDigits: 10,
      });
const fmt = (n: number) => n.toLocaleString("en-GB");

export function estimateOutput(bytes: number, rate: string) {
  const tokens = Math.ceil(bytes / 4);
  const n = Number(rate);
  const cost = (tokens * n) / 1e6;
  return {
    tokens,
    cost: rate.trim() && n >= 0 && Number.isFinite(cost) ? cost : undefined,
  };
}

export function ToolFootprint({ results }: { results: ToolResult[] }) {
  const [rate, setRate] = useState("");
  return (
    <section className="turn-breakdown">
      <h4>
        Tool results <small>Estimated input</small>
      </h4>
      {results.map((r, i) => {
        const estimate =
          r.bytes === undefined ? undefined : estimateOutput(r.bytes, rate);
        return (
          <div key={i} className="tool-size">
            <span>
              <b>{r.name}</b> {r.input}
            </span>
            {estimate && r.bytes !== undefined ? (
              <span>
                {fmt(r.bytes)} B · ≈ {fmt(estimate.tokens)} tokens
                {estimate.cost !== undefined && " · ≈ " + usd(estimate.cost)}
              </span>
            ) : (
              <span>Size unknown</span>
            )}
          </div>
        );
      })}
      <div className="rate-row">
        <label>
          Uncached USD per 1M tokens{" "}
          <input
            aria-label="Uncached USD per million tokens"
            type="number"
            min="0"
            step="any"
            placeholder="Optional"
            value={rate}
            onChange={(e) => setRate(e.target.value)}
          />
        </label>
      </div>
      <small>
        Text only, roughly 4 bytes per token. Estimates assume one uncached
        read. Delivery and cache hits per tool are unknown. Estimates are
        excluded from totals.
      </small>
    </section>
  );
}

export function TurnDetails({ turn: t }: { turn: Turn }) {
  return (
    <>
      {t.incomplete && (
        <p>Some request counters are missing. Turn totals are partial.</p>
      )}
      {t.prompt && (
        <div className="turn-question">
          <h4>Request</h4>
          <p>{t.prompt}</p>
        </div>
      )}
      {!!t.requests?.length && (
        <section className="turn-breakdown">
          <h4>
            Model requests <small>Host reported</small>
          </h4>
          <div className="request-grid">
            <table>
              <thead>
                <tr>
                  <th>Request</th>
                  <th>Cache read</th>
                  <th>Uncached</th>
                  <th>Cache write</th>
                  <th>Output</th>
                  <th>Reasoning</th>
                  <th>Cost</th>
                </tr>
              </thead>
              <tbody>
                {t.requests.map((r, i) => (
                  <tr key={i}>
                    <th>
                      #{i + 1}
                      {r.effort && " · " + r.effort + " effort"}
                      {r.model && t.model !== r.model && (
                        <small>{r.model}</small>
                      )}
                    </th>
                    {r.usage.map((v, j) => (
                      <td key={j}>{fmt(v)}</td>
                    ))}
                    <td>
                      {r.reasoning === undefined ? "—" : fmt(r.reasoning)}
                    </td>
                    <td>{r.cost === undefined ? "—" : usd(r.cost)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <small>
            Cache counts cover each request. Reasoning is shown separately and
            never added again. A dash means unavailable.
          </small>
        </section>
      )}
      {!!t.results?.length && <ToolFootprint results={t.results} />}
      {t.answer && (
        <>
          <h4>Response</h4>
          <p>{t.answer}</p>
        </>
      )}
    </>
  );
}
