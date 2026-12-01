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
#   PROBE_AIDE_BIN   aide binary: put on PATH and register `aide mcp` as the MCP server
#   PROBE_GIT=1      make the project a git repo (aide only initialises in projects)
#   PROBE_PROMPT     user prompt (default "Probe run: please run a command")
#   PROBE_PROJECT    project directory (default $PROBE_WORK/project-<host>)
#   PROBE_SHELL_CMD  command the fake model runs (e.g. "aide state set mode autopilot")
#   TMO              run timeout in seconds (default 180)
#   DBG              extra opencode flags, e.g. --print-logs
#
# Isolation: HOME and the XDG config/data/state/cache vars are set (V2 ignores
# $HOME). XDG_RUNTIME_DIR is left alone: aide puts its sockets there and long
# scratch paths overflow the 108-byte socket limit. V2 runs with
# --standalone so it never touches the shared background service on :49374.
# Output lands in $PROBE_WORK/out/<host>.jsonl.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
HOST=${1:?usage: run.sh v1|v2 [plugin-path]}
PLUGIN=${2:-$HERE/probe}
WORK=${PROBE_WORK:-$(mktemp -d -t opencode-probe.XXXXXX)}
H=$WORK/home-$HOST
PROJECT=${PROBE_PROJECT:-$WORK/project-$HOST}
mkdir -p "$H/.config/opencode" "$WORK/out" "$PROJECT"
if [[ -n "${PROBE_GIT:-}" && ! -d "$PROJECT/.git" ]]; then
  git -C "$PROJECT" init -q && echo "# probe project" > "$PROJECT/README.md" &&
    git -C "$PROJECT" add README.md &&
    git -C "$PROJECT" -c user.email=probe@example.invalid -c user.name=probe commit -qm init
fi
export PROBE_WRITE_PATH=$PROJECT/probe-written.ts
[[ -n "${PROBE_GIT:-}" ]] && export PROBE_READ_PATH=$PROJECT/probe-missing.txt

# V1-shaped MCP entry (what aide's installer writes); V2 accepts it too.
MCP=""
if [[ -n "${PROBE_MCP:-}" ]]; then
  MCP=",
  \"mcp\": { \"aide\": { \"type\": \"local\", \"command\": [\"bun\", \"$HERE/mini-mcp.ts\", \"$WORK/out/mcp-$HOST.log\"],
    \"environment\": { \"AIDE_FORCE_INIT\": \"1\" }, \"enabled\": true } }"
fi
if [[ -n "${PROBE_AIDE_BIN:-}" ]]; then
  export PATH="$(dirname "$PROBE_AIDE_BIN"):$PATH"
  MCP=",
  \"mcp\": { \"aide\": { \"type\": \"local\", \"command\": [\"$PROBE_AIDE_BIN\", \"mcp\"],
    \"environment\": { \"AIDE_DEBUG\": \"${AIDE_DEBUG:-0}\" }, \"enabled\": true } }"
fi
[[ -n "${PROBE_EXTRA:-}" ]] && MCP="$MCP,
  $PROBE_EXTRA"

if [[ "$HOST" == v2* ]]; then
  PORT=4999
  BIN=${OPENCODE_V2_BIN:-$WORK/v2pkg/node_modules/.bin/opencode}
  EXTRA="--standalone --auto"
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
  PORT=4998
  BIN=${OPENCODE_V1_BIN:-opencode}
  EXTRA=""
  MODEL=local/probe-model
  # V1 loads plugin files, not directories.
  [[ -d "$PLUGIN" && -f "$PLUGIN/index.ts" ]] && PLUGIN=$PLUGIN/index.ts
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

export HOME=$H XDG_CONFIG_HOME=$H/.config XDG_DATA_HOME=$H/.local/share \
  XDG_STATE_HOME=$H/.local/state XDG_CACHE_HOME=$H/.cache
export PROBE_OUT=$WORK/out OUT=$WORK/out LABEL=$HOST PORT \
  OPENCODE_DISABLE_AUTOUPDATE=1
rm -f "$WORK/out/$HOST.jsonl" "$WORK/out/requests-$HOST.jsonl"

bun "$HERE/fake-llm.ts" & LLM=$!
trap 'kill $LLM 2>/dev/null' EXIT
sleep 1
cd "$PROJECT"
# shellcheck disable=SC2086
timeout "${TMO:-180}" "$BIN" run $EXTRA ${DBG:-} --model "$MODEL" "${PROBE_PROMPT:-Probe run: please run a command}" \
  > "$WORK/out/stdout-$HOST.txt" 2> "$WORK/out/stderr-$HOST.txt"
echo "exit=$? out=$WORK/out/$HOST.jsonl"
