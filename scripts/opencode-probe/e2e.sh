#!/usr/bin/env bash
# End-to-end check of the real aide plugin on OpenCode V1 and/or V2.
#
# For each host: builds the publishable package tree (copy-src), runs one
# offline session (fake model: shell, failing read, comment-heavy write) in a
# fresh Git project with AIDE_DEBUG=1 and `aide mcp` configured, then checks
# hook traces. V2 also runs persisted lifecycle assertions via its API.
#
# usage: e2e.sh LABEL=BINARY [LABEL=BINARY ...]
#   labels starting with v2 run as OpenCode V2, others as V1, e.g.
#   e2e.sh v1=$HOME/.opencode/bin/opencode v2=/tmp/oc2/node_modules/.bin/opencode
#
#   PROBE_WORK  scratch dir (default: mktemp)   AIDE_BIN  aide binary (default: .aide/bin/aide)
#   PROMPT      user prompt (default triggers the aide "debug" skill)
# Leaves projects in place so `aide mcp` + aide-web can be pointed at them.
set -u
if [[ $# == 0 ]]; then
  echo "Usage: $0 LABEL=BINARY [LABEL=BINARY ...]" >&2
  exit 2
fi
HERE=$(cd "$(dirname "$0")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
export PROBE_WORK=${PROBE_WORK:-$(mktemp -d -t aide-e2e.XXXXXX)}
AIDE_BIN=${AIDE_BIN:-$REPO/.aide/bin/aide}
PROMPT=${PROMPT:-"Probe run: please run a command, then debug this failing build"}
PKG=$REPO/packages/opencode-plugin
mkdir -p "$PROBE_WORK/out"

(cd "$PKG" && bun run copy-src >/dev/null) || { echo "copy-src failed"; exit 1; }

V1_EXPECT=(
  "opencode-v1 .*Registered [0-9]+ aide commands"
  "event session.created"
  "hook chat.system.transform .*injected=[1-9]"
  "hook tool.execute.before bash"
  "hook shell.env set=.*AIDE_PLATFORM"
  "hook tool.execute.after bash"
  # V1 does not call tool.execute.after when a tool fails (the failing read)
  "hook tool.execute.before read"
  "hook tool.execute.after write"
  "Queued Bash execute/shell"
  "Queued Write modify/file"
  "partial-memory .*Stored partial"
  "event session.idle"
)
# V1 1.19.x also calls the default export's setup() with its V1 context; it
# must be ignored, never start a V2 engine.
V1_REJECT="opencode-v2 .*setup: location="
V2_EXPECT=(
  "opencode-v2 .*setup: location="
  "registered [0-9]+ aide commands"
  "registered [0-9]+ aide skills with native skill tool"
  "hook session.prompt"
  "session ses_[^ ]* started"
  "hook session.context .*injected=[1-9]"
  "hook permission.evaluate shell"
  "hook tool.execute.before shell"
  "hook shell.create.before set=.*AIDE_PLATFORM"
  "hook tool.execute.after shell .*status=completed"
  "hook tool.execute.after read .*status=error"
  "hook tool.execute.after write"
  "Queued Bash execute/shell"
  "Queued Read consume/file"
  "Queued Write modify/file"
  "partial-memory .*Stored partial"
  "event session.step.ended .*usage=recorded"
  "event session.execution.succeeded"
  "cleanup: ending [1-9]"
  "cleanup: observations drained"
  "session end ses_[^ ]* ok"
)
COMMON_EXPECT=(
  "Matched [0-9]+ skills: .*debug"
)

fail=0
for spec in "$@"; do
  label=${spec%%=*}; bin=${spec#*=}
  if [[ "$spec" != *=* || ! "$label" =~ ^[a-zA-Z0-9][a-zA-Z0-9._-]*$ || ! -x "$bin" ]]; then
    echo "Invalid host specification: $spec" >&2
    exit 2
  fi
  if [[ "$bin" != /* ]]; then bin=$PWD/$bin; fi
  if [[ "$label" == v2* ]]; then plugin=$PKG; expect=("${V2_EXPECT[@]}" "${COMMON_EXPECT[@]}"); export OPENCODE_V2_BIN=$bin
  else plugin=$PKG/src/opencode/index.ts; expect=("${V1_EXPECT[@]}" "${COMMON_EXPECT[@]}"); export OPENCODE_V1_BIN=$bin; fi
  rm -rf "$PROBE_WORK/project-$label" "$PROBE_WORK/home-$label/.local/share/opencode/log"
  if [[ "$label" == v2* ]]; then
    rm -rf "$PROBE_WORK/project-$label-lifecycle" "$PROBE_WORK/home-$label-lifecycle"
  fi
  echo "== $label ($bin)"
  # V1 `run` intermittently stalls at startup ("init"), with any plugin;
  # one retry on timeout keeps the check about aide, not that.
  # V1 gets --print-logs: without it, V1 `run` under this script stalled at
  # startup before any plugin hook ran. V2 must not: with it, aide's detached
  # observation workers never ran. (Both observed; see FINDINGS.md.)
  if [[ "$label" == v2* ]]; then export DBG=${E2E_DBG_V2:-}; else export DBG=${E2E_DBG_V1:---print-logs}; fi
  run_exit=1
  for attempt in 1 2; do
    # Not via $(...): the backgrounded fake model would hold the capture pipe.
    AIDE_DEBUG=1 PROBE_GIT=1 PROBE_AIDE_BIN=$AIDE_BIN PROBE_PROMPT=$PROMPT TMO=${TMO:-120} \
      "$HERE/run.sh" "$label" "$plugin" > "$PROBE_WORK/out/run-$label.txt" 2>&1
    run_exit=$?
    grep "^exit=" "$PROBE_WORK/out/run-$label.txt"
    [[ "$label" != v2* && ( $run_exit == 124 || $run_exit == 137 ) && $attempt == 1 ]] || break
    echo "  (timed out; retrying once)"
    rm -rf "$PROBE_WORK/project-$label"
  done
  if [[ $run_exit != 0 ]]; then
    echo "  BAD   host exited with status $run_exit"
    fail=1
  fi
  sleep 3 # background observation worker
  log=$PROBE_WORK/project-$label/.aide/_logs/debug.log
  for re in "${expect[@]}"; do
    if grep -Eq -- "$re" "$log" 2>/dev/null; then echo "  ok    $re"
    else echo "  MISS  $re"; fail=1; fi
  done
  if [[ "$label" != v2* ]] && grep -Eq -- "$V1_REJECT" "$log" 2>/dev/null; then
    echo "  BAD   V2 setup ran on a V1 host"; fail=1
  fi
  if [[ "$label" == v2* && $run_exit == 0 ]]; then
    AIDE_DEBUG=1 PROBE_GIT=1 PROBE_AIDE_BIN=$AIDE_BIN PROBE_V2_LIFECYCLE=1 TMO=${TMO:-120} \
      "$HERE/run.sh" "$label-lifecycle" "$plugin" > "$PROBE_WORK/out/run-$label-lifecycle.txt" 2>&1
    if [[ $? == 0 ]]; then
      cat "$PROBE_WORK/out/stdout-$label-lifecycle.txt"
    else
      echo "  BAD   V2 lifecycle check failed; see $PROBE_WORK/out/stderr-$label-lifecycle.txt"
      fail=1
    fi
  fi
done
echo "work: $PROBE_WORK"
exit $fail
