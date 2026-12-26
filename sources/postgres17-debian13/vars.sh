#!/usr/bin/env bash
# cspell:ignore llvmjit bitcode trixie
set -ueo pipefail
# shellcheck disable=2034
{
  IMAGE_VER='000'
  APP_IMAGE=1
  # only the AppImage is published, the image just packs it
  CONTAINER_IMAGE=0
  PG_MAJOR='17'
  # 1 brings JIT back: llvmjit, its bitcode and libLLVM
  PG_JIT=0
  PG_SOURCE='apt'
  BASE_IMAGE='mirror.gcr.io/debian:trixie-slim'
}
# shellcheck source=/dev/null
source '_shared/install/postgres/vars.sh'
