# OpenCode plugin probe

Offline harness for checking what OpenCode V1 and V2 actually send to a plugin.
No API keys: `fake-llm.ts` is a scripted OpenAI-compatible model that makes the
agent call the shell tool, then read a missing file (a tool error), then stop.
The probe plugin (`probe/`) logs every hook and event to `$PROBE_WORK/out/<host>.jsonl`
and exercises V2 context injection, `session.synthetic` continuation, shell env,
commands, and (with `PROBE_MCP_TRANSFORM=1`) plugin-registered MCP.

```sh
npm i --prefix /tmp/oc2 @opencode/cli            # V2 binary
PROBE_WORK=/tmp/probe OPENCODE_V2_BIN=/tmp/oc2/node_modules/.bin/opencode ./run.sh v2
PROBE_WORK=/tmp/probe ./run.sh v1                # V1 `opencode` on PATH
./run.sh v2 /path/to/plugin                      # load another plugin (e.g. aide) instead
```

The first V1 run can time out while OpenCode installs dependencies. Rerun with the
same `PROBE_WORK`, or preinstall them in the probe's isolated config directory. For
example, for the label `v1-1.19.6`:

```sh
npm install --prefix "$PROBE_WORK/home-v1-1.19.6/.config/opencode" \
  @opencode-ai/plugin@1.19.6 @ai-sdk/openai-compatible
```

See `FINDINGS.md` for what the probe established, and
`src/test/fixtures/opencode/` for the captured payloads used by tests.

Run `./e2e.sh v1=/path/to/v1 v2=/path/to/v2` to test the built Aide plugin.
Set `AIDE_BIN` to a binary built from the branch. The probe uses a separate local
port for each fake provider. The V2 lifecycle check also needs Python 3.9 or newer
and checks persisted command attachments, shared mode across locations,
compaction, and session deletion.
