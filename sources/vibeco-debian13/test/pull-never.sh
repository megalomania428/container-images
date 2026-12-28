#!/usr/bin/env bash
# Runs outer.sh so that the engine never pulls the tested image: the run command of
# Podman pulls even a local image under pull_policy="always".
set -ueo pipefail
: "${GANTRY_IMAGE:?GANTRY_IMAGE is required}"
# A function reaches only the bash processes started here, unlike a PATH entry or a
# config file, and leaves runs of other images to the policy of the host.
podman() {
  local -a args=("$@")
  local i=0 arg
  while [[ ${args[i]-} == -* ]]; do
    i=$((i + 1))
  done
  if [[ ${args[i]-} == 'run' ]]; then
    for arg in "${args[@]:i+1}"; do
      if [[ ${arg} == "${GANTRY_IMAGE}" ]]; then
        args=("${args[@]:0:i+1}" --pull=never "${args[@]:i+1}")
        break
      fi
    done
  fi
  command podman "${args[@]}"
}
export -f podman
script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
exec bash "${script_dir}/../../../_shared/test/coding/outer.sh" "${GANTRY_IMAGE}"
