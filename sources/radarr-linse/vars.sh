#!/usr/bin/env bash
set -ueo pipefail
# shellcheck disable=2034
{
  IMAGE_VER='001'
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
  CHECKOUT_UPSTREAM_DEPTH=1 checkout_upstream \
    'https://github.com/linuxserver/docker-radarr' "${_ls_tag}" \
    "${_upstream}/container"
  CHECKOUT_UPSTREAM_DEPTH=1 checkout_upstream \
    'https://github.com/Radarr/Radarr' "${_radarr_tag}" "${_upstream}/sources"
  _ls_head="$(/usr/bin/env git -C "${_upstream}/container" rev-parse 'HEAD^{commit}')"
  if [[ "${_ls_head}" != "${_ls_commit}" ]]; then
    echo "container ${_ls_tag} is ${_ls_head}, expected ${_ls_commit}" >&2
    exit 1
  fi
  _radarr_head="$(/usr/bin/env git -C "${_upstream}/sources" rev-parse 'HEAD^{commit}')"
  if [[ "${_radarr_head}" != "${_radarr_commit}" ]]; then
    echo "sources ${_radarr_tag} is ${_radarr_head}, expected ${_radarr_commit}" >&2
    exit 1
  fi
  for _patch in "${IMAGE_DIR}/patches/"*.patch; do
    echo "applying ${_patch}"
    patch -d "${_upstream}" -p1 --batch --forward --fuzz=0 <"${_patch}"
  done
  # shellcheck disable=2034
  BUILD_CONTEXT_DIR="${_upstream}/container"
  rm -rf -- "${BUILD_CONTEXT_DIR}/sources"
  mkdir -p -- "${BUILD_CONTEXT_DIR}/sources"
  tar --exclude=.git -C "${_upstream}/sources" -cf - . |
    tar -C "${BUILD_CONTEXT_DIR}/sources" -xf -
  _build_date="$(/usr/bin/env date -u '+%Y-%m-%dT%H:%M:%SZ')"
  # shellcheck disable=2034
  PODMAN_EXTRA_ARGS=(
    --platform linux/amd64
    --build-arg "VERSION=${_ls_tag}-${IMAGE_VER}"
    --build-arg "BUILD_DATE=${_build_date}"
  )
  unset _upstream _ls_tag _ls_commit _ls_head _radarr_tag _radarr_commit \
    _radarr_head _patch _build_date
fi
