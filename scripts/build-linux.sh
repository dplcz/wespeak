#!/bin/sh
# Build an unpackable desktop tree without modifying the user's installation.
set -eu
cd "$(dirname "$0")/.."
arch=${1:-${GOARCH:-$(go env GOHOSTARCH)}}
case "$arch" in
    amd64|arm64) ;;
    *) echo "Unsupported architecture: $arch (use amd64 or arm64)" >&2; exit 1 ;;
esac

root="dist/linux-$arch"
icon="share/icons/hicolor/256x256/apps/wespeak.png"
entry="share/applications/WeSpeak.desktop"
version=${VERSION:-}
ldflags="-s -w"
if [ -n "$version" ]; then
    ldflags="$ldflags -X ts3client/service.BuildVersion=$version"
fi
if commit=$(git rev-parse --short HEAD 2>/dev/null) && [ -n "$commit" ]; then
    ldflags="$ldflags -X ts3client/service.BuildCommit=$commit"
fi

mkdir -p "$root/bin" "$root/share/applications"
export CGO_ENABLED=0
GOOS=linux GOARCH="$arch" go build -trimpath -tags mygo_nowebview,mygo_noinspector -ldflags="$ldflags" -o "$root/bin/WeSpeak" ./cmd/ts3gui
GOOS="$(go env GOHOSTOS)" GOARCH="$(go env GOHOSTARCH)" go run ./cmd/ts3gui/winres/gen_icon.go "$root/$icon"
cp assets/WeSpeak.desktop "$root/$entry"
mkdir -p "$root/share/doc/wespeak"
cp LICENSE "$root/share/doc/wespeak/LICENSE"
tar -czf "dist/WeSpeak-linux-$arch.tar.gz" -C "$root" bin/WeSpeak "$entry" "$icon" share/doc/wespeak/LICENSE
echo "Built dist/WeSpeak-linux-$arch.tar.gz"
