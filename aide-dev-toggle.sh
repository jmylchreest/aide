#!/usr/bin/env bash
# Compatibility entry point. Keep the caller's checkout when invoked via a symlink.
set -eu
repo="$(cd "$(dirname "$0")" && pwd -P)"
exec bun "$repo/scripts/dev-toggle.ts" --repo "$repo" "$@"
