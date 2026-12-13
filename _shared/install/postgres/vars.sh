#!/usr/bin/env bash
# Shared recipe of sources/postgres<NN>-<distribution>, sourced from their vars.sh
# after PG_MAJOR, PG_JIT, PG_SOURCE and BASE_IMAGE.
set -ueo pipefail
if [[ "${TAG}" != "postgres${PG_MAJOR}-"?* ]]; then
  echo "postgres recipe: tag [${TAG}] must look like [postgres${PG_MAJOR}-…]" >&2
  exit 66
fi
if [[ "${PG_JIT}" != [01] ]]; then
  echo "postgres recipe: PG_JIT [${PG_JIT}] of [${TAG}] must be 0 or 1" >&2
  exit 66
fi
case "${PG_SOURCE}" in
apt) ;;
*)
  echo "postgres recipe: PG_SOURCE [${PG_SOURCE}] of [${TAG}] is not implemented" >&2
  exit 66
  ;;
esac
# shellcheck disable=2034
{
  SHARED_ASSETS=(
    '_shared/install/postgres/:_shared'
    '_shared/install/ansible/common.sh:_shared/common.sh'
  )
  IMAGE_TARGET="${PG_SOURCE}"
  APPIMAGE_BUILD_IMAGE="localhost/${TAG}:local" # DevSkim: ignore DS162092
  APPIMAGE_BUILD_SCRIPT='postgres/build-appimage.sh'
  APPIMAGE_TEST='_shared/install/postgres/test-appimage.sh'
}
if [[ -z "${PUSHING:-}" ]]; then
  stage_shared_assets
  # shellcheck disable=2034
  PODMAN_EXTRA_ARGS=(
    --file "sources/${TAG}/_shared/Dockerfile"
    --build-arg BASE_IMAGE="${BASE_IMAGE}"
    --build-arg PG_MAJOR="${PG_MAJOR}"
    --build-arg PG_JIT="${PG_JIT}"
  )
fi
