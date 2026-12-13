#!/usr/bin/env bash
# Checks that every ELF file under ROOT loads its libraries from ROOT.
# Usage: COMMON_SH=<path of common.sh> check-libs.sh <root>
set -ueo pipefail
ROOT="$(readlink -f "${1:?usage: check-libs.sh <root>}")"
# shellcheck source=/dev/null
source "${COMMON_SH:-/workspace/_shared/install/ansible/common.sh}"
# the glibc and compiler runtime libraries come from the host: is_host_lib of COMMON_SH
# or a file of the packages below
HOST_PACKAGES=(libc6 libgcc-s1 libstdc++6)
declare -A host_files=()
while IFS= read -r path; do
  [[ -e "${path}" ]] && host_files["$(readlink -f "${path}")"]=1
done < <(dpkg -L "${HOST_PACKAGES[@]}")
errors=0
checked=0
while IFS= read -r -d '' elf; do
  [[ "$(head -c 4 "${elf}" | tr -d '\0')" == $'\177ELF' ]] || continue
  checked=$((checked + 1))
  while IFS= read -r line; do
    lib=''
    case "${line}" in
    *'not found'*)
      echo "not found: ${elf}: ${line}" >&2
      errors=$((errors + 1))
      continue
      ;;
    *' => '/*) lib="${line#* => }" ;;
    [[:space:]]/*) lib="${line#"${line%%/*}"}" ;;
    *) continue ;;
    esac
    lib="$(readlink -f "${lib%% (0x*}")"
    [[ "${lib}" == "${ROOT}/"* ]] && continue
    is_host_lib "$(basename "${lib}")" && continue
    [[ -n "${host_files[${lib}]:-}" ]] && continue
    echo "outside of [${ROOT}]: ${elf}: ${line}" >&2
    errors=$((errors + 1))
  done < <(ldd "${elf}" 2>&1 || true)
done < <(find "${ROOT}" -type f -print0)
echo "checked ${checked} ELF files under [${ROOT}], ${errors} errors"
[[ "${checked}" -gt 0 && "${errors}" -eq 0 ]]
