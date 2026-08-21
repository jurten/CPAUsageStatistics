#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

plugin_id="cpa-usage-statistics"
out_dir="${1:-dist/release}"
version="${PLUGIN_VERSION:-}"

if [[ -z "${version}" ]]; then
  version="$(sed -n 's/^[[:space:]]*pluginVersion[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' types.go | head -n 1)"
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
CGO_ENABLED=1 GOOS="${goos}" GOARCH="${goarch}" go build -trimpath -buildmode=c-shared -o "${build_dir}/${library}" .
rm -f "${build_dir}/${plugin_id}.h"

mkdir -p "${out_dir}"
archive="${plugin_id}_${version}_${goos}_${goarch}.zip"
(
  cd "${build_dir}"
  zip -9 -q "${OLDPWD}/${out_dir}/${archive}" "${library}"
)

if command -v sha256sum >/dev/null 2>&1; then
  (cd "${out_dir}" && sha256sum "${archive}" > checksums.txt)
else
  (cd "${out_dir}" && shasum -a 256 "${archive}" > checksums.txt)
fi

echo "Created ${out_dir}/${archive}"
echo "Created ${out_dir}/checksums.txt"
