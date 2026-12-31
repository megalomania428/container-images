#!/usr/bin/env bash
# cspell:ignore libncurses libbz libncursesw libreadline patchelf
set -ueo pipefail
: "${PYENV_ROOT:?PYENV_ROOT must be set}"
: "${PYENV_VERSION_PYTHON:?PYENV_VERSION_PYTHON must be set}"
cache='/downloads'
for input in "${cache}/pyenv.tar.gz" "${cache}/Python-${PYENV_VERSION_PYTHON}.tar.xz"; do
  if [[ ! -f "$input" || ! -s "$input" || ! -r "$input" ]]; then
    printf 'pyenv.sh: missing %s; declare this input in recipe downloads.\n' "$input" >&2
    exit 1
  fi
done
[[ ${1:-} != '--check-inputs' ]] || exit 0
export PATH="$PYENV_ROOT/bin:$PATH"
export DEBIAN_FRONTEND='noninteractive'
apt-get update
apt-get install -y --no-install-recommends git curl libreadline-dev libsqlite3-dev less \
  libbz2-dev gcc g++ make zlib1g-dev libssl-dev libffi-dev liblzma-dev patch patchelf \
  libncurses5-dev libncursesw5-dev xz-utils pkg-config file fuse
rm -rf /var/lib/apt/lists/*
mkdir -p "$PYENV_ROOT"
tar -xzf "${cache}/pyenv.tar.gz" --strip-components=1 -C "$PYENV_ROOT"
eval "$(pyenv init -)"
# A missing or corrupt cached file must not fall back to an HTTP download.
PYTHON_BUILD_CACHE_PATH="$cache" PYTHON_BUILD_HTTP_CLIENT=curl \
  PYTHON_BUILD_CURL_OPTS='--proto =file' pyenv install "$PYENV_VERSION_PYTHON"
