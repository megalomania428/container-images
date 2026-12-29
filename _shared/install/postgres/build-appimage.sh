#!/usr/bin/env bash
# cspell:ignore patchelf bitcode llvmjit RUNPATH SONAME psql sysusers appdir appimagetool
#
# Builds the PostgreSQL AppImage inside the image of _shared/install/postgres/Dockerfile.
# Usage: GANTRY_SOURCE=postgres17-debian13 GANTRY_VERSION=000 build-appimage.sh
set -ueo pipefail
: "${GANTRY_SOURCE:?GANTRY_SOURCE must be set (e.g., postgres17-debian13)}"
: "${GANTRY_VERSION:?GANTRY_VERSION must be set (e.g., 000)}"
: "${PG_MAJOR:?PG_MAJOR must come from the ENV of the build image}"
: "${PG_JIT:?PG_JIT must come from the ENV of the build image}"
RECIPE='/workspace/_shared/install/postgres'
export COMMON_SH='/workspace/_shared/install/ansible/common.sh'
# shellcheck source=/dev/null
source "${COMMON_SH}"
PG_PACKAGES=("postgresql-${PG_MAJOR}" "postgresql-client-${PG_MAJOR}")
# their libraries always come from the host, like those of is_host_lib
HOST_PACKAGES=(libc6 libgcc-s1 libstdc++6)
APP_NAME="${GANTRY_SOURCE}-${GANTRY_VERSION}"
APPDIR="/tmp/${APP_NAME}.AppDir"
SHARE_DIR="${APPDIR}/usr/share/postgresql-appimage"
TOOL_URL='https://github.com/AppImage/appimagetool/releases/latest/download'
APPIMAGETOOL="/tmp/appimagetool-$(uname -m).AppImage"
die() {
  echo "build-appimage.sh: $*" >&2
  exit 1
}
# Print every ELF file of the AppDir, NUL-terminated.
elf_files() {
  local path
  while IFS= read -r -d '' path; do
    [[ "$(head -c 4 "${path}" | tr -d '\0')" == $'\177ELF' ]] && printf '%s\0' "${path}"
  done < <(find "${APPDIR}" -type f -print0)
  return 0
}
# Copy a package file keeping its path; an absolute symlink becomes a copy of its
# target, which may lie outside the AppDir.
copy_path() {
  local src="$1" dst="${APPDIR}$1"
  mkdir -p "$(dirname "${dst}")"
  if [[ -L "${src}" && "$(readlink "${src}")" == /* ]]; then
    cp -RL "${src}" "${dst}"
  else
    cp -a "${src}" "${dst}"
  fi
}
# Print the package owning a library path as ldd shows it or as its real path.
lib_package() {
  local path pkg
  for path in "$@"; do
    pkg="$(dpkg -S "${path}" 2>/dev/null | grep -v '^diversion by ' | head -n 1)" || true
    if [[ -n "${pkg}" ]]; then
      printf '%s\n' "${pkg%%[:,]*}"
      return 0
    fi
  done
  return 1
}
echo "Building AppImage ${APP_NAME} of PostgreSQL ${PG_MAJOR}, JIT ${PG_JIT}"
rm -rf "${APPDIR}"
mkdir -p "${APPDIR}" "${SHARE_DIR}"
echo 'Copying PostgreSQL files…'
for pkg in "${PG_PACKAGES[@]}"; do
  while IFS= read -r src; do
    case "${src}" in
    "/usr/lib/postgresql/${PG_MAJOR}/"* | "/usr/share/postgresql/${PG_MAJOR}/"*) ;;
    *) continue ;;
    esac
    [[ -d "${src}" && ! -L "${src}" ]] && continue
    if [[ "${PG_JIT}" == '0' ]]; then
      case "${src}" in
      */lib/llvmjit* | */lib/bitcode/*) continue ;;
      esac
    fi
    copy_path "${src}"
  done < <(dpkg -L "${pkg}")
done
[[ -x "${APPDIR}/usr/lib/postgresql/${PG_MAJOR}/bin/postgres" ]] ||
  die "postgres of PostgreSQL ${PG_MAJOR} not found in ${PG_PACKAGES[*]}"
echo 'Resolving libraries by ldd…'
declare -A libs=() lib_dirs=() allowed=()
copied=0
while IFS= read -r -d '' elf; do
  while IFS= read -r line; do
    case "${line}" in
    *'=> not found'*) die "the build image lacks a library: ${elf}: ${line}" ;;
    *' => '/*)
      lib="${line#* => }"
      libs["${lib%% (0x*}"]=1
      ;;
    esac
  done < <(ldd "${elf}" 2>&1 || true)
done < <(elf_files)
mapfile -t deps < <(get_package_deps "${PG_PACKAGES[@]}")
for pkg in "${PG_PACKAGES[@]}" "${deps[@]}"; do
  [[ -n "${pkg}" ]] && allowed["${pkg}"]=1
done
for lib in "${!libs[@]}"; do
  name="$(basename "${lib}")"
  is_host_lib "${name}" && continue
  real="$(readlink -f "${lib}")"
  dir="$(dirname "${real}")"
  pkg="$(lib_package "${lib}" "${dir}/${name}" "${real}")" ||
    die "no package owns ${lib}"
  case " ${HOST_PACKAGES[*]} " in
  *" ${pkg} "*) continue ;;
  esac
  [[ -n "${allowed[${pkg}]:-}" ]] ||
    die "${lib} of ${pkg} is outside the Depends closure of ${PG_PACKAGES[*]}"
  mkdir -p "${APPDIR}${dir}"
  cp -a "${real}" "${APPDIR}${real}"
  if [[ "${name}" != "$(basename "${real}")" ]]; then
    ln -sfn "$(basename "${real}")" "${APPDIR}${dir}/${name}"
  fi
  lib_dirs["${dir}"]=1
  copied=$((copied + 1))
done
echo "Copied ${copied} of ${#libs[@]} libraries, the rest come from the host"
echo 'Setting RUNPATH…'
while IFS= read -r -d '' elf; do
  rpath=''
  for dir in "${!lib_dirs[@]}"; do
    rel="$(realpath -m --relative-to="$(dirname "${elf}")" "${APPDIR}${dir}")"
    rpath+="${rpath:+:}\$ORIGIN/${rel}"
  done
  patchelf --set-rpath "${rpath}" "${elf}"
done < <(elf_files)
bash "${RECIPE}/check-libs.sh" "${APPDIR}"
jit_files="$(find "${APPDIR}" -name 'llvmjit*' -o -name 'libLLVM*' -o -name bitcode)"
if [[ "${PG_JIT}" == '0' && -n "${jit_files}" ]]; then
  die "PG_JIT=0 but JIT files are in the AppDir: ${jit_files}"
fi
if [[ "${PG_JIT}" == '1' && "${jit_files}" != *llvmjit.so* ]]; then
  die 'PG_JIT=1 but llvmjit.so is missing from the AppDir'
fi
echo 'Generating AppRun, the launcher and the unit…'
fill() {
  sed -e "s/@PG_MAJOR@/${PG_MAJOR}/g" -e "s/@APP_NAME@/${APP_NAME}/g" \
    "${RECIPE}/$1" >"$2"
}
fill AppRun "${APPDIR}/AppRun"
for name in postgresql-appimage postgresql-appimage@.service \
  postgresql-appimage.sysusers postgresql-appimage.env; do
  fill "${name}" "${SHARE_DIR}/${name}"
done
chmod 0755 "${APPDIR}/AppRun" "${SHARE_DIR}/postgresql-appimage"
shellcheck "${APPDIR}/AppRun" "${SHARE_DIR}/postgresql-appimage"
cat >"${APPDIR}/${APP_NAME}.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=${APP_NAME}
Exec=psql
Icon=${APP_NAME}
Categories=Development;Database;
Terminal=true
EOF
# an empty PNG signature as the icon, like the other AppImages of the repository
printf '\x89PNG\r\n\x1a\n' >"${APPDIR}/${APP_NAME}.png"
echo 'Downloading appimagetool…'
curl -fsSLm 111 -o "${APPIMAGETOOL}" "${TOOL_URL}/${APPIMAGETOOL##*/}"
chmod +x "${APPIMAGETOOL}"
"${APPIMAGETOOL}" "${APPDIR}" "/tmp/${APP_NAME}.AppImage"
mkdir -p /output
cp "/tmp/${APP_NAME}.AppImage" /output/
echo "Build finished successfully: /output/${APP_NAME}.AppImage"
