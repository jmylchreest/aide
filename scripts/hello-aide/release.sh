#!/usr/bin/env bash
set -euo pipefail
umask 077
repo=jmylchreest/aide
json=$(gh api "repos/$repo/releases/latest")
tag=$(jq -r .tag_name <<<"$json")
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
dir=$(mktemp -d "$PWD/hello-aide-$tag-XXXXXX")
trap 'rm -rf -- "$dir"' EXIT
for name in aide aide-web; do
  asset="$name-linux-amd64"
  digest=$(jq -er --arg asset "$asset" '.assets[] | select(.name==$asset) | .digest' <<<"$json")
  gh release download "$tag" -R "$repo" -p "$asset" -O "$dir/$name"
  echo "${digest#sha256:}  $dir/$name" | sha256sum --check >&2
  chmod 700 "$dir/$name"
done
echo "${tag#v}" > "$dir/version"
trap - EXIT
echo "$dir"
