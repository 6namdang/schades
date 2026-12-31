#!/bin/sh
set -eu

out=dist/release
mkdir -p "$out"
for os in linux darwin windows; do
  for arch in amd64 arm64; do
    asset="$out/schades-$os-$arch"
    if [ "$os" = windows ]; then
      asset="$asset.exe"
    fi
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -buildvcs=false -o "$asset" .
  done
done
cp install.sh install.ps1 LICENSE "$out/"
cp "$(go env GOROOT)/LICENSE" "$out"/LICENSE-Go.txt
cp "$(go list -m -f '{{.Dir}}' golang.org/x/net)/LICENSE" "$out"/LICENSE-x-net.txt
