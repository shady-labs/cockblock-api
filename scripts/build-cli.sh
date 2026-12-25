#!/bin/sh
# Run from the backend root. Build in a fresh directory to avoid stale assets.
set -eu
dest=${1:?Supply a new output directory}
version=$(cat internal/cliinstall/VERSION)
printf "%s\n" "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$'
mkdir "$dest"
dest=$(cd "$dest" && pwd)
for os in darwin linux windows; do
  for arch in amd64 arm64; do
    name=downbad-$os-$arch
    if [ "$os" = windows ]; then name=$name.exe; fi
    GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -mod=readonly -buildvcs=false -trimpath -ldflags="-s -w -X main.version=$version" -o "$dest/$name" ./cmd/downbad
  done
done
(cd "$dest" && printf "# downbad-cli %s\n" "$version" > SHA256SUMS && shasum -a 256 downbad-* >> SHA256SUMS && cat SHA256SUMS)
