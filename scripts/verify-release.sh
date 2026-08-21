#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

release_dir="${1:-dist/release}"
version="$(sed -n 's/^[[:space:]]*pluginVersion[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' types.go | head -n 1)"
if [[ -z "${version}" ]]; then
  echo "Cannot determine plugin version" >&2
  exit 1
fi

checksums="${release_dir}/checksums.txt"
test -s "${checksums}"

while IFS= read -r line; do
  checksum="${line%% *}"
  archive="${line##*  }"
  archive_path="${release_dir}/${archive}"
  test -s "${archive_path}"
  [[ "${archive}" =~ ^cpa-usage-statistics_${version}_(darwin|linux|windows)_(amd64|arm64)\.zip$ ]]
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "${archive_path}" | awk '{print $1}')"
  else
    actual="$(shasum -a 256 "${archive_path}" | awk '{print $1}')"
  fi
  test "${actual}" = "${checksum}"
  entries="$(unzip -Z1 "${archive_path}")"
  case "${archive}" in
    *_darwin_*) expected="cpa-usage-statistics.dylib" ;;
    *_linux_*) expected="cpa-usage-statistics.so" ;;
    *_windows_*) expected="cpa-usage-statistics.dll" ;;
  esac
  test "${entries}" = "${expected}"
done < "${checksums}"

echo "Release artifacts verified"
