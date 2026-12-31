#!/usr/bin/env bash
# cspell:ignore appimagetool

require_appimage_arch() {
  local arch
  arch="$(uname -m)" || return
  if [[ "$arch" != 'x86_64' ]]; then
    printf 'AppImage packaging requires amd64 (x86_64), got %s\n' "$arch" >&2
    return 1
  fi
}

require_appimage_inputs() {
  require_appimage_arch || return
  APPIMAGE_DOWNLOADS="/workspace/sources/${GANTRY_SOURCE}/_shared/downloads"
  local name path
  for name in appimagetool-x86_64.AppImage runtime-x86_64 "$@"; do
    path="${APPIMAGE_DOWNLOADS}/${name}"
    if [[ ! -f "$path" || ! -s "$path" || ! -r "$path" ]]; then
      printf 'Missing AppImage input: %s\n' "$path" >&2
      printf 'Run GANTRY_APPIMAGE=1 GANTRY_SOURCES=%s gantry build here first.\n' \
        "$GANTRY_SOURCE" >&2
      return 1
    fi
  done
}

run_appimagetool() (
  local work
  work="$(mktemp -d -p /var/tmp)" || exit
  trap 'rm -rf -- "$work"' EXIT
  install -m 755 "${APPIMAGE_DOWNLOADS}/appimagetool-x86_64.AppImage" \
    "${work}/appimagetool.AppImage" || exit
  APPIMAGE_EXTRACT_AND_RUN=1 TMPDIR="$work" "${work}/appimagetool.AppImage" \
    --runtime-file "${APPIMAGE_DOWNLOADS}/runtime-x86_64" "$@"
)

if [[ "${BASH_SOURCE[0]}" == "$0" && "${GANTRY_APPIMAGE:-0}" == '1' ]]; then
  require_appimage_arch
fi
