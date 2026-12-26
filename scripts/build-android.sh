#!/bin/sh
# Build the WeSpeak Android package via mygo v1.0.0-beta.16.
# Usage: sh scripts/build-android.sh [arm64|arm|amd64]
set -eu
cd "$(dirname "$0")/.."

arch=${1:-arm64}
case "$arch" in
    arm64|arm|amd64) ;;
    *) echo "Unsupported Android architecture: $arch (use arm64, arm, or amd64)" >&2; exit 1 ;;
esac

if ! command -v mygo >/dev/null 2>&1; then
    echo "Installing mygo CLI (v1.0.0-beta.16)..." >&2
    go install github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.16
    gobin=$(go env GOBIN)
    if [ -z "$gobin" ]; then
        gobin="$(go env GOPATH)/bin"
    fi
    mygo_bin="$gobin/mygo"
else
    mygo_bin=$(command -v mygo)
fi

ldflags="${MYGO_LDFLAGS:-}"
version=${VERSION:-}
if [ -n "$version" ]; then
    ldflags="$ldflags -X ts3client/service.BuildVersion=$version"
fi
if commit=$(git rev-parse --short HEAD 2>/dev/null) && [ -n "$commit" ]; then
    ldflags="$ldflags -X ts3client/service.BuildCommit=$commit"
fi

if [ ! -f cmd/ts3android/assets/icon.png ]; then
    go run ./cmd/ts3gui/winres/gen_icon.go cmd/ts3android/assets/icon.png
fi

set -- build -platform "android/$arch"
if [ -n "$version" ]; then
    set -- "$@" -version "$version"
fi
set -- "$@" cmd/ts3android

MYGO_LDFLAGS="$ldflags" "$mygo_bin" "$@"
echo "Built Android artifacts under cmd/ts3android/dist/android (android/$arch)"
