#!/usr/bin/env bash
set -ueo pipefail
# Source common functions
# shellcheck disable=SC1091
source /files/common.sh
env_dir="${PYENV_ROOT}/versions/${PYENV_VERSION_PYTHON}"
cd "${env_dir}"
pip_install --upgrade pip
pip_install -r /files/requirements.txt

# Extract ansible version from TAG
ANSIBLE_VERSION="${TAG#ansible-}"

# Cleanup Python packages
cleanup_python_packages "${env_dir}"

# Apply patches
apply_flush_line_patch "${env_dir}" "/files/flush-line.patch" "${ANSIBLE_VERSION}"
apply_async_check_patch "${env_dir}" "/files/async-check.patch" "${ANSIBLE_VERSION}"
apply_recipe_patches "${env_dir}" '/files/patches'
