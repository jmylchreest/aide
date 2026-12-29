#!/usr/bin/env bash
# Prepare the 0.3.0 Go SDK and minimal libraries before go/v0.3.0 is published.
# Supply an Indicis checkout containing the release commit and the directory
# containing native-release.json, *.gz and ranked/ from the same qualification.
# One source is the Indicis checkout's target/qualification/030/rebuilt/.
# Use a private TMPDIR. Each run creates a fresh workspace there. Remove its
# directory once all tests have finished. No checkout or module pins change.
#
# work=$(bash scripts/indicis/prepare-release.sh "$indicis" "$artifacts") &&
#   GOWORK="$work" go test -tags indicis_backend ./aide/pkg/store
set -euo pipefail
umask 077
if [[ $# != 2 || ${TMPDIR:-} != /* ]]; then
    echo "Set TMPDIR to an absolute directory and supply INDICIS_CHECKOUT NATIVE_ARTIFACTS" >&2
    exit 2
fi

aide=$(cd "$(dirname "$0")/../.." && pwd)
source_tree=$(cd -- "$1" && pwd)
artifacts=$(cd -- "$2" && pwd)
revision=b5e69a5f50598b620c0f85c568cdcafa38bcdb12
manifest=d3d63c47d24c080b045752af372548d01b3bc07a12362e2015cebf7450c8a259
stage=$(mktemp -d "$TMPDIR/indicis-0.3.0.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
cd "$stage"
git --no-replace-objects -C "$source_tree" archive "$revision" -- \
    go embed/go crates/indicis/tests scripts/{stage-native,native_release}.py | tar -xf -

# The upstream installer verifies every compressed library against this
# manifest and checks the version and engine revision before staging modules.
mkdir artifacts
cp "$artifacts/native-release.json" artifacts/
printf '%s  artifacts/native-release.json\n' "$manifest" | sha256sum --check >&2
ln -s "$artifacts"/*.gz "$artifacts/ranked" artifacts/
python3 -B scripts/stage-native.py artifacts v0.3.0 "$revision" --install .
# Keep Go independent of the original artifacts after staging.
unlink artifacts/ranked
for image in artifacts/*.gz; do unlink "$image"; done
GOWORK=off go work init "$aide/aide" "$aide/aide-web" ./go ./embed/go
export GOWORK="$stage/go.work"
for dir in lib/*; do
    go work edit "-replace=github.com/jmylchreest/indicis-go/$dir=./$dir"
done
trap - EXIT
printf '%s/go.work\n' "$stage"
