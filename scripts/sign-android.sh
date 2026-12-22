#!/bin/sh
# Re-sign an existing APK. Keep Gradle, the source tree and the input APK
# separate from the release keystore. Only publish a verified replacement.
set +x
set -eu
umask 077

fail() { echo "sign-android: $*" >&2; exit 1; }
[ "$#" -eq 2 ] || fail "usage: sh scripts/sign-android.sh input.apk output.apk"
input=$1
output=$2
case "$input" in -*) input="./$input" ;; esac
case "$output" in -*) output="./$output" ;; esac
[ -f "$input" ] && [ -s "$input" ] || fail "expected a non-empty input APK"
if [ -L "$output" ] || [ -d "$output" ] || [ "$input" -ef "$output" ]; then
    fail "expected a separate output file"
fi

: "${ANDROID_KEYSTORE_BASE64:?missing ANDROID_KEYSTORE_BASE64}"
: "${ANDROID_KEYSTORE_PASSWORD:?missing ANDROID_KEYSTORE_PASSWORD}"
: "${ANDROID_KEY_ALIAS:?missing ANDROID_KEY_ALIAS}"
: "${ANDROID_KEY_PASSWORD:?missing ANDROID_KEY_PASSWORD}"
: "${ANDROID_RELEASE_CERT_SHA256:?missing ANDROID_RELEASE_CERT_SHA256}"
sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}
[ -n "$sdk" ] || fail "set ANDROID_HOME or ANDROID_SDK_ROOT"
signer="$sdk/build-tools/36.0.0/apksigner"
if [ ! -x "$signer" ] && [ -f "$signer.bat" ]; then
    signer="$signer.bat"
fi
[ -x "$signer" ] || fail "Android SDK Build Tools 36.0.0 apksigner not found"

expected=$(printf '%s' "$ANDROID_RELEASE_CERT_SHA256" | tr -d ':' | tr A-F a-f)
case "$expected" in *[!0-9a-f]*) fail "invalid release certificate SHA-256" ;; esac
[ "${#expected}" -eq 64 ] || fail "invalid release certificate SHA-256"

private=
staged=
cleanup() {
    if [ -n "$private" ]; then
        rm -f -- "$private/release.keystore"
        rmdir -- "$private"
    fi
    if [ -n "$staged" ]; then
        rm -f -- "$staged" "$staged.idsig"
    fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
private=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/wespeak-key.XXXXXXXX")
printf '%s' "$ANDROID_KEYSTORE_BASE64" | base64 -d > "$private/release.keystore" ||
    fail "invalid keystore base64"
unset ANDROID_KEYSTORE_BASE64

# Stage beside the output so the final rename never crosses filesystems.
staged=$(mktemp "$(dirname -- "$output")/.wespeak-sign.XXXXXXXX")
"$signer" sign --ks "$private/release.keystore" --ks-key-alias "$ANDROID_KEY_ALIAS" \
    --ks-pass env:ANDROID_KEYSTORE_PASSWORD --key-pass env:ANDROID_KEY_PASSWORD \
    --v4-signing-enabled false --out "$staged" "$input" >/dev/null 2>&1 ||
    fail "APK signing failed; check the keystore, alias and passwords"
unset ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD
report=$("$signer" verify --verbose --print-certs "$staged") || fail "APK signature verification failed"
actual=$(printf '%s\n' "$report" | tr -d '\r' | awk '
    /^Number of signers: / { signers = $NF }
    /^Signer #[0-9]+ certificate SHA-256 digest: / { count++; digest = tolower($NF) }
    END { if (signers != 1 || count != 1) exit 1; print digest }
') || fail "expected exactly one signing certificate"
[ "$actual" = "$expected" ] || fail "unexpected APK signing certificate"
mv -f -- "$staged" "$output"
