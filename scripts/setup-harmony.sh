#!/usr/bin/env bash
# Download only into a caller-owned build directory on Linux x86_64.
set -euo pipefail
root=${1:?usage: setup-harmony.sh /absolute/directory}
[[ "$root" == /* && "$(uname -sm)" == "Linux x86_64" ]] || exit 2
mkdir -p "$root/downloads"
cd "$root"
fetch() {
  local url=$1 sha=$2 file="downloads/${1##*/}"
  if ! echo "$sha  $file" | sha256sum --check --status 2>/dev/null; then
    curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
      --retry 3 --connect-timeout 20 --max-time 540 -o "$file" "$url"
  fi
  echo "$sha  $file" | sha256sum --check
}

# Community Go fork, isolated from the host Go installation.
go_archive=go1.27.5-hmos-devel.linux-amd64.tar.gz
fetch "https://github.com/ZxillyFork/go-hmos-build/releases/download/go1.27.5-hmos.2/$go_archive" \
  f4815252019ddac17d93f6eba977ffd47e792904d32d3e473dfddcb649be151e
tar -xzf "downloads/$go_archive"
GOTOOLCHAIN=local "$root/go/bin/go" version

sdk_archive=commandline-tools-linux-x64-5.1.0.840.zip
fetch "https://repo.huaweicloud.com/openharmony/ohpm/5.1.0/$sdk_archive" \
  1dcefa4741dc289277560b2802040e0c45b433898d8db453d711d5376e0478f1
unzip -q -o "downloads/$sdk_archive"
test -x command-line-tools/bin/hvigorw
test -x command-line-tools/sdk/default/openharmony/native/llvm/bin/clang
