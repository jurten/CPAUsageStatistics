#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

release_dir="${1:-dist/release}"
version="$(awk -F'"' '/PluginVersion/{print $2; exit}' internal/core/contract/types.go)"
if [[ -z "${version}" ]]; then
  echo "Cannot determine plugin version" >&2
  exit 1
fi

checksums="${release_dir}/checksums.txt"
test -s "${checksums}"

while IFS= read -r line; do
  read -r checksum archive _ <<< "${line}"
  # GNU coreutils may mark binary filenames with a leading '*', notably in
  # the MSYS2 Windows environment used by the release job.
  archive="${archive#\*}"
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
