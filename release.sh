#!/usr/bin/env bash
# Builds the binaries of a release in dist/.
#
# Usage: release.sh <version>, for example 0.1.0-beta.1
set -euo pipefail
cd "$(dirname "$0")"

version=$1
if [[ ! $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
    echo "the version is not valid: $version" >&2
    exit 1
fi
rm -rf dist
mkdir dist
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
    os=${target%/*}
    arch=${target#*/}
    folder=$work/$os-$arch
    binary=leetops
    [[ $os == windows ]] && binary=leetops.exe
    mkdir "$folder"
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
        -ldflags "-s -w -X github.com/leetops/cli/internal/app.Version=$version" \
        -o "$folder/$binary" ./cmd/leetops
    cp LICENSE README.md "$folder/"
    name=leetops_${version}_${os}_${arch}
    if [[ $os == windows ]]; then
        (cd "$folder" && zip --quiet "$OLDPWD/dist/$name.zip" -- *)
    else
        tar --create --gzip --file "dist/$name.tar.gz" --owner 0 --group 0 --directory "$folder" leetops LICENSE README.md
    fi
done
(cd dist && sha256sum -- * > checksums.txt)
