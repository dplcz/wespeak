#!/bin/sh
# Only a completely unconfigured repository may use the existing debug build.
# A pinned certificate keeps a missing keystore from silently changing signers.
set +x
set -eu
[ "$#" -eq 2 ] && [ -s "$1" ] || { echo "Expected input and output APK paths" >&2; exit 1; }

if [ -z "${ANDROID_RELEASE_CERT_SHA256:-}${ANDROID_KEYSTORE_BASE64:-}${ANDROID_KEYSTORE_PASSWORD:-}${ANDROID_KEY_ALIAS:-}${ANDROID_KEY_PASSWORD:-}" ]; then
    echo "::warning::No Android release signing configuration. Publishing the debug-signed APK." >&2
    cp -- "$1" "$2"
    echo "signing_note=Android APK 使用调试签名。卸载旧版前请备份身份和配置。"
else
    sh "$(dirname -- "$0")/sign-android.sh" "$1" "$2" >&2
    echo "signing_note=Android APK 已使用正式密钥签名并核对证书。首次从调试签名版本切换时，请先备份身份和配置，再卸载旧版。"
fi
