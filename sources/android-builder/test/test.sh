#!/usr/bin/env bash
# shellcheck disable=SC2034
# Sourced by _shared/_all/build.sh: check.sh runs in the image without network access.
TEST_RESULT=0
podman run --rm -i --pull=never --network=none \
  "${TARGET_REGISTRY}/${TAG}:${IMAGE_VER}" bash -s <"${IMAGE_DIR}/test/check.sh" ||
  TEST_RESULT=1
