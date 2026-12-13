#!/usr/bin/env bash
set -ueo pipefail
# shellcheck disable=1091
MY_PATH="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=/dev/null
source "${MY_PATH}/vars.sh"
PKG_MATRIX='{"include":['
APP_MATRIX='{"include":['
app_count=0
# shellcheck disable=2153
for dir in "${IMAGES_DIRS[@]}"; do
  tag="${dir#sources/}"
  metadata="$(_probe_vars "${dir}" metadata)"
  IFS='|' read -r package app_image container_image <<<"${metadata}"
  kind='img'
  [[ -n "${package}" ]] && kind='npm'
  if [[ "${container_image}" != [01] ]]; then
    echo "[${dir}/vars.sh]: CONTAINER_IMAGE must be 0 or 1, not [${container_image}]" >&2
    exit 66
  fi
  if [[ "${kind}" == 'npm' && "${container_image}" == '0' ]]; then
    echo "[${dir}/vars.sh]: CONTAINER_IMAGE=0 is not supported by npm sources" >&2
    exit 66
  fi
  # CONTAINER_IMAGE=0: the image only packs the AppImage and is never published
  if [[ "${container_image}" == '1' ]]; then
    PKG_MATRIX+="{\"kind\":\"${kind}\",\"tag\":\"${tag}\"},"
  fi
  if [[ "${app_image}" == '1' ]]; then
    APP_MATRIX+="{\"tag\":\"${tag}\"},"
    app_count=$((app_count + 1))
  fi
done
PKG_MATRIX="${PKG_MATRIX%,}]}"
if [[ ${app_count} -eq 0 ]]; then
  APP_MATRIX+='{"tag":"__skip__"},'
fi
APP_MATRIX="${APP_MATRIX%,}]}"
PKG_MATRIX="$(/usr/bin/env jq -c '.include |= sort_by(.kind, .tag)' <<<"${PKG_MATRIX}")"
APP_MATRIX="$(/usr/bin/env jq -c '.include |= sort_by(.tag)' <<<"${APP_MATRIX}")"
export PKG_MATRIX APP_MATRIX
