#!/usr/bin/env bash
# Build a foreground-only HarmonyOS arm64 HAP without any signing material.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
tools=${HARMONY_TOOLS:-"$root/build/harmony/command-line-tools"}
go=${HARMONY_GO:-"$root/build/harmony/go/bin/go"}
export DEVECO_SDK_HOME="$tools/sdk"
export OHOS_NDK_HOME="$DEVECO_SDK_HOME/default/openharmony/native"
export NODE_HOME="$tools/tool/node"
export PATH="$NODE_HOME/bin:$tools/bin:$PATH"
export GOTOOLCHAIN=local
[[ -x "$go" && -x "$tools/bin/hvigorw" && -x "$OHOS_NDK_HOME/llvm/bin/clang" ]] || {
  echo "Missing HarmonyOS tools. See docs/HARMONYOS.md." >&2
  exit 1
}

project="$root/cmd/ts3harmony"
libs="$project/entry/libs/arm64-v8a"
out="$root/build/harmony/native"
mkdir -p "$out" "$libs" "$root/dist"
cat > "$out/ohos-cc" <<'WRAPPER'
#!/bin/sh
exec "$OHOS_NDK_HOME/llvm/bin/clang" --target=aarch64-linux-ohos \
  --sysroot="$OHOS_NDK_HOME/sysroot" "$@"
WRAPPER
chmod +x "$out/ohos-cc"
(
  export GOOS=openharmony GOARCH=arm64 CGO_ENABLED=1 CC="$out/ohos-cc"
  # Keep the native resolver. DNS on the phone is provided by the OS.
  "$go" list -tags ohos,osusergo -deps ./cmd/ts3harmony/core > "$out/dependencies.txt"
  if grep -E '^(github.com/(egoist/mygo|godbus/dbus|ebitengine/purego)|ts3client/internal/(androidvoice|gui|ts3mock))(/|$)' "$out/dependencies.txt"; then
    echo 'Desktop, Android or test dependency reached HarmonyOS' >&2
    exit 1
  fi
  "$go" build -trimpath -tags ohos,osusergo -buildmode=c-shared \
    -ldflags='-s -w -extldflags=-Wl,-soname,libwespeak_core.so' \
    -o "$out/libwespeak_core.so" ./cmd/ts3harmony/core
  "$CC" -std=c11 -Wall -Wextra -Werror -O2 -fPIC -shared -Wl,-z,defs -Wl,-soname,libwespeak.so \
    -I"$out" "$project/entry/src/main/cpp/addon.c" -L"$out" -lwespeak_core -lace_napi.z \
    -o "$out/libwespeak.so"
)
cp "$out/libwespeak_core.so" "$out/libwespeak.so" "$libs/"
cd "$project"
ohpm install --all
hvigorw --mode module -p product=default -p module=entry@default -p buildMode=debug assembleHap --no-daemon
hap=entry/build/default/outputs/default/entry-default-unsigned.hap
python3 "$root/scripts/verify-harmony.py" "$hap"
cp "$hap" "$root/dist/WeSpeak-harmonyos-arm64-unsigned.hap"
