#!/usr/bin/env bash
# OpenCode plugin probe: runs one offline session against a fake model with the
# probe plugin loaded, logging every hook/event payload as JSONL.
#
# usage: run.sh v1|v2 [plugin-path]
#
#   OPENCODE_V1_BIN  V1 binary (default: opencode on PATH)
#   OPENCODE_V2_BIN  V2 binary (default: $PROBE_WORK/v2pkg/node_modules/.bin/opencode;
#                    install with: npm i --prefix "$PROBE_WORK/v2pkg" @opencode/cli)
#   PROBE_WORK       scratch dir for isolated homes + output (default: mktemp)
#   PROBE_MCP=1      also configure the mini MCP server (V1-shaped mcp.aide config)
#   PROBE_EXTRA      extra top-level JSON members, e.g. '"permission": {"bash": "ask"}'
#   TMO              run timeout in seconds (default 180)
#   DBG              extra opencode flags, e.g. --print-logs
#
# Isolation: use private HOME and XDG config, data, state and cache directories.
# Pin Aide to the scratch project. V2 runs with --standalone to use a private server.
# Output lands in $PROBE_WORK/out/<host>.jsonl.
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
HOST=${1:?usage: run.sh v1|v2 [plugin-path]}
PLUGIN=${2:-$HERE/probe}
WORK=${PROBE_WORK:-$(mktemp -d -t opencode-probe.XXXXXX)}
H=$WORK/home-$HOST
mkdir -p "$H/.config/opencode" "$WORK/out" "$WORK/project/.aide"
WORK=$(cd "$WORK" && pwd -P)
H=$WORK/home-$HOST
PROJECT=$WORK/project
if [[ "$PLUGIN" != /* ]]; then PLUGIN=$PWD/$PLUGIN; fi

export HOME=$H XDG_CONFIG_HOME=$H/.config XDG_DATA_HOME=$H/.local/share \
  XDG_STATE_HOME=$H/.local/state XDG_CACHE_HOME=$H/.cache
unset OPENCODE_CONFIG OPENCODE_CONFIG_DIR OPENCODE_CONFIG_CONTENT
unset AIDE_PLUGIN_ROOT AIDE_SESSION_ID OPENCODE_SESSION_ID
export AIDE_PROJECT_ROOT=$PROJECT PROBE_READ_PATH=$PROJECT/probe-missing.txt
export PROBE_OUT=$WORK/out OUT=$WORK/out LABEL=$HOST \
  OPENCODE_DISABLE_AUTOUPDATE=1 OPENCODE_DISABLE_MODELS_FETCH=1 OPENCODE_DISABLE_DEFAULT_PLUGINS=1
rm -f "$WORK/out/$HOST.jsonl" "$WORK/out/requests-$HOST.jsonl"

PORT_FILE=$(mktemp "$WORK/out/port-$HOST.XXXXXX")
PORT=0 PROBE_PROVIDER_PORT="$PORT_FILE" bun "$HERE/fake-llm.ts" & LLM=$!
trap 'kill "$LLM" 2>/dev/null || true; rm -f "$PORT_FILE"' EXIT
for ((attempt = 0; attempt < 100; attempt++)); do
  [[ -s "$PORT_FILE" ]] && break
  kill -0 "$LLM" 2>/dev/null || break
  sleep 0.05
done
if [[ ! -s "$PORT_FILE" ]]; then
  echo "Fake model did not start" >&2
  exit 1
fi
PORT=$(cat "$PORT_FILE")

# V1-shaped MCP entry (what aide's installer writes); V2 accepts it too.
MCP=""
if [[ -n "${PROBE_MCP:-}" ]]; then
  MCP=",
  \"mcp\": { \"aide\": { \"type\": \"local\", \"command\": [\"bun\", \"$HERE/mini-mcp.ts\", \"$WORK/out/mcp-$HOST.log\"],
    \"environment\": { \"AIDE_FORCE_INIT\": \"1\" }, \"enabled\": true } }"
fi
[[ -n "${PROBE_EXTRA:-}" ]] && MCP="$MCP,
  $PROBE_EXTRA"

if [[ "$HOST" == v2* ]]; then
  BIN=${OPENCODE_V2_BIN:-$WORK/v2pkg/node_modules/.bin/opencode}
  EXTRA=(--standalone --auto)
  MODEL=local/probe
  cat > "$H/.config/opencode/opencode.json" <<EOF
{
  "\$schema": "https://opencode.ai/config.json",
  "model": "$MODEL",
  "plugins": ["$PLUGIN"],
  "providers": {
    "local": {
      "name": "Probe",
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": { "baseURL": "http://127.0.0.1:$PORT/v1" },
      "models": { "probe": { "modelID": "probe-model",
        "capabilities": { "tools": true, "input": ["text"], "output": ["text"] },
        "limit": { "context": 32768, "output": 4096 } } }
    }
  }$MCP
}
EOF
else
  BIN=${OPENCODE_V1_BIN:-opencode}
  EXTRA=(--dir "$PROJECT")
  MODEL=local/probe-model
  # V1 loads plugin files, not directories.
  [[ -d "$PLUGIN" ]] && PLUGIN=$PLUGIN/index.ts
  cat > "$H/.config/opencode/opencode.json" <<EOF
{
  "\$schema": "https://opencode.ai/config.json",
  "model": "$MODEL",
  "plugin": ["$PLUGIN"],
  "provider": {
    "local": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "Probe",
      "options": { "baseURL": "http://127.0.0.1:$PORT/v1" },
      "models": { "probe-model": { "name": "probe", "tool_call": true } }
    }
  }$MCP
}
EOF
fi

if [[ "$BIN" == */* && "$BIN" != /* ]]; then BIN=$PWD/$BIN; fi
cd "$PROJECT"
exit_code=0
# shellcheck disable=SC2086
timeout --kill-after=10s "${TMO:-180}" "$BIN" run "${EXTRA[@]}" ${DBG:-} --model "$MODEL" "Probe run: please run a command" \
  > "$WORK/out/stdout-$HOST.txt" 2> "$WORK/out/stderr-$HOST.txt" || exit_code=$?
echo "exit=$exit_code out=$WORK/out/$HOST.jsonl"
exit "$exit_code"
