#!/bin/sh
# Build a local, ad-hoc signed app on macOS. Usage: sh scripts/build-macos.sh [arm64|amd64]
set -eu
cd "$(dirname "$0")/.."

arch=${1:-${GOARCH:-$(go env GOHOSTARCH)}}
case "$arch" in
    arm64|amd64) ;;
    *) echo "Unsupported architecture: $arch (use arm64 or amd64)" >&2; exit 1 ;;
esac
if [ "$(uname -s)" != Darwin ]; then
    echo "Run this script on macOS to sign the local app bundle." >&2
    exit 1
fi

app=dist/WeSpeak.app
plist="$app/Contents/Info.plist"
binary="$app/Contents/MacOS/WeSpeak"
bundle_id=io.github.dplcz.wespeak
for path in dist "$app" "$app/Contents" "$app/Contents/MacOS" "$binary" "$plist" "$app/Contents/_CodeSignature"; do
    if [ -L "$path" ]; then
        echo "Refusing to build through symlink $path" >&2
        exit 1
    fi
done
if [ -e "$app" ] && [ "$(plutil -extract CFBundleIdentifier raw -o - "$plist")" != "$bundle_id" ]; then
    echo "Refusing to overwrite an unrelated path at $app" >&2
    exit 1
fi

version=${VERSION:-}
short_ver=0.0.0
ldflags="-s -w"
if [ -n "$version" ]; then
    ldflags="$ldflags -X ts3client/service.BuildVersion=$version"
    clean_ver=${version#v}
    candidate=${clean_ver%%-*}
    if printf '%s\n' "$candidate" | grep -Eq '^[0-9]+(\.[0-9]+){0,2}$'; then
        short_ver=$candidate
    fi
fi
if commit=$(git rev-parse --short HEAD 2>/dev/null) && [ -n "$commit" ]; then
    ldflags="$ldflags -X ts3client/service.BuildCommit=$commit"
fi

mkdir -p "$app/Contents/MacOS"
cat > "$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleIdentifier</key><string>$bundle_id</string>
    <key>CFBundleName</key><string>WeSpeak</string>
    <key>CFBundleExecutable</key><string>WeSpeak</string>
    <key>CFBundlePackageType</key><string>APPL</string>
    <key>CFBundleVersion</key><string>1</string>
    <key>CFBundleShortVersionString</key><string>$short_ver</string>
    <key>NSHighResolutionCapable</key><true/>
    <key>NSMicrophoneUsageDescription</key>
    <string>WeSpeak 使用麦克风进行语音通话和本地试麦。</string>
</dict>
</plist>
EOF
plutil -lint "$plist"
CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath -tags mygo_nowebview,mygo_noinspector -ldflags="$ldflags" -o "$binary" ./cmd/ts3gui

entitlements=$(mktemp -t wespeak-entitlements)
trap 'rm -f "$entitlements"' EXIT
cat > "$entitlements" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>com.apple.security.device.audio-input</key><true/>
</dict>
</plist>
EOF
plutil -lint "$entitlements"
codesign --force --sign - --entitlements "$entitlements" "$app"
codesign --verify --strict "$app"
echo "Built $app (darwin/$arch)"
