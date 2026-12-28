#!/usr/bin/env bash
set -ueo pipefail
image="${GANTRY_IMAGE:?GANTRY_IMAGE is required}"
token_dir="$(mktemp -d "${TMPDIR:-/var/tmp}/systemd-smoke.XXXXXXXXXX")"
container="test-systemd-ubuntu-${token_dir##*.}"
# shellcheck disable=SC2329 # invoked indirectly by the EXIT trap below
cleanup() {
  local status=$?
  if ! podman rm -f "${container}"; then
    status=1
  fi
  if ! rmdir -- "${token_dir}"; then
    status=1
  fi
  exit "${status}"
}
trap cleanup EXIT
podman run -d --pull=never --name "${container}" --user root "${image}"
for ((attempt = 1; attempt <= 7; attempt++)); do
  if podman exec "${container}" systemctl status; then
    printf '%s\n' 'test success'
    exit 0
  fi
  if ((attempt < 7)); then
    sleep 1
  fi
done
printf '%s\n' 'test failed' >&2
exit 1
