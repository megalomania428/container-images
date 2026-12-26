#!/usr/bin/env bash
# cspell:ignore appimage myminimal texlive
set -euo pipefail
# Builds AppImage for TAG in a podman container.
# Usage: TAG=ansible-11 ./_shared/_all/appimage.sh
#        TAG=texlive-myminimal ./_shared/_all/appimage.sh
: "${TAG:?TAG environment variable must be set (e.g., ansible-11)}"
echo "Building AppImage for ${TAG} in container…"
MY_PATH="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=/dev/null
source "${MY_PATH}/../vars.sh"
# vars.sh of the source may set APPIMAGE_BUILD_IMAGE with APPIMAGE_BUILD_SCRIPT,
# relative to _shared/install/, instead of the choice by tag prefix
APPIMAGE_BUILD_IMAGE=''
APPIMAGE_BUILD_SCRIPT=''
# relative to the repository root, run after the build with APPIMAGE_FILE set
APPIMAGE_TEST=''
if [[ -f "sources/${TAG}/vars.sh" ]]; then
  # shellcheck disable=2034
  PUSHING=1
  # shellcheck source=/dev/null
  source "sources/${TAG}/vars.sh"
else
  IMAGE_VER="${IMAGE_VER:-000}"
fi
TARGET_REGISTRY="${TARGET_REGISTRY:-ghcr.io/megalomania428}"
mkdir -p appimage-output
if [[ -n "${APPIMAGE_BUILD_IMAGE}" || -n "${APPIMAGE_BUILD_SCRIPT}" ]]; then
  if [[ -z "${APPIMAGE_BUILD_IMAGE}" || -z "${APPIMAGE_BUILD_SCRIPT}" ]]; then
    echo "[${TAG}]: set both APPIMAGE_BUILD_IMAGE and APPIMAGE_BUILD_SCRIPT" >&2
    exit 66
  fi
  BUILD_IMAGE="${APPIMAGE_BUILD_IMAGE}"
  BUILD_SCRIPT="${APPIMAGE_BUILD_SCRIPT}"
else
  # Select build image and inner script based on tag prefix
  case "${TAG}" in
  texlive-*)
    BUILD_IMAGE="${TARGET_REGISTRY}/${TAG}:latest"
    BUILD_SCRIPT='texlive-appimage.sh'
    ;;
  *)
    BUILD_IMAGE="localhost/${TAG}-appimage:local" # DevSkim: ignore DS162092
    BUILD_SCRIPT='ansible/build-appimage.sh'
    ;;
  esac
fi
podman run --log-driver=none --rm --device /dev/fuse --cap-add SYS_ADMIN \
  -v "$PWD:/workspace:ro" -v "$PWD/appimage-output:/output:z" --workdir /workspace \
  -e TAG="${TAG}" -e IMAGE_VER="${IMAGE_VER}" \
  -e PYENV_VERSION_PYTHON="${PYENV_VERSION_PYTHON}" "${BUILD_IMAGE}" \
  bash "/workspace/_shared/install/${BUILD_SCRIPT}"
echo "AppImage built successfully: appimage-output/${TAG}-${IMAGE_VER}.AppImage"
if [[ -n "${APPIMAGE_TEST}" ]]; then
  echo "Testing AppImage by [${APPIMAGE_TEST}]…"
  test_rc=0
  env TAG="${TAG}" IMAGE_VER="${IMAGE_VER}" TARGET_REGISTRY="${TARGET_REGISTRY}" \
    APPIMAGE_FILE="${PWD}/appimage-output/${TAG}-${IMAGE_VER}.AppImage" \
    bash "${APPIMAGE_TEST}" || test_rc=$?
  if [[ "${test_rc}" -ne 0 ]]; then
    echo "AppImage test [${APPIMAGE_TEST}] failed: exit code ${test_rc}" >&2
    exit "${test_rc}"
  fi
  echo "AppImage test [${APPIMAGE_TEST}] passed"
fi
