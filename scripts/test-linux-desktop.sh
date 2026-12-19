#!/usr/bin/env bash
# Run only on the disposable Xvfb display and session bus created by CI.
set -euo pipefail
: "${RUNNER_TEMP:?}" "${DBUS_SESSION_BUS_ADDRESS:?}" "${DISPLAY:?}"
export XDG_RUNTIME_DIR
XDG_RUNTIME_DIR=$(mktemp -d "$RUNNER_TEMP/wespeak.XXXXXXXX")
export XDG_SESSION_TYPE=x11 GDK_BACKEND=x11 LIBGL_ALWAYS_SOFTWARE=1
export PULSE_SERVER="unix:$XDG_RUNTIME_DIR/pulse/native"
unset WAYLAND_DISPLAY
children=()
trap 'kill "${children[@]}" 2>/dev/null || true' EXIT
pipewire &
children+=("$!")
wireplumber &
children+=("$!")
pipewire-pulse &
children+=("$!")
for i in {1..50}; do
    if pactl info >/dev/null 2>&1; then break; fi
    sleep 0.2
done
pactl info | grep 'PipeWire'
pactl load-module module-null-sink sink_name=wespeak_ci rate=48000 channels=2
WESPEAK_PULSE_TEST_SINK=wespeak_ci go test -v -count=1 -timeout=45s -run '^TestPulseLoopback$' ./voice/audio

"$RUNNER_TEMP/bin/WeSpeak" -config-dir "$XDG_RUNTIME_DIR/profile" &
app=$!
children+=("$app")
timeout 20s xdotool search --sync --onlyvisible --name '^WeSpeak'
sleep 2
kill -0 "$app"
