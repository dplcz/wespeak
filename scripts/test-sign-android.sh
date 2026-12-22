#!/bin/sh
# CI smoke test. Never upload the disposable key or the APK it signs.
set +x
set -eu
umask 077

fail() { echo "test-sign-android: $*" >&2; exit 1; }
[ "$#" -eq 1 ] && [ -s "$1" ] || fail "expected one input APK"
apk=$1
sign=$(dirname -- "$0")/package-android.sh
original=$(sha256sum < "$apk")
scratch=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/wespeak-test.XXXXXXXX")
cleanup() {
    rm -f -- "$scratch/test.jks" "$scratch/cert.der" "$scratch/output.apk" "$scratch/log"
    rmdir -- "$scratch"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
export RUNNER_TEMP="$scratch"
out="$scratch/output.apk"

unset ANDROID_KEYSTORE_BASE64 ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_ALIAS ANDROID_KEY_PASSWORD ANDROID_RELEASE_CERT_SHA256
sh "$sign" "$apk" "$out" > "$scratch/log" 2>&1 || fail "unconfigured packaging failed"
grep -q '^signing_note=.*调试签名' "$scratch/log" || fail "missing debug release note"
[ "$original" = "$(sha256sum < "$out")" ] || fail "changed the debug build"

random_password() { od -An -N24 -tx1 /dev/urandom | tr -d ' \n'; }
ANDROID_KEYSTORE_PASSWORD=$(random_password)
ANDROID_KEY_PASSWORD=$(random_password)
ANDROID_KEY_ALIAS=wespeak-ci
export ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD ANDROID_KEY_ALIAS
keytool -genkeypair -noprompt -storetype JKS -keystore "$scratch/test.jks" \
    -alias "$ANDROID_KEY_ALIAS" -storepass:env ANDROID_KEYSTORE_PASSWORD \
    -keypass:env ANDROID_KEY_PASSWORD -keyalg RSA -keysize 2048 -validity 1 \
    -dname 'CN=WeSpeak CI temporary signing test'
keytool -exportcert -keystore "$scratch/test.jks" -alias "$ANDROID_KEY_ALIAS" \
    -storepass:env ANDROID_KEYSTORE_PASSWORD -file "$scratch/cert.der"
ANDROID_RELEASE_CERT_SHA256=$(sha256sum < "$scratch/cert.der" | awk '{print $1}')
ANDROID_KEYSTORE_BASE64=$(base64 < "$scratch/test.jks" | tr -d '\r\n')
export ANDROID_RELEASE_CERT_SHA256 ANDROID_KEYSTORE_BASE64

sh "$sign" "$apk" "$out" > "$scratch/log" 2>&1 || fail "could not sign with the test key"
grep -q '^signing_note=.*正式密钥' "$scratch/log" || fail "missing signing confirmation"
[ -s "$out" ] && [ "$original" != "$(sha256sum < "$out")" ] || fail "no new signed APK"
printf 'preserve this file\n' > "$out"
sentinel=$(sha256sum < "$out")
reject() {
    if sh "$sign" "$apk" "$out" >> "$scratch/log" 2>&1; then
        fail "accepted $1"
    fi
    [ "$sentinel" = "$(sha256sum < "$out")" ] || fail "replaced output on $1"
}
( ANDROID_RELEASE_CERT_SHA256=$(printf '%064d' 0); reject 'wrong fingerprint' )
grep -q 'unexpected APK signing certificate' "$scratch/log" || fail "certificate check was not reached"
( ANDROID_KEY_PASSWORD=wrong-password; reject 'wrong password' )
( ANDROID_KEYSTORE_BASE64='!'; reject 'malformed keystore' )
( unset ANDROID_KEY_ALIAS; reject 'missing alias' )
( unset ANDROID_RELEASE_CERT_SHA256; reject 'missing certificate pin' )
( unset ANDROID_KEY_ALIAS ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD ANDROID_KEYSTORE_BASE64; reject 'missing signing secrets' )
if sh "$sign" "$apk" "$apk" >> "$scratch/log" 2>&1; then
    fail "accepted in-place signing"
fi
[ "$original" = "$(sha256sum < "$apk")" ] || fail "modified the original APK"
# Read the patterns from the environment, not from process arguments.
awk '
    index($0, ENVIRON["ANDROID_KEYSTORE_PASSWORD"]) ||
    index($0, ENVIRON["ANDROID_KEY_PASSWORD"]) ||
    index($0, substr(ENVIRON["ANDROID_KEYSTORE_BASE64"], 1, 64)) { exit 1 }
' "$scratch/log" || fail "signing material appeared in logs"
# cleanup uses rmdir so an unexpected keystore, sidecar or staged file fails CI.
echo "Android signing and rejection checks passed"
