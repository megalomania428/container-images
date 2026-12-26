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
  # Google publishes build-tools for Linux x86_64 only.
  # shellcheck disable=2034
  PODMAN_EXTRA_ARGS=(--platform linux/amd64)
  # SDK repository of a local build, the published image uses the default of Dockerfile.
  if [[ -n "${ANDROID_SDK_REPOSITORY:-}" ]]; then
    PODMAN_EXTRA_ARGS+=(--build-arg "ANDROID_SDK_REPOSITORY=${ANDROID_SDK_REPOSITORY}")
  fi
fi
