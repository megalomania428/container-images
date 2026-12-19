#!/usr/bin/env bash
set -ueo pipefail
# shellcheck disable=2034
{
  IMAGE_VER='000'
  IMAGE_TEST='test/test.sh'
  SHARED_ASSETS=()
}
if [[ -z "${PUSHING:-}" ]]; then
  stage_shared_assets
  # shellcheck disable=2153
  _upstream="${IMAGE_DIR}/_shared/upstream"
  _ls_tag='7.0.3.10918-ls331'
  # Commits of the upstream tags, a moved tag fails the build
  _ls_commit='5ded2f4d149ccdc4c44ad658d945117005cebf60' # DevSkim: ignore DS173237
  _radarr_tag='v7.0.3.10918'
  _radarr_commit='af772b051ac27a0615c7f8b7f78622b6dc183be0' # DevSkim: ignore DS173237
  # Radarr reports 7.0.3.10918 itself, the suffix marks the package of this recipe
  _package_version='7.0.3.10918-ls331-p001'
  # Usage: _verify_commit <checkout dir name> <tag> <expected commit>
  _verify_commit() {
    local _name="$1" _tag="$2" _commit="$3" _head=''
    if ! _head="$(/usr/bin/env git -C "${_upstream}/${_name}" \
      rev-parse 'HEAD^{commit}')"; then
      echo "cannot resolve HEAD of ${_name} ${_tag}" >&2
      exit 1
    fi
    if [[ "${_head}" != "${_commit}" ]]; then
      echo "${_name} ${_tag} is ${_head}, expected ${_commit}" >&2
      exit 1
    fi
  }
  echo "checking out docker-radarr ${_ls_tag}"
  CHECKOUT_UPSTREAM_DEPTH=1 checkout_upstream \
    'https://github.com/linuxserver/docker-radarr' "${_ls_tag}" \
    "${_upstream}/docker-radarr"
  echo "checking out radarr ${_radarr_tag}"
  CHECKOUT_UPSTREAM_DEPTH=1 checkout_upstream \
    'https://github.com/Radarr/Radarr' "${_radarr_tag}" "${_upstream}/radarr"
  _verify_commit docker-radarr "${_ls_tag}" "${_ls_commit}"
  _verify_commit radarr "${_radarr_tag}" "${_radarr_commit}"
  _patch_list="$(/usr/bin/env mktemp)"
  if ! /usr/bin/env find "${IMAGE_DIR}/patches" -maxdepth 1 -type f -name '*.patch' \
    -print0 | LC_ALL=C /usr/bin/env sort -z >"${_patch_list}"; then
    echo "cannot enumerate patches in ${IMAGE_DIR}/patches" >&2
    /usr/bin/env rm -f "${_patch_list}"
    exit 1
  fi
  mapfile -d '' -t _patches <"${_patch_list}"
  /usr/bin/env rm -f "${_patch_list}"
  if [[ ${#_patches[@]} -eq 0 ]]; then
    echo "no patches found in ${IMAGE_DIR}/patches" >&2
    exit 1
  fi
  _patch_tmp="$(/usr/bin/env mktemp -d /tmp/radarr-patch.XXXXXXXXXXXXXXXX)"
  _patch_error=0
  for _patch in "${_patches[@]}"; do
    echo "applying ${_patch}"
    if ! /usr/bin/env patch -d "${_upstream}" -p1 --batch --forward --fuzz=0 \
      --prefix="${_patch_tmp}/" --reject-file="${_patch_tmp}/reject" <"${_patch}"; then
      _patch_error=1
      break
    fi
  done
  if ! _leftovers="$(/usr/bin/env find "${_patch_tmp}" -type f -print)"; then
    echo 'cannot inspect patch backups and rejects' >&2
    _patch_error=1
  elif [[ -n "${_leftovers}" ]]; then
    echo "patches left rejects or backups: ${_leftovers}" >&2
    _patch_error=1
  fi
  if ! /usr/bin/env rm -rf -- "${_patch_tmp}"; then
    echo 'cannot remove patch temporary directory' >&2
    _patch_error=1
  fi
  if [[ ${_patch_error} -ne 0 ]]; then
    exit 1
  fi
  if ! _build_date="$(/usr/bin/env date -u '+%Y-%m-%dT%H:%M:%SZ')"; then
    echo 'cannot determine UTC build date' >&2
    exit 1
  fi
  # shellcheck disable=2034
  BUILD_CONTEXT_DIR="${_upstream}"
  # shellcheck disable=2034
  PODMAN_EXTRA_ARGS=(
    --file "${BUILD_CONTEXT_DIR}/docker-radarr/Dockerfile"
    --ignorefile "${IMAGE_DIR}/.containerignore"
    --platform linux/amd64
    --build-arg "VERSION=${_package_version}"
    --build-arg "BUILD_DATE=${_build_date}"
  )
  unset -f _verify_commit
  unset _upstream _ls_tag _ls_commit _radarr_tag _radarr_commit _package_version \
    _patches _patch _patch_list _patch_tmp _patch_error _leftovers _build_date
fi
