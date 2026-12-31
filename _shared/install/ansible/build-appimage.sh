#!/usr/bin/env bash
# cspell:ignore manylinux libcst appdir appimagetool apprun pkgs sitecustomize sshconfig
set -euo pipefail
# Builds AppImage for ansible-NN tags.
# Runs inside the builder stage of the ansible image built with GANTRY_APPIMAGE=1.
# Usage: GANTRY_SOURCE=ansible-11 GANTRY_VERSION=001 \
#   GANTRY_PYENV_VERSION=3.11.17 build-appimage.sh
# Requires pyenv with Python and the inputs staged by the AppImage build.
: "${GANTRY_SOURCE:?GANTRY_SOURCE environment variable must be set (e.g., ansible-11)}"
: "${GANTRY_VERSION:?GANTRY_VERSION environment variable must be set (e.g., 001)}"
: "${GANTRY_PYENV_VERSION:?GANTRY_PYENV_VERSION must be set}"
# shellcheck source=/dev/null
source /workspace/_shared/install/appimage-tools.sh
require_appimage_inputs rustc.tar.xz rust-std.tar.xz cargo.tar.xz
case "$GANTRY_SOURCE" in
ansible-*) ;;
*)
  printf 'Unknown Ansible source: %s\n' "$GANTRY_SOURCE" >&2
  exit 1
  ;;
esac
REQUIREMENTS="/workspace/sources/${GANTRY_SOURCE}/requirements.txt"
if [[ ! -r "$REQUIREMENTS" ]]; then
  printf 'Missing requirements: %s\n' "$REQUIREMENTS" >&2
  exit 1
fi
# Source common functions from mounted workspace so changes take effect
# without rebuilding the builder image
# shellcheck disable=SC1091
source /workspace/_shared/install/ansible/common.sh
# Install runtime packages inside the running container so dpkg -L works.
# This avoids rebuilding the builder image when package list changes.
export DEBIAN_FRONTEND=noninteractive
echo "Installing runtime packages…"
apt-get update -q
read -ra _rt_pkgs <<<"$(python_runtime_packages)"
apt-get install -y --no-install-recommends "${_rt_pkgs[@]}"
rm -rf /var/lib/apt/lists/*
APP_NAME="${GANTRY_SOURCE}-${GANTRY_VERSION}"
APPDIR="${PYENV_ROOT}/versions/${GANTRY_PYENV_VERSION}"
echo "Building AppImage for ${GANTRY_SOURCE} with Python ${GANTRY_PYENV_VERSION}"
cd "$APPDIR"
# Create sitecustomize.py for portable shebangs
echo "Creating sitecustomize.py…"
SITE_PACKAGES_DIR="$(find lib -type d -name site-packages | head -n1)"
cat >"${SITE_PACKAGES_DIR}/sitecustomize.py" <<'SITECUSTOMIZE_EOF'
from pip._vendor.distlib.scripts import ScriptMaker
ScriptMaker._build_shebang = lambda self, exe, post: b'#!/usr/bin/env python3' + post + b'\n'
SITECUSTOMIZE_EOF
echo "Upgrading pip, setuptools, wheel…"
bin/python -m pip install --upgrade --force-reinstall pip setuptools wheel
# libcst wheels require newer glibc than the builder, so compile from source.
echo 'Installing Rust toolchain…'
rust_dir="$(mktemp -d -p /var/tmp)"
trap 'rm -rf -- "$rust_dir"' EXIT
export CARGO_HOME="${rust_dir}/cargo"
for component in rustc rust-std cargo; do
  mkdir -p "${rust_dir}/${component}"
  tar -xJf "${APPIMAGE_DOWNLOADS}/${component}.tar.xz" --strip-components=1 \
    -C "${rust_dir}/${component}"
  "${rust_dir}/${component}/install.sh" \
    --prefix="${rust_dir}/toolchain" --disable-ldconfig
done
export PATH="${rust_dir}/toolchain/bin:${PATH}"
echo 'Installing ansible packages from requirements.txt…'
bin/python -m pip install -r "$REQUIREMENTS"
# Bundle Python runtime libraries
echo "Bundling Python runtime libraries…"
read -ra _pkg_array <<<"$(python_runtime_packages)"
copy_system_libs "$APPDIR" "${_pkg_array[@]}"
PATCH_DIR="/workspace/_shared/install/ansible"
echo "Creating AppRun…"
cat >AppRun <<'APPRUN_HEADER'
#!/usr/bin/env bash
HERE="$(dirname "$(readlink -f "$0")")"
CMD="$(basename "$0")"
_APP_PATH="${HERE}/bin:${HERE}/usr/bin:${HERE}/usr/sbin:${HERE}/sbin"
APPRUN_HEADER
ANSIBLE_VERSION="${GANTRY_SOURCE#ansible-}"
apply_flush_line_patch \
  "$APPDIR" "${PATCH_DIR}/flush-line.patch" "${ANSIBLE_VERSION}"
apply_async_check_patch \
  "$APPDIR" "${PATCH_DIR}/async-check.patch" "${ANSIBLE_VERSION}"
apply_recipe_patches "$APPDIR" "/workspace/sources/${GANTRY_SOURCE}/patches"
cd "$APPDIR"
# shellcheck disable=2016
_DEFAULT_BIN='${HERE}/bin/python'
cat >>AppRun <<'EOF'
export LD_LIBRARY_PATH="${HERE}/lib:${HERE}/lib64:${LD_LIBRARY_PATH:-}"
export PATH="${HERE}/bin:${HERE}/usr/bin:${PATH}"
export PYTHONHOME="${HERE}"
export PYTHONPATH="${HERE}/lib/python"
_SITE_PKG="$(echo "${HERE}"/lib/python*/site-packages)"
export ANSIBLE_COLLECTIONS_PATH="${HOME}/.ansible/collections:\
${_SITE_PKG}/ansible_collections"
: "${ANSIBLE_USERDIR:="${HOME}/.ansible"}"
/usr/bin/env mkdir -vp "${ANSIBLE_USERDIR}"/{ssh,tmp}
/usr/bin/env cat >"${ANSIBLE_USERDIR}/ssh/config" <<SSHCONFIG
# ssh config for Ansible
SendEnv=LC_*
SendEnv=LANG
SendEnv=ANSIBLE_*
SendEnv=RSYNC_RSH
ForwardAgent=yes
ControlMaster=auto
ControlPersist=111m
HostKeyAlgorithms=ssh-ed25519
StrictHostKeyChecking=accept-new
PreferredAuthentications=publickey
ControlPath=${ANSIBLE_USERDIR}/ssh/host-%r@%h:%p
UserKnownHostsFile=${ANSIBLE_USERDIR}/ssh/known_hosts
Include ${ANSIBLE_USERDIR}/ssh/conf.d/*
SSHCONFIG
export ANSIBLE_SSH_ARGS="-F ${ANSIBLE_USERDIR}/ssh/config"
EOF
cleanup_python_packages "$APPDIR"
cat >>AppRun <<EOF
if [[ "\${CMD}" != "AppRun" ]] &&
  _BIN="\$(PATH="\${_APP_PATH}" command -v "\${CMD}" 2>/dev/null)"; then
  exec "\${_BIN}" "\$@"
fi
if [[ \$# -gt 0 ]] && _BIN="\$(PATH="\${_APP_PATH}" command -v "\$1" 2>/dev/null)"; then
  shift
  exec "\${_BIN}" "\$@"
fi
exec "${_DEFAULT_BIN}" "\$@"
EOF
chmod +x AppRun
echo "Creating desktop file…"
cat >"${APP_NAME}.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=${APP_NAME}
Exec=${APP_NAME}
Icon=${APP_NAME}
Categories=Development;
Terminal=true
EOF
echo "Creating icon…"
printf '\x89PNG\r\n\x1a\n' >"${APP_NAME}.png"
echo "Building AppImage…"
run_appimagetool "${APPDIR}" "${APP_NAME}.AppImage"
mkdir -p /output
cp "${APP_NAME}.AppImage" /output/
echo "Build finished successfully!"
echo "  /output/${APP_NAME}.AppImage"
