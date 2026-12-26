#!/usr/bin/env bash
# cspell:ignore radarr xmlstarlet cidfile
# Smoke test of the radarr image: the entrypoint of the image starts Radarr with an empty
# /config, and the API key is read and used only inside the container.
set -ueo pipefail
[[ $# -eq 1 ]] || {
  echo "usage: $0 IMAGE" >&2
  exit 2
}
image="$1"
expected_version='7.0.3.10918'
ready_seconds=240
# The probe runs inside the container: /ping, the key from config.xml, then the version.
# shellcheck disable=2016
probe='
base="http://127.0.0.1:7878" # DevSkim: ignore DS137138,DS162092
code="$(curl -sS --max-time 3 -o /tmp/ping.json -w "%{http_code}" \
  "${base}/ping")" || exit 1
[ "${code}" = 200 ] || exit 1
jq -e ".status == \"OK\"" /tmp/ping.json >/dev/null || exit 1
key="$(xmlstarlet sel -t -v "/Config/ApiKey" /config/config.xml)" || exit 1
[ -n "${key}" ] || exit 1
code="$(curl -sS --max-time 5 -H "X-Api-Key: ${key}" -o /tmp/status.json \
  -w "%{http_code}" "${base}/api/v3/system/status")" || exit 1
[ "${code}" = 200 ] || exit 1
jq -er ".version" /tmp/status.json
'
container_id=''
container=''
volume=''
owner=''
create_attempted=0
volume_attempted=0
cid_dir=''
version=''
cancelled=0
cleanup_resource() {
  local kind="$1" name="$2" attempt exists_rc identity found_id found_owner target before
  for attempt in 1 2; do
    before=${cancelled}
    exists_rc=0
    timeout -k 1 5 podman "${kind}" exists "${name}" || exists_rc=$?
    if [[ ${exists_rc} -eq 1 ]]; then
      return 0
    elif [[ ${exists_rc} -ne 0 ]]; then
      [[ ${cancelled} -ne ${before} ]] && continue
      echo "cannot determine whether ${kind} exists" >&2
      return 1
    fi
    before=${cancelled}
    if [[ "${kind}" == 'container' ]]; then
      identity="$(timeout -k 1 5 podman inspect \
        --format '{{.Id}} {{index .Config.Labels "io.radarr-smoke.owner"}}' \
        "${name}")" || {
        [[ ${cancelled} -ne ${before} ]] && continue
        echo 'cannot verify container ownership' >&2
        return 1
      }
      read -r found_id found_owner <<<"${identity}"
      if [[ ! "${found_id}" =~ ^[0-9a-f]{64}$ || "${found_owner}" != "${owner}" ]]; then
        echo 'container ownership does not match; refusing cleanup' >&2
        return 1
      fi
      target="${found_id}"
      if [[ ${result} -ne 0 && ${attempt} -eq 1 ]]; then
        echo '--- radarr container state ---' >&2
        timeout -k 1 5 podman inspect \
          --format '{{.State.Status}} exit={{.State.ExitCode}}' "${target}" >&2 ||
          echo 'container diagnostics failed or timed out' >&2
      fi
      before=${cancelled}
      timeout -k 1 15 podman rm -f -t 0 "${target}" >/dev/null
    else
      identity="$(timeout -k 1 5 podman volume inspect \
        --format '{{index .Labels "io.radarr-smoke.owner"}}' "${name}")" || {
        [[ ${cancelled} -ne ${before} ]] && continue
        echo 'cannot verify volume ownership' >&2
        return 1
      }
      if [[ "${identity}" != "${owner}" ]]; then
        echo 'volume ownership does not match; refusing cleanup' >&2
        return 1
      fi
      before=${cancelled}
      timeout -k 1 15 podman volume rm "${name}" >/dev/null
    fi
    if [[ $? -ne 0 && ${cancelled} -eq ${before} ]]; then
      echo "failed to remove ${kind}" >&2
      return 1
    fi
  done
  exists_rc=0
  timeout -k 1 5 podman "${kind}" exists "${name}" || exists_rc=$?
  if [[ ${exists_rc} -ne 1 ]]; then
    echo "${kind} remains or its removal cannot be confirmed" >&2
    return 1
  fi
}
cleanup() {
  local result=$? cleanup_result=0
  trap - EXIT
  trap 'cancelled=$((cancelled + 1)); result=129' HUP
  trap 'cancelled=$((cancelled + 1)); result=130' INT
  trap 'cancelled=$((cancelled + 1)); result=143' TERM
  set +e
  if [[ -z "${container_id}" && -n "${cid_dir}" && -s "${cid_dir}/cid" ]]; then
    container_id="$(<"${cid_dir}/cid")"
  fi
  if [[ ${create_attempted} -eq 1 ]]; then
    if [[ "${container_id}" =~ ^[0-9a-f]{64}$ ]]; then
      cleanup_resource container "${container_id}" || cleanup_result=1
    else
      cleanup_resource container "${container}" || cleanup_result=1
    fi
  fi
  if [[ ${volume_attempted} -eq 1 ]]; then
    cleanup_resource volume "${volume}" || cleanup_result=1
  fi
  if [[ -n "${cid_dir}" ]] && ! rm -rf -- "${cid_dir}"; then
    echo 'failed to remove the smoke test temporary directory' >&2
    cleanup_result=1
  fi
  if [[ ${result} -eq 0 && ${cleanup_result} -ne 0 ]]; then
    result=1
  fi
  if [[ ${result} -eq 0 ]]; then
    echo "radarr smoke test passed, API version ${version}"
  fi
  exit "${result}"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
cid_dir="$(mktemp -d "${TMPDIR:-/tmp}/radarr-smoke.XXXXXXXXXXXXXXXX")"
owner="${cid_dir##*/}"
container="radarr-smoke-${owner#radarr-smoke.}"
volume="${container}-config"
volume_exists=0
timeout -k 1 5 podman volume exists "${volume}" || volume_exists=$?
if [[ ${volume_exists} -ne 1 ]]; then
  echo 'volume name is occupied or its availability cannot be determined' >&2
  exit 1
fi
volume_attempted=1
if ! timeout -k 1 30 podman volume create \
  --label "io.radarr-smoke.owner=${owner}" "${volume}" >/dev/null; then
  echo 'volume creation failed or timed out' >&2
  exit 1
fi
volume_owner="$(timeout -k 1 5 podman volume inspect \
  --format '{{index .Labels "io.radarr-smoke.owner"}}' "${volume}")" || {
  echo 'cannot verify volume ownership' >&2
  exit 1
}
if [[ "${volume_owner}" != "${owner}" ]]; then
  echo 'volume ownership does not match; refusing to attach it' >&2
  exit 1
fi
create_attempted=1
if ! timeout -k 1 30 podman create --pull=never --http-proxy=false \
  --label "io.radarr-smoke.owner=${owner}" --cidfile "${cid_dir}/cid" \
  --name "${container}" --volume "${volume}:/config" "${image}" >/dev/null; then
  echo 'container creation failed or timed out' >&2
  exit 1
fi
if [[ -s "${cid_dir}/cid" ]]; then
  container_id="$(<"${cid_dir}/cid")"
fi
if [[ ! "${container_id}" =~ ^[0-9a-f]{64}$ ]]; then
  echo 'container creation returned no valid container ID' >&2
  exit 1
fi
if ! timeout -k 1 30 podman start "${container_id}" >/dev/null; then
  echo 'container start failed or timed out' >&2
  exit 1
fi
deadline=$((SECONDS + ready_seconds))
while :; do
  left=$((deadline - SECONDS))
  [[ ${left} -gt 1 ]] || {
    echo "radarr API was not ready within ${ready_seconds} seconds" >&2
    exit 1
  }
  if ! state="$(timeout -k 1 $((left - 1 < 10 ? left - 1 : 10)) podman inspect \
    --format '{{.State.Running}}' "${container_id}")"; then
    echo 'container inspection failed or timed out' >&2
    exit 1
  fi
  [[ "${state}" == 'true' ]] || {
    echo 'the radarr container stopped before the API became ready' >&2
    exit 1
  }
  left=$((deadline - SECONDS))
  [[ ${left} -gt 1 ]] || {
    echo "radarr API was not ready within ${ready_seconds} seconds" >&2
    exit 1
  }
  if version="$(timeout -k 1 $((left - 1 < 10 ? left - 1 : 10)) podman exec \
    "${container_id}" sh -c "${probe}" 2>/dev/null)"; then
    break
  else
    probe_rc=$?
    case "${probe_rc}" in
    124 | 137)
      echo 'container API probe timed out' >&2
      exit 1
      ;;
    125 | 126 | 127)
      echo 'container API probe could not be executed' >&2
      exit 1
      ;;
    esac
  fi
  left=$((deadline - SECONDS))
  if [[ ${left} -gt 0 ]]; then
    sleep $((left < 2 ? left : 2))
  fi
done
[[ "${version}" == "${expected_version}" ]] || {
  echo "radarr reports version '${version}', expected ${expected_version}" >&2
  exit 1
}
