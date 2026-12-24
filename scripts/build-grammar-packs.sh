#!/usr/bin/env bash
# Build the same native grammar packs for integration tests and releases.
set -euo pipefail

repo_root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p staging dist
build_dir=$(mktemp -d)
trap 'rm -rf "$build_dir"' EXIT

cc=(clang)
cxx=(clang++)
link=(-shared)
if [[ -n ${ZIG_TARGET:-} ]]; then
  cc=(zig cc -target "$ZIG_TARGET")
  cxx=(zig c++ -target "$ZIG_TARGET")
  if [[ $OS_NAME == darwin ]]; then
    link=(-dynamiclib)
  fi
elif [[ $OS_NAME == darwin ]]; then
  target=$ARCH
  [[ $target != amd64 ]] || target=x86_64
  cc+=( -arch "$target" )
  cxx+=( -arch "$target" )
  link=(-dynamiclib)
fi
if [[ $OS_NAME == linux ]]; then
  link+=(-Wl,--strip-all)
fi

# Resolve releases once, and let matrix generation failures stop the build.
bash "$repo_root/scripts/generate-grammar-matrix.sh" --print > "$build_dir/matrix"
while IFS='|' read -r name repo _symbol tag source_dir; do
  stage="staging/$name"
  lib="$stage/grammar$EXT"
  mkdir -p "$stage"
  # Some upstreams publish from a moving branch. A tag name alone cannot
  # identify the sources of a cached library.
  url="https://github.com/$repo.git"
  revision=$(git ls-remote --exit-code "$url" "refs/heads/$tag" "refs/tags/$tag" "refs/tags/$tag^{}" |
    awk '/\^\{\}$/ { peeled=$1 } /refs\/heads\// { branch=$1 } { sha=$1 } END {print branch ? branch : (peeled ? peeled : sha)}')
  if [[ ! -f $lib || ! -f $stage.source || $(cat "$stage.source") != "$repo@$revision" ]]; then
    checkout="$build_dir/$name"
    git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$tag" "$url" "$checkout"
    revision=$(git -C "$checkout" rev-parse HEAD)
    src="$checkout/${source_dir:-src}"
    if [[ ! -f $src/parser.c ]]; then
      # Some upstreams publish generated C only in their release source archive.
      asset=${repo##*/}-$tag.tar.gz
      if [[ $name == swift ]]; then asset=tree-sitter-swift.tar.gz; fi
      curl -fsSL --retry 3 "https://github.com/$repo/releases/download/$tag/$asset" -o "$checkout/generated.tar.gz"
      python3 - "$checkout/generated.tar.gz" "$src" <<'PYTHON'
import pathlib, re, shutil, sys, tarfile

with tarfile.open(sys.argv[1]) as archive:
    for entry in archive:
        match = re.fullmatch(r"(?:\./)?src/(parser\.c|tree_sitter/[A-Za-z0-9_]+\.h)", entry.name)
        if match and entry.isfile():
            target = pathlib.Path(sys.argv[2], match[1])
            target.parent.mkdir(parents=True, exist_ok=True)
            with archive.extractfile(entry) as source, target.open("wb") as dest:
                shutil.copyfileobj(source, dest)
PYTHON
    fi
    flags=(-fPIC -O2 -I "$src" -I "$checkout/src")
    objects=()
    for source in "$src/parser.c" "$src/scanner.c" "$src/scanner.cc" "$src/scanner.cpp"; do
      [[ -f $source ]] || continue
      compiler=("${cc[@]}")
      if [[ $source != *.c ]]; then compiler=("${cxx[@]}"); fi
      object="$checkout/$(basename "$source").o"
      "${compiler[@]}" "${flags[@]}" -c "$source" -o "$object"
      objects+=("$object")
    done
    [[ -f $checkout/parser.c.o ]] || { echo "Missing generated parser for $name" >&2; exit 1; }
    linker=("${cc[@]}")
    if [[ -f $checkout/scanner.cc.o || -f $checkout/scanner.cpp.o ]]; then linker=("${cxx[@]}"); fi
    "${linker[@]}" "${link[@]}" "${objects[@]}" -o "$lib"
    printf '%s\n' "$repo@$revision" > "$stage.source"
    rm -rf "$checkout"
  fi
  cp "$repo_root/aide/pkg/grammar/packs/$name/pack.json" "$stage/pack.json"
  archive="dist/aide-grammar-$name-$VERSION-$OS_NAME-$ARCH.tar.gz"
  tar -czf "$archive" -C staging "$name/grammar$EXT" "$name/pack.json"
  echo "Packed $name: $(wc -c < "$lib") library bytes, $(wc -c < "$archive") archive bytes"
done < "$build_dir/matrix"
