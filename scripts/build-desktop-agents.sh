#!/bin/sh
# Run from the backend repo. Output only native desktop artifacts in a fresh directory.
set -eu
dest=${1:?Supply a new output directory}
mkdir "$dest"
dest=$(cd "$dest" && pwd)
for os in darwin windows; do
  for arch in amd64 arm64; do
    name=downbad-agent-$os-$arch
    if [ "$os" = windows ]; then name=$name.exe; fi
    GOOS=$os GOARCH=$arch CGO_ENABLED=0 go -C agent build -mod=readonly -buildvcs=false -trimpath -ldflags='-s -w' -o "$dest/$name" .
  done
done
(cd "$dest" && shasum -a 256 downbad-agent-* > SHA256SUMS && cat SHA256SUMS)
