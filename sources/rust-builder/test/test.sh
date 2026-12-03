#!/usr/bin/env bash
# shellcheck disable=SC2034
# Sourced by _shared/_all/build.sh: the checks run in the image without network access.
if podman run --rm -i --pull=never --network=none \
  "${TARGET_REGISTRY}/${TAG}:${IMAGE_VER}" bash -s <"${IMAGE_DIR}/test/check.sh"; then
  TEST_RESULT=0
else
  TEST_RESULT=1
fi
