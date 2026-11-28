#!/bin/sh
set -eu
out=${1:?usage: scripts/build-release.sh OUTPUT_DIRECTORY}
mkdir -p "$out"
for osarch in linux/amd64 linux/arm64 linux/arm windows/amd64; do
    os=${osarch%/*}
    arch=${osarch#*/}
    suffix=
    if [ "$os" = windows ]; then suffix=.exe; fi
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOARM=7 go build -buildvcs=false -trimpath -ldflags '-s -w' -o "$out/bdpan-headless-$os-$arch$suffix" ./cmd/bdpan-headless
done
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -buildvcs=false -trimpath -tags desktop,production -ldflags '-s -w -H windowsgui' -o "$out/bdpan-manager-windows-amd64.exe" .
[ "$(go env GOHOSTOS)/$(go env GOHOSTARCH)" = linux/amd64 ] || { echo 'Linux x86-64 build host required for desktop client' >&2; exit 1; }
go build -buildvcs=false -trimpath -tags desktop,production,webkit2_41 -ldflags '-s -w' -o "$out/bdpan-manager-linux-amd64" .
(cd "$out" && sha256sum bdpan-headless-* bdpan-manager-* > SHA256SUMS)
