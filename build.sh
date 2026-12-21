#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-only
set -eu
cd "$(dirname "$0")"
export CGO_ENABLED=0 GOOS=linux GOARCH=arm64
mkdir -p build
work=$(mktemp -d build/payload.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/licenses"
go mod verify
go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$work/bin/controller" .
cp app.json index.html LICENSE "$work/"
cp "$(go env GOROOT)/LICENSE" "$work/licenses/Go.txt"
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . > build/deps.tmp
sort -u build/deps.tmp > build/modules.tmp
while read -r mod version dir; do
  [ -n "$mod" ] || continue
  target="$work/licenses/$mod@$version"
  mkdir -p "$target"
  cp "$dir"/LICENSE* "$target/"
done < build/modules.tmp
rm -f build/modules.tmp build/deps.tmp
if [ -e build/payload ]; then
  echo 'Move build/payload aside before rebuilding.' >&2
  exit 1
fi
mv "$work" build/payload
