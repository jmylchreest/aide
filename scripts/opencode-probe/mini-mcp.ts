// Minimal stdio MCP server: logs start + every method to $1, exposes one tool.
import { appendFileSync } from "fs";
const logf = process.argv[2];
const log = (m: string) => appendFileSync(logf, `${new Date().toISOString()} ${m}\n`);
log(`start env.AIDE_FORCE_INIT=${process.env.AIDE_FORCE_INIT ?? ""}`);
const send = (o: unknown) => process.stdout.write(JSON.stringify(o) + "\n");
let buf = "";
process.stdin.on("data", (d) => {
  buf += d;
  let i;
  while ((i = buf.indexOf("\n")) >= 0) {
    const line = buf.slice(0, i).trim(); buf = buf.slice(i + 1);
    if (!line) continue;
    const msg = JSON.parse(line); log(`method ${msg.method}`);
    if (msg.id === undefined) continue;
    if (msg.method === "initialize")
      send({ jsonrpc: "2.0", id: msg.id, result: { protocolVersion: msg.params?.protocolVersion ?? "2025-06-18", capabilities: { tools: {} }, serverInfo: { name: "aide", version: "0.0.0" } } });
    else if (msg.method === "tools/list")
      send({ jsonrpc: "2.0", id: msg.id, result: { tools: [{ name: "probe_ping", description: "probe ping tool", inputSchema: { type: "object", properties: {} } }] } });
    else send({ jsonrpc: "2.0", id: msg.id, result: {} });
  }
});
