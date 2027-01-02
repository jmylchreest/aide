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
"$repo/bin/aide" memory add --category=learning PI-PROBE-MEMORY
# Exercise the packed layout and a real dev registration independently.
probe() {
  rm -f "$work/requests-pi.jsonl" .aide/_logs/debug.log
  "$pi" --offline --no-session --approve "$@" \
    --model probe/probe-model -p 'Please debug this failing build' > "$work/result"
  local log=.aide/_logs/debug.log
  grep -q 'Matched .*debug' "$log"
  grep -q 'session end .* ok' "$log"
  grep -q 'Systematic debugging workflow' "$work/requests-pi.jsonl"
  if grep -q 'Analyze current session context and token usage from OpenCode' "$work/requests-pi.jsonl"; then
    echo 'OpenCode-only skill leaked into Pi' >&2; exit 1
  fi
  # Require first-request context and a live response from the deferred tool,
  # not just a mention of the server in the system prompt.
  jq -es --arg root "$(pwd -P)" '
    (.[0].body.messages | tostring | contains("PI-PROBE-RULE") and contains("PI-PROBE-MEMORY")) and
    any(.[]; .decision.tool.name == "mcp__aide__instance_info") and
    any(.[].body.messages[]; .role == "tool" and ((.content | fromjson? | .real_project_root) == $root))
  ' "$work/requests-pi.jsonl" >/dev/null
  "$repo/bin/aide" observe list > "$work/events"
  grep -q 'model_usage' "$work/events"
  grep -q 'Queued Bash execute/shell' "$log"
  grep -q 'Write guard blocked' "$log"
  grep -qx original existing.ts
  echo 'Pi: native skills, context, MCP instance_info, tool tracking, write guard and cleanup passed'
}
probe -e "${PI_PACKAGE:-$repo/packages/opencode-plugin}"
bun "$repo/scripts/dev-toggle.ts" dev --platform pi --scope user --skip-build
probe
bun "$repo/scripts/dev-toggle.ts" prod --platform pi --scope user
test ! -e "$PI_CODING_AGENT_DIR/mcp.json"
test ! -e "$PI_CODING_AGENT_DIR/settings.json"
