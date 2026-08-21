#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

plugin_id="cpa-usage-statistics"
out_dir="${1:-dist/release}"
version="${PLUGIN_VERSION:-}"

if [[ -z "${version}" ]]; then
  version="$(awk -F'"' '/PluginVersion/{print $2; exit}' internal/core/contract/types.go)"
fi
if [[ -z "${version}" ]]; then
  echo "Cannot determine plugin version" >&2
  exit 1
fi
version="${version#v}"

if [[ ! "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$ ]]; then
  echo "Invalid plugin version: ${version}" >&2
  exit 1
fi

goos="${GOOS:-$(go env GOOS)}"
goarch="${GOARCH:-$(go env GOARCH)}"
case "${goos}" in
  darwin) extension="dylib" ;;
  linux) extension="so" ;;
  windows) extension="dll" ;;
  *) echo "Unsupported GOOS: ${goos}" >&2; exit 1 ;;
esac

build_dir="$(mktemp -d)"
trap 'rm -rf "${build_dir}"' EXIT

library="${plugin_id}.${extension}"
CGO_ENABLED=1 GOOS="${goos}" GOARCH="${goarch}" go build -trimpath -buildmode=c-shared -o "${build_dir}/${library}" ./cmd/cpa-usage-statistics
rm -f "${build_dir}/${plugin_id}.h"

mkdir -p "${out_dir}"
out_dir="$(cd "${out_dir}" && pwd)"
archive="${plugin_id}_${version}_${goos}_${goarch}.zip"
(
  cd "${build_dir}"
  archive_path="${out_dir}/${archive}"
  if command -v zip >/dev/null 2>&1; then
    zip -9 -q "${archive_path}" "${library}"
  elif command -v 7z >/dev/null 2>&1; then
    # GitHub's Windows runner provides 7-Zip, while its MSYS2 shell may not
    # expose the optional zip package to the job shell.
    7z a -tzip -mx=9 "${archive_path}" "${library}" >/dev/null
  else
    echo "Neither zip nor 7z is available" >&2
    exit 1
  fi
)

if command -v sha256sum >/dev/null 2>&1; then
  (cd "${out_dir}" && sha256sum "${archive}" > checksums.txt)
else
  (cd "${out_dir}" && shasum -a 256 "${archive}" > checksums.txt)
fi

echo "Created ${out_dir}/${archive}"
echo "Created ${out_dir}/checksums.txt"
