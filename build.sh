#!/usr/bin/env bash

set -eu
CurrentDir="$(cd "$(dirname "$0")" && pwd)"

if [ -e "$CurrentDir/.git" ]; then
  date=$(git -C "$CurrentDir" log -1 --format="%cd" --date=short | sed s/-//g)
  count=$(git -C "$CurrentDir" rev-list --count HEAD)
  commit=$(git -C "$CurrentDir" rev-parse --short HEAD)
  version="unstable-$date.r${count}.$commit"
else
  version="unstable"
fi
target_os=$(go env GOOS)
target_arch=$(go env GOARCH)
extension=""
if [[ $target_os == windows ]]; then
  extension=".exe"
fi

cd "$CurrentDir/gui"
yarn install --frozen-lockfile --ignore-engines
OUTPUT_DIR="$CurrentDir/service/server/router/web" yarn --ignore-engines build
# Build v2raya-core (merged xray-core + custom protocols)
cd "$CurrentDir/core"
CGO_ENABLED=0 go build -trimpath -ldflags "-X main.Version=$version -s -w" -o "$CurrentDir/v2raya_core$extension" ./main

cd "$CurrentDir"/service
build_tags=()
case "$target_os/$target_arch" in
  linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64)
    build_tags=(-tags tinytun)
    ;;
esac
# The MIPS targets use the native SQLite driver. Cross builds supply CC.
case "$target_arch" in
  mips*) export CGO_ENABLED=1 ;;
  *)     export CGO_ENABLED=0 ;;
esac
go build -trimpath "${build_tags[@]}" -ldflags "-X github.com/v2rayA/v2rayA/conf.Version=$version -s -w" -o "$CurrentDir/v2raya$extension"
