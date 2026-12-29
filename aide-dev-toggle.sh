#!/usr/bin/env bash
# aide-dev-toggle.sh — Switch aide between local dev and published/marketplace mode
#
# Supports OpenCode, Claude Code, and Codex simultaneously.
#
# Usage:
#   ./aide-dev-toggle.sh          Toggle between dev <-> prod
#   ./aide-dev-toggle.sh dev      Switch to dev mode (build + local paths)
#   ./aide-dev-toggle.sh prod     Switch to prod mode (npm/marketplace)
#   ./aide-dev-toggle.sh status   Show current mode
#
# Dev mode:
#   OpenCode:
#     - Builds the Go binary to bin/aide with correct LDFLAGS
#     - Loads local source on v1 and the copied plugin package on v2
#     - Points opencode.json MCP at bin/aide-wrapper.ts
#   Claude Code:
#     - Builds the Go binary to bin/aide with correct LDFLAGS
#     - Patches installed_plugins.json installPath to this repo
#     - Symlinks .aide/bin/aide to local build
#   Codex:
#     - Points MCP directly at bin/aide and hooks at src/cli/index.ts
#     - Disables only the marketplace MCP server and leaves installed skills alone
#     - Saves the original setup under each config directory
#   Dashboard:
#     - Selects bin/aide-web for aide dashboard (restart required)
#
# Prod mode:
#   OpenCode:
#     - Points opencode.json plugin at @jmylchreest/aide-plugin
#     - Points opencode.json MCP at bunx @jmylchreest/aide-plugin mcp
#   Claude Code:
#     - Restores installed_plugins.json installPath to cached marketplace version
#     - Removes local .aide/bin/aide symlink (wrapper will re-download)
#   Codex:
#     - Restores saved MCP, hooks, plugin enablement, and skill copies
#   Dashboard:
#     - Removes the local selection so aide dashboard uses its published install
#
# Note: A Claude Code marketplace upgrade will overwrite the dev installPath,
# effectively reverting to prod. Re-run this script to switch back to dev.

set -euo pipefail

# Resolve both logical and physical paths for detection across symlinks/bind mounts
REPO_ROOT="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT_PHYS="$(cd "$(dirname "$0")" && pwd -P)"

# --- OpenCode config paths ---
OC_GLOBAL_CONFIG="${XDG_CONFIG_HOME:-$HOME/.config}/opencode/opencode.json"
OC_PROJECT_CONFIG="$REPO_ROOT/opencode.json"
DEV_MCP_CMD="$REPO_ROOT/bin/aide-wrapper.ts"

# --- Claude Code config paths ---
CC_PLUGINS_DIR="$HOME/.claude/plugins"
CC_INSTALLED="$CC_PLUGINS_DIR/installed_plugins.json"
CC_PLUGIN_KEY="aide@aide"
CC_MCP_JSON="$REPO_ROOT/.mcp.json"
WEB_DEV_PATH="$HOME/.aide/dashboard-dev.path"

# Colors
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[0;33m'
CYAN='\033[0;36m'
BOLD='\033[1m'
NC='\033[0m'

info()  { echo -e "${CYAN}[info]${NC}  $*"; }
ok()    { echo -e "${GREEN}[ok]${NC}    $*"; }
warn()  { echo -e "${YELLOW}[warn]${NC}  $*"; }
err()   { echo -e "${RED}[err]${NC}   $*" >&2; }

cx_run() {
    if ! command -v bun >/dev/null 2>&1; then
        err "Bun is required for Codex dev toggle support (run bun install in the repo)"
        return 1
    fi
    bun "$REPO_ROOT/scripts/codex-dev-toggle.ts" "$1" "$REPO_ROOT"
}

ag_run() {
    if ! command -v bun >/dev/null 2>&1; then
        err "Bun is required for Antigravity dev toggle support (run bun install in the repo)"
        return 1
    fi
    bun "$REPO_ROOT/scripts/antigravity-dev-toggle.ts" "$1" "$REPO_ROOT"
}

web_validate() {
    if [[ -f "$WEB_DEV_PATH" ]]; then
        local selected
        selected=$(cat "$WEB_DEV_PATH")
        if [[ "$selected" == /*/bin/aide-web && ! -e "${selected%/bin/aide-web}" ]]; then
            return 0
        fi
        if [[ "$selected" != "$REPO_ROOT_PHYS/bin/aide-web" && "$selected" != "$REPO_ROOT/bin/aide-web" && ! "$selected" -ef "$REPO_ROOT/bin/aide-web" ]]; then
            printf 'Dashboard dev mode belongs to %s.\n' "$selected" >&2
            if [[ "$selected" == /*/bin/aide-web ]]; then
                printf 'To switch checkouts, run\n  %q prod &&\n  %q dev\n' \
                    "${selected%/bin/aide-web}/aide-dev-toggle.sh" "$REPO_ROOT/aide-dev-toggle.sh" >&2
            fi
            return 1
        fi
    fi
}

web_patch() {
    web_validate
    if [[ "$1" == "dev" ]]; then
        mkdir -p "$(dirname "$WEB_DEV_PATH")"
        printf '%s\n' "$REPO_ROOT_PHYS/bin/aide-web" > "$WEB_DEV_PATH"
        ok "Dashboard -> dev (aide dashboard uses bin/aide-web)"
    else
        rm -f "$WEB_DEV_PATH"
        ok "Dashboard -> prod (aide dashboard uses the published install)"
    fi
}

# --------------------------------------------------------------------------
# OpenCode: Detect current mode from a config file
# --------------------------------------------------------------------------
oc_run() {
    bun "$REPO_ROOT/scripts/opencode-dev-toggle.ts" "$1" "$REPO_ROOT_PHYS" "${@:2}"
}

oc_detect_mode() {
    oc_run mode "$1"
}

# --------------------------------------------------------------------------
# Claude Code: Detect current mode from installed_plugins.json
# --------------------------------------------------------------------------
cc_detect_mode() {
    if [[ ! -f "$CC_INSTALLED" ]]; then
        echo "not-installed"
        return
    fi

    local install_path
    install_path=$(python3 -c "
import json, sys
try:
    d = json.load(open('$CC_INSTALLED'))
    entries = d.get('plugins', {}).get('$CC_PLUGIN_KEY', [])
    if entries:
        print(entries[0].get('installPath', ''))
except Exception:
    pass
" 2>/dev/null)

    # Resolve before comparing. installPath may be recorded under any spelling
    # of this tree (a ~/src symlink onto a data volume); enumerating two known
    # spellings misses a third, so compare resolved identities instead. Falls
    # back to the raw value when the directory no longer exists.
    local install_real
    install_real="$(cd "$install_path" 2>/dev/null && pwd -P)" || install_real=""
    [[ -z "$install_real" ]] && install_real="$install_path"

    if [[ -z "$install_path" ]]; then
        echo "not-installed"
    elif [[ "$install_real" == "$REPO_ROOT_PHYS" ]]; then
        echo "dev"
    elif [[ "$install_path" == *"plugins/cache"* ]]; then
        echo "prod"
    else
        echo "unknown"
    fi
}

# --------------------------------------------------------------------------
# Claude Code: Get the latest cached (prod) install path
# --------------------------------------------------------------------------
cc_get_prod_path() {
    python3 -c "
import json, os, sys

installed_path = '$CC_INSTALLED'
plugin_key = '$CC_PLUGIN_KEY'
cache_base = '$CC_PLUGINS_DIR/cache/aide/aide'

# First check if there is a non-dev installPath already stored
try:
    d = json.load(open(installed_path))
    entries = d.get('plugins', {}).get(plugin_key, [])
    if entries:
        p = entries[0].get('installPath', '')
        if 'plugins/cache' in p and os.path.isdir(p):
            print(p)
            sys.exit(0)
except Exception:
    pass

# Fall back: find the latest versioned dir in cache
if os.path.isdir(cache_base):
    versions = sorted(
        [v for v in os.listdir(cache_base) if os.path.isdir(os.path.join(cache_base, v))],
        key=lambda v: [int(x) if x.isdigit() else 0 for x in v.split('.')],
        reverse=True,
    )
    if versions:
        print(os.path.join(cache_base, versions[0]))
        sys.exit(0)

sys.exit(1)
" 2>/dev/null
}

# --------------------------------------------------------------------------
# Build the Go binaries (aide + aide-web)
# --------------------------------------------------------------------------
build_binary() {
    info "Building aide binary..."
    if ! make -C "$REPO_ROOT" build 2>&1; then
        err "Go build failed"
        return 1
    fi

    if [[ ! -x "$REPO_ROOT/bin/aide" ]]; then
        err "Binary not found at bin/aide after build"
        return 1
    fi

    local version
    version=$("$REPO_ROOT/bin/aide" version 2>/dev/null | grep -oE '[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.+]+)?' | head -1 || echo "unknown")
    ok "Built bin/aide ${BOLD}v${version}${NC}"

    info "Building aide-web binary..."
    if ! make -C "$REPO_ROOT" build-web 2>&1; then
        err "aide-web build failed"
        return 1
    elif [[ -x "$REPO_ROOT/bin/aide-web" ]]; then
        ok "Built bin/aide-web"
    else
        err "Binary not found at bin/aide-web after build"
        return 1
    fi

    # Switch hook resolution only after both builds succeed.
    mkdir -p "$REPO_ROOT/.aide/bin"
    local cli="$REPO_ROOT/.aide/bin/aide"
    if [[ -e "$cli" || -L "$cli" ]]; then
        info "Preserving existing $cli"
        return 0
    fi
    ln -s "$REPO_ROOT/bin/aide" "$cli"
    ok "Symlinked .aide/bin/aide -> bin/aide"
}

# OpenCode V2 looks inside the copied package first. Keep any downloaded CLI
# for the return to prod, and release only a link that points at this build.
PKG_BINARY="$REPO_ROOT/packages/opencode-plugin/bin/aide"
PKG_BINARY_BAK="$PKG_BINARY.prod-bak"

link_dev_binary() {
    if [[ -L "$PKG_BINARY" && "$PKG_BINARY" -ef "$REPO_ROOT/bin/aide" ]]; then
        return 0
    fi
    if [[ -e "$PKG_BINARY" || -L "$PKG_BINARY" ]]; then
        if [[ -e "$PKG_BINARY_BAK" || -L "$PKG_BINARY_BAK" ]]; then
            err "Cannot back up $PKG_BINARY because $PKG_BINARY_BAK already exists"
            return 1
        fi
        mv "$PKG_BINARY" "$PKG_BINARY_BAK"
    fi
    if ! ln -s "$REPO_ROOT_PHYS/bin/aide" "$PKG_BINARY"; then
        restore_prod_binary
        return 1
    fi
}

restore_prod_binary() {
    if [[ -L "$PKG_BINARY" && "$(readlink "$PKG_BINARY")" == "$REPO_ROOT_PHYS/bin/aide" ]]; then
        unlink "$PKG_BINARY"
    fi
    if [[ ! -e "$PKG_BINARY" && ! -L "$PKG_BINARY" && ( -e "$PKG_BINARY_BAK" || -L "$PKG_BINARY_BAK" ) ]]; then
        mv "$PKG_BINARY_BAK" "$PKG_BINARY"
    fi
}

# --------------------------------------------------------------------------
# Claude Code: Patch installed_plugins.json between dev and prod
# --------------------------------------------------------------------------
cc_patch_plugins() {
    local target_mode="$1"

    if [[ ! -f "$CC_INSTALLED" ]]; then
        warn "Claude Code installed_plugins.json not found — skipping"
        return
    fi

    local current
    current=$(cc_detect_mode)

    if [[ "$current" == "not-installed" ]]; then
        warn "aide plugin not found in Claude Code — skipping"
        return
    fi

    if [[ "$current" == "$target_mode" ]]; then
        ok "Claude Code plugin already in ${BOLD}$target_mode${NC} mode"
        return
    fi

    # Create backup
    cp "$CC_INSTALLED" "${CC_INSTALLED}.bak"

    if [[ "$target_mode" == "dev" ]]; then
        # Save the current prod path for later restoration
        local prod_path
        prod_path=$(cc_get_prod_path) || true
        if [[ -n "$prod_path" ]]; then
            echo "$prod_path" > "$REPO_ROOT/.claude-prod-path"
        fi

        python3 -c "
import json

installed_path = '$CC_INSTALLED'
plugin_key = '$CC_PLUGIN_KEY'
dev_path = '$REPO_ROOT'

try:
    with open(installed_path, 'r') as f:
        d = json.load(f)
except json.JSONDecodeError as e:
    import sys
    print(f'error: {installed_path} is not valid JSON (line {e.lineno} col {e.colno}): {e.msg}', file=sys.stderr)
    sys.exit(1)

entries = d.get('plugins', {}).get(plugin_key, [])
if entries:
    entries[0]['installPath'] = dev_path

with open(installed_path, 'w') as f:
    json.dump(d, f, indent=2)
    f.write('\n')
"
        ok "Claude Code plugin -> ${BOLD}dev${NC} mode (installPath -> repo)"

        # Sync plugin.json to all cache locations so Claude Code picks up
        # hook command changes (it reads hooks from the cache, not installPath)
        if [[ -f "$REPO_ROOT/.claude-plugin/plugin.json" ]]; then
            local cache_plugin
            for cache_plugin in \
                "$CC_PLUGINS_DIR/marketplaces/aide/.claude-plugin/plugin.json" \
                "$CC_PLUGINS_DIR"/cache/aide/aide/*/.claude-plugin/plugin.json; do
                if [[ -f "$cache_plugin" ]]; then
                    # Back up original so prod toggle can restore it
                    if [[ ! -f "${cache_plugin}.prod-bak" ]]; then
                        cp "$cache_plugin" "${cache_plugin}.prod-bak"
                    fi
                    cp "$REPO_ROOT/.claude-plugin/plugin.json" "$cache_plugin"
                fi
            done
            ok "Synced plugin.json -> plugin caches"

            # Sync hook source files AND top-level skills/ — Claude Code resolves
            # CLAUDE_PLUGIN_ROOT to the cache dir, not installPath, so hooks
            # and skills are both read from the cache.
            local cache_dir
            for cache_dir in \
                "$CC_PLUGINS_DIR/marketplaces/aide" \
                "$CC_PLUGINS_DIR"/cache/aide/aide/*/; do
                if [[ -d "$cache_dir" ]]; then
                    for subdir in hooks lib core; do
                        if [[ -d "$REPO_ROOT/src/$subdir" ]]; then
                            # Back up prod originals (once) so prod toggle can restore
                            if [[ -d "$cache_dir/src/$subdir" && ! -d "$cache_dir/src/${subdir}.prod-bak" ]]; then
                                cp -a "$cache_dir/src/$subdir" "$cache_dir/src/${subdir}.prod-bak"
                            fi
                            mkdir -p "$cache_dir/src/$subdir"
                            rsync -a --delete "$REPO_ROOT/src/$subdir/" "$cache_dir/src/$subdir/"
                        fi
                    done
                    # Skills live at the plugin root (skills/), not under src/.
                    if [[ -d "$REPO_ROOT/skills" ]]; then
                        if [[ -d "$cache_dir/skills" && ! -d "$cache_dir/skills.prod-bak" ]]; then
                            cp -a "$cache_dir/skills" "$cache_dir/skills.prod-bak"
                        fi
                        mkdir -p "$cache_dir/skills"
                        rsync -a --delete "$REPO_ROOT/skills/" "$cache_dir/skills/"
                    fi
                fi
            done
            ok "Synced hook sources + skills -> plugin caches"
        fi
    else
        # Restore original prod path
        local prod_path=""
        if [[ -f "$REPO_ROOT/.claude-prod-path" ]]; then
            prod_path=$(cat "$REPO_ROOT/.claude-prod-path")
        fi
        if [[ -z "$prod_path" ]] || [[ ! -d "$prod_path" ]]; then
            prod_path=$(cc_get_prod_path) || true
        fi
        if [[ -z "$prod_path" ]]; then
            err "Cannot determine Claude Code prod install path"
            return 1
        fi

        python3 -c "
import json

installed_path = '$CC_INSTALLED'
plugin_key = '$CC_PLUGIN_KEY'
prod_path = '$prod_path'

try:
    with open(installed_path, 'r') as f:
        d = json.load(f)
except json.JSONDecodeError as e:
    import sys
    print(f'error: {installed_path} is not valid JSON (line {e.lineno} col {e.colno}): {e.msg}', file=sys.stderr)
    sys.exit(1)

entries = d.get('plugins', {}).get(plugin_key, [])
if entries:
    entries[0]['installPath'] = prod_path

with open(installed_path, 'w') as f:
    json.dump(d, f, indent=2)
    f.write('\n')
"
        ok "Claude Code plugin -> ${BOLD}prod${NC} mode (installPath -> cache)"
        rm -f "$REPO_ROOT/.claude-prod-path"

        # Restore original plugin.json in cache locations
        local cache_plugin
        for cache_plugin in \
            "$CC_PLUGINS_DIR/marketplaces/aide/.claude-plugin/plugin.json" \
            "$CC_PLUGINS_DIR"/cache/aide/aide/*/.claude-plugin/plugin.json; do
            if [[ -f "${cache_plugin}.prod-bak" ]]; then
                mv "${cache_plugin}.prod-bak" "$cache_plugin"
            fi
        done
        ok "Restored plugin.json in plugin caches"

        # Restore original hook sources AND skills/ from backups
        local cache_dir
        for cache_dir in \
            "$CC_PLUGINS_DIR/marketplaces/aide" \
            "$CC_PLUGINS_DIR"/cache/aide/aide/*/; do
            if [[ -d "$cache_dir" ]]; then
                for subdir in hooks lib core; do
                    if [[ -d "$cache_dir/src/${subdir}.prod-bak" ]]; then
                        rm -rf "$cache_dir/src/$subdir"
                        mv "$cache_dir/src/${subdir}.prod-bak" "$cache_dir/src/$subdir"
                    fi
                done
                if [[ -d "$cache_dir/skills.prod-bak" ]]; then
                    rm -rf "$cache_dir/skills"
                    mv "$cache_dir/skills.prod-bak" "$cache_dir/skills"
                fi
            fi
        done
        ok "Restored hook sources + skills in plugin caches"
    fi
}

# --------------------------------------------------------------------------
# Claude Code: Patch .mcp.json between dev and prod
# --------------------------------------------------------------------------
cc_patch_mcp() {
    local target_mode="$1"

    if [[ ! -f "$CC_MCP_JSON" ]]; then
        warn ".mcp.json not found — skipping"
        return
    fi

    if [[ "$target_mode" == "dev" ]]; then
        python3 -c "
import json

mcp_path = '$CC_MCP_JSON'
dev_cmd = '$DEV_MCP_CMD'

try:
    with open(mcp_path, 'r') as f:
        cfg = json.load(f)
except json.JSONDecodeError as e:
    import sys
    print(f'error: {mcp_path} is not valid JSON (line {e.lineno} col {e.colno}): {e.msg}', file=sys.stderr)
    sys.exit(1)

aide = cfg.get('mcpServers', {}).get('aide', {})
if aide:
    aide['command'] = 'bun'
    aide['args'] = [dev_cmd, 'mcp']

with open(mcp_path, 'w') as f:
    json.dump(cfg, f, indent=2)
    f.write('\n')
"
        ok ".mcp.json -> ${BOLD}dev${NC} mode"
    else
        # In prod mode, remove the aide entry from .mcp.json entirely.
        # The marketplace plugin's plugin.json defines the MCP server;
        # having it in .mcp.json too overrides the plugin and bypasses
        # CLAUDE_PLUGIN_ROOT / the wrapper's version-check logic.
        python3 -c "
import json, os

mcp_path = '$CC_MCP_JSON'

try:
    with open(mcp_path, 'r') as f:
        cfg = json.load(f)
except json.JSONDecodeError as e:
    import sys
    print(f'error: {mcp_path} is not valid JSON (line {e.lineno} col {e.colno}): {e.msg}', file=sys.stderr)
    sys.exit(1)

servers = cfg.get('mcpServers', {})
servers.pop('aide', None)

if servers:
    cfg['mcpServers'] = servers
    with open(mcp_path, 'w') as f:
        json.dump(cfg, f, indent=2)
        f.write('\n')
else:
    # No servers left — remove the file
    os.remove(mcp_path)
"
        ok ".mcp.json -> ${BOLD}prod${NC} mode (aide entry removed, managed by plugin)"
    fi
}

# --------------------------------------------------------------------------
# Status
# --------------------------------------------------------------------------
show_status() {
    echo ""
    echo -e "${BOLD}aide dev mode status${NC}"

    # --- OpenCode ---
    echo ""
    echo -e "  ${BOLD}OpenCode${NC}"
    for cfg_path in "$OC_GLOBAL_CONFIG" "$OC_PROJECT_CONFIG"; do
        local label
        if [[ "$cfg_path" == "$OC_GLOBAL_CONFIG" ]]; then
            label="Global  (~/.config/opencode/opencode.json)"
        else
            label="Project (opencode.json)"
        fi

        if [[ ! -f "$cfg_path" ]]; then
            echo -e "    $label: ${YELLOW}not found${NC}"
            continue
        fi

        local mode
        mode=$(oc_run status "$cfg_path")
        case "$mode" in
            dev)  echo -e "    $label: ${GREEN}dev${NC}" ;;
            "dev (owned by "*) printf '    %s: %s\n' "$label" "$mode" ;;
            prod) echo -e "    $label: ${CYAN}prod${NC}" ;;
            *)    echo -e "    $label: ${YELLOW}unknown${NC}" ;;
        esac
    done

    # --- Claude Code ---
    echo ""
    echo -e "  ${BOLD}Claude Code${NC}"
    local cc_mode
    cc_mode=$(cc_detect_mode)
    case "$cc_mode" in
        dev)           echo -e "    Plugin:  ${GREEN}dev${NC} (installPath -> repo)" ;;
        prod)          echo -e "    Plugin:  ${CYAN}prod${NC} (installPath -> cache)" ;;
        not-installed) echo -e "    Plugin:  ${YELLOW}not installed${NC}" ;;
        *)             echo -e "    Plugin:  ${YELLOW}unknown${NC}" ;;
    esac

    if [[ -f "$CC_MCP_JSON" ]]; then
        if grep -q "$REPO_ROOT" "$CC_MCP_JSON" 2>/dev/null || grep -q "aide-wrapper" "$CC_MCP_JSON" 2>/dev/null; then
            echo -e "    .mcp.json: ${GREEN}dev${NC}"
        elif grep -q "npx" "$CC_MCP_JSON" 2>/dev/null; then
            echo -e "    .mcp.json: ${CYAN}prod${NC}"
        else
            echo -e "    .mcp.json: ${YELLOW}unknown${NC}"
        fi
    fi

    # --- Codex ---
    echo ""
    echo -e "  ${BOLD}Codex${NC}"
    cx_run status

    # --- Antigravity ---
    echo ""
    echo -e "  ${BOLD}Antigravity${NC}"
    ag_run status

    echo ""
    echo -e "  ${BOLD}Dashboard${NC}"
    if [[ -f "$WEB_DEV_PATH" ]]; then
        echo -e "    Mode: ${GREEN}dev${NC} ($(cat "$WEB_DEV_PATH"))"
    else
        echo -e "    Mode: ${CYAN}prod${NC} (published install)"
    fi

    # --- Shared ---
    echo ""
    echo -e "  ${BOLD}Shared${NC}"

    if [[ -x "$REPO_ROOT/bin/aide" ]]; then
        local version
        version=$("$REPO_ROOT/bin/aide" version 2>/dev/null | head -1 || echo "unknown")
        echo -e "    Binary:   ${GREEN}$version${NC}"
    else
        echo -e "    Binary:   ${YELLOW}not built${NC}"
    fi

    if [[ -x "$REPO_ROOT/bin/aide-web" ]]; then
        echo -e "    Web:      ${GREEN}built${NC}"
    else
        echo -e "    Web:      ${YELLOW}not built${NC}"
    fi

    if [[ -L "$REPO_ROOT/.aide/bin/aide" ]]; then
        local target
        target=$(readlink "$REPO_ROOT/.aide/bin/aide" 2>/dev/null || echo "?")
        echo -e "    Symlink:  .aide/bin/aide -> $target"
    fi

    echo ""
}

# --------------------------------------------------------------------------
# Main
# --------------------------------------------------------------------------
ACTION="${1:-}"

# Determine target mode
case "$ACTION" in
    dev)
        TARGET="dev"
        ;;
    prod|package|npm)
        TARGET="prod"
        ;;
    status|info)
        show_status
        exit 0
        ;;
    "")
        # No argument: toggle only when installed platforms agree.
        oc_mode=$(oc_detect_mode "$OC_GLOBAL_CONFIG")
        cc_mode=$(cc_detect_mode)
        cx_mode=$(cx_run mode)
        ag_mode=$(ag_run mode)
        web_mode="prod"
        [[ -f "$WEB_DEV_PATH" ]] && web_mode="dev"

        # Normalise: treat not-installed/unknown as "ignore" for consensus
        current=""
        for mode in "$oc_mode" "$cc_mode" "$cx_mode" "$ag_mode" "$web_mode"; do
            [[ "$mode" == "unknown" || "$mode" == "not-installed" ]] && continue
            if [[ "$mode" == "mixed" || ( -n "$current" && "$mode" != "$current" ) ]]; then
                err "Modes disagree: OpenCode=$oc_mode Claude Code=$cc_mode Codex=$cx_mode Antigravity=$ag_mode Dashboard=$web_mode"
                err "Use an explicit target to resolve: $0 dev  OR  $0 prod"
                show_status
                exit 1
            fi
            current="$mode"
        done
        if [[ "$current" == "dev" ]]; then
            TARGET="prod"
        else
            TARGET="dev"
        fi
        ;;
    *)
        echo "Usage: $0 [dev|prod|status]"
        exit 1
        ;;
esac

# Validate Codex and Antigravity config and snapshot ownership before changing other platforms.
cx_run mode >/dev/null
ag_run mode >/dev/null
oc_run validate "$OC_GLOBAL_CONFIG" "$OC_PROJECT_CONFIG"
web_validate

echo ""
echo -e "${BOLD}Switching to ${TARGET} mode${NC}"
echo ""

# Build if switching to dev
if [[ "$TARGET" == "dev" ]]; then
    build_binary
    echo ""
fi

# --- OpenCode ---
echo -e "${BOLD}OpenCode${NC}"
if [[ "$TARGET" == "dev" ]]; then
    # OpenCode v2 loads the built package directory. Legacy hosts read the source file.
    (cd "$REPO_ROOT/packages/opencode-plugin" && bun run copy-src)
    link_dev_binary
    # OpenCode also reports the version as "opencode v2.6.7".
    oc_version="$(opencode --version 2>/dev/null || true)"
    if [[ "$oc_version" =~ (^|[^0-9.])v?2\.[0-9] ]]; then
        export AIDE_TOGGLE_V2=1
    fi
fi
oc_run "$TARGET" "$OC_GLOBAL_CONFIG" "$OC_PROJECT_CONFIG"
echo ""

# --- Claude Code ---
echo -e "${BOLD}Claude Code${NC}"
cc_patch_plugins "$TARGET"
cc_patch_mcp "$TARGET"

# --- Codex ---
echo ""
echo -e "${BOLD}Codex${NC}"
cx_run "$TARGET"

# --- Antigravity ---
echo ""
echo -e "${BOLD}Antigravity${NC}"
ag_run "$TARGET"

echo ""
echo -e "${BOLD}Dashboard${NC}"
web_patch "$TARGET"

# Clean up .aide/bin/aide symlink when going to prod
if [[ "$TARGET" == "prod" ]]; then
    restore_prod_binary
    if [[ -L "$REPO_ROOT/.aide/bin/aide" ]]; then
        local_target=$(readlink "$REPO_ROOT/.aide/bin/aide" 2>/dev/null || echo "")
        if [[ "$local_target" == "$REPO_ROOT/bin/aide" ]]; then
            rm -f "$REPO_ROOT/.aide/bin/aide"
            ok "Removed local .aide/bin/aide symlink (wrapper will re-download)"
        fi
    fi
fi

echo ""
show_status
info "Restart the dashboard with aide dashboard to pick up its selected build"

if [[ "$TARGET" == "dev" ]]; then
    info "Restart OpenCode, Claude Code, and/or Codex to pick up changes"
else
    info "Restart OpenCode, Claude Code, and/or Codex to pick up changes"
    info "Run ${BOLD}./aide-dev-toggle.sh dev${NC} to switch back"
fi
