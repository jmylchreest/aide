#!/usr/bin/env bash
# Keep the tagged backend's SDK and native libraries out of default builds.
set -euo pipefail
umask 077
if [[ $# != 0 || ${TMPDIR:-} != /* ]]; then
    echo "Set TMPDIR to an absolute private directory and run without arguments" >&2
    exit 2
fi

aide=$(cd "$(dirname "$0")/../.." && pwd)
version=v0.3.2
sdk=github.com/jmylchreest/indicis/go
stage=$(mktemp -d "$TMPDIR/indicis-$version.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
cd "$stage"
export GOWORK=off
go mod init aide.local/indicis-build >&2
go mod edit "-require=$sdk@$version"
go mod download "$sdk"
go work init . "$aide/aide" "$aide/aide-web"
export GOWORK="$stage/go.work"

# Catch workspace overrides or a transitive upgrade that selects another ABI.
for module in "$sdk" github.com/jmylchreest/indicis-go/lib/{darwin_amd64,darwin_arm64,linux_amd64,linux_arm64,windows_amd64}; do
    selected=$(go list -m "$module")
    if [[ $selected != "$module $version" ]]; then
        echo "Expected $module $version, got $selected" >&2
        exit 1
    fi
done
trap - EXIT
printf '%s/go.work\n' "$stage"
