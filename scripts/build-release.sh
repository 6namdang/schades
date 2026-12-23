#!/bin/sh
set -eu

mkdir -p dist
for os in linux darwin windows; do
  for arch in amd64 arm64; do
    asset="dist/schades-$os-$arch"
    if [ "$os" = windows ]; then
      asset="$asset.exe"
    fi
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -buildvcs=false -o "$asset" .
  done
done
cp install.sh install.ps1 LICENSE dist/
cp "$(go env GOROOT)/LICENSE" dist/LICENSE-Go.txt
cp "$(go list -m -f '{{.Dir}}' golang.org/x/net)/LICENSE" dist/LICENSE-x-net.txt
