#!/usr/bin/env bash
# A real Pi session with the packaged extension, isolated home and loopback model.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo"
pi=${PI_BIN:-$repo/node_modules/.bin/pi}
work=$(mktemp -d)
trap 'kill "${server:-}" 2>/dev/null || true; rm -rf "$work"' EXIT
export HOME=$work/home PI_CODING_AGENT_DIR=$work/home/.pi/agent AIDE_DEBUG=1
unset AIDE_PROJECT_ROOT AIDE_SESSION_ID CLAUDE_PLUGIN_ROOT PLUGIN_ROOT AIDE_DEV_ROOT
mkdir -p "$PI_CODING_AGENT_DIR" "$work/project"
git init -q "$work/project"
bun packages/opencode-plugin/scripts/copy-src.mjs >/dev/null
PORT=0 OUT=$work LABEL=pi PROBE_PROVIDER_PORT=$work/port PROBE_WRITE_PATH=$work/project/existing.ts \
  PROBE_READ_PATH=$work/project/missing.ts PROBE_SHELL_CMD='echo pi-probe' \
  bun scripts/opencode-probe/fake-llm.ts &
server=$!
for _ in {1..100}; do [[ -s $work/port ]] && break; sleep .05; done
port=$(<"$work/port")
cat > "$PI_CODING_AGENT_DIR/models.json" <<EOF
{"providers":{"probe":{"baseUrl":"http://127.0.0.1:$port/v1","api":"openai-completions","apiKey":"local","models":[{"id":"probe-model","contextWindow":128000,"maxTokens":4096}]}}}
EOF
cd "$work/project"
echo original > existing.ts
"$repo/bin/aide" decision set probe-rule PI-PROBE-RULE
"$pi" --offline --no-session --approve -e "${PI_PACKAGE:-$repo/packages/opencode-plugin}" \
  --model probe/probe-model -p 'Please debug this failing build' > "$work/result"
log=.aide/_logs/debug.log
grep -q 'Matched .*debug' "$log"
grep -q 'session end .* ok' "$log"
grep -q 'PI-PROBE-RULE' "$work/requests-pi.jsonl"
grep -q 'Systematic debugging workflow' "$work/requests-pi.jsonl"
if grep -q 'Analyze current session context and token usage from OpenCode' "$work/requests-pi.jsonl"; then
  echo 'OpenCode-only skill leaked into Pi' >&2; exit 1
fi
grep -q 'mcp__aide' "$work/requests-pi.jsonl"
"$repo/bin/aide" observe list > "$work/events"
grep -q 'model_usage' "$work/events"
grep -q 'Queued Bash execute/shell' "$log"
grep -q 'Write guard blocked' "$log"
grep -qx original existing.ts
echo 'Pi: native skills, context, tool tracking, write guard and cleanup passed'
