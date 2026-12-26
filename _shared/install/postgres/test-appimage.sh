#!/usr/bin/env bash
# cspell:ignore fusermount PGPORT PGDATA initdb runuser pgai llvmjit trgm bitcode psql
# cspell:ignore urandom regextype multibyte journalctl tmpfs
#
# APPIMAGE_TEST of the postgres recipe, run by _shared/_all/appimage.sh from the
# repository root. Starts the server of APPIMAGE_FILE by postgresql-appimage@.service
# in systemd containers.
set -ueo pipefail
# First without FUSE from an extracted copy, then mounted through FUSE. A runner
# without working FUSE fails the test instead of skipping.
: "${TAG:?TAG must be set}"
: "${APPIMAGE_FILE:?APPIMAGE_FILE must be set}"
: "${TARGET_REGISTRY:?TARGET_REGISTRY must be set}"
read -r PG_MAJOR PG_JIT < <(
  # shellcheck disable=2016
  PUSHING=1 TAG="${TAG}" bash -c 'source "sources/${TAG}/vars.sh" >/dev/null
    printf "%s %s\n" "${PG_MAJOR}" "${PG_JIT}"'
)
[[ -n "${PG_MAJOR:-}" && -n "${PG_JIT:-}" ]] || {
  echo "test-appimage.sh: cannot read PG_MAJOR and PG_JIT of [${TAG}]" >&2
  exit 1
}
SYSTEMD_IMAGE="${TARGET_REGISTRY}/systemd-debian13:latest"
INSTANCE="${PG_MAJOR}-main"
UNIT="postgresql-appimage@${INSTANCE}.service"
APPIMAGE_NAME="$(basename "${APPIMAGE_FILE}")"
APPIMAGE_PATH="/opt/postgresql-appimage/${APPIMAGE_NAME}"
STATE_DIR='/var/lib/postgresql-appimage'
LAUNCHER='/usr/local/sbin/postgresql-appimage'
# the INITDB_ARGS line of the environment file, no line when empty
INITDB_LINE=''
SUFFIX="$(od -An -N4 -tx4 /dev/urandom | tr -d ' \n')"
CONTAINERS=()
CURRENT=''
# the server started by the last check_server and the stops of the current container
SERVER_EXE=''
STOPS=0
cleanup() {
  local rc=$? name
  for name in "${CONTAINERS[@]+"${CONTAINERS[@]}"}"; do
    podman rm -f "${name}" >/dev/null 2>&1 || true
  done
  exit "${rc}"
}
trap cleanup EXIT INT TERM
fail() {
  echo "test-appimage.sh: FAIL: $*" >&2
  if [[ -n "${CURRENT}" ]]; then
    podman exec "${CURRENT}" journalctl -u "${UNIT}" --no-pager -n 100 >&2 || true
  fi
  exit 1
}
in_c() {
  podman exec "${CURRENT}" "$@"
}
# Run one psql query as postgres through the launcher with the unit environment.
pg_query() {
  # shellcheck disable=2016
  timeout 120 podman exec "${CURRENT}" runuser -u postgres -- bash -c \
    'set -a; source "/etc/default/postgresql-appimage-$1"; set +a
    exec /usr/local/sbin/postgresql-appimage "$1" run psql -XAt -c "$2"' \
    pg-query "${INSTANCE}" "$1"
}
# Start a systemd container from SYSTEMD_IMAGE with extra podman arguments.
start_container() {
  local name="$1" state='' try
  shift
  CONTAINERS+=("${name}")
  CURRENT="${name}"
  STOPS=0
  podman run -d --name "${name}" --user root "$@" "${SYSTEMD_IMAGE}" >/dev/null
  for try in $(seq 60); do
    state="$(in_c systemctl is-system-running 2>/dev/null || true)"
    [[ "${state}" == 'running' || "${state}" == 'degraded' ]] && break
    echo "waiting for systemd in [${name}]: [${state}], try ${try}"
    sleep 1
  done
  [[ "${state}" == 'running' || "${state}" == 'degraded' ]] ||
    fail "systemd in [${name}] is not ready: [${state}]"
  in_c mkdir -p "$(dirname "${APPIMAGE_PATH}")"
  podman cp "${APPIMAGE_FILE}" "${name}:${APPIMAGE_PATH}"
  in_c chmod 0755 "${APPIMAGE_PATH}"
}
# Install the unit from the AppImage and write the environment of the instance.
install_unit() {
  local -a lines=("APPIMAGE=${APPIMAGE_PATH}" 'PGPORT=5433')
  if [[ -n "${INITDB_LINE}" ]]; then
    lines+=("${INITDB_LINE}")
  fi
  podman exec "$@" "${CURRENT}" "${APPIMAGE_PATH}" install-systemd ||
    fail 'install-systemd failed'
  # a port other than the default 5432 shows that PGPORT reaches the server
  printf '%s\n' "${lines[@]}" |
    podman exec -i "${CURRENT}" tee "/etc/default/postgresql-appimage-${INSTANCE}" \
      >/dev/null
  in_c systemd-analyze verify --man=no "${UNIT}" || fail 'systemd-analyze verify failed'
}
# Check pg_hba.conf of the new cluster: no trust, the given methods of the lines.
# Usage: check_hba <host method>
check_hba() {
  local hba
  hba="$(in_c grep -Ev '^[[:space:]]*(#|$)' "${STATE_DIR}/${INSTANCE}/pg_hba.conf")"
  if grep -Eqw 'trust' <<<"${hba}"; then
    fail "pg_hba.conf of the new cluster allows trust: ${hba//$'\n'/ | }"
  fi
  grep -Eq "^local .* peer\$" <<<"${hba}" || fail "no peer for local in: ${hba}"
  grep -Eq "^host .* $1\$" <<<"${hba}" || fail "no $1 for host in: ${hba}"
}
# Check that the server runs from the copy the instance points to and print its name.
check_copy_exe() {
  local copy
  copy="$(in_c cat "${STATE_DIR}/instances/${INSTANCE}")"
  [[ "${SERVER_EXE}" == "${STATE_DIR}/${copy}/usr/lib/postgresql/${PG_MAJOR}/bin/"* ]] ||
    fail "postgres runs from [${SERVER_EXE}], not from the copy [${copy}]"
  printf '%s\n' "${copy}"
}
# Count the extractions logged by the launcher in the journal of the unit.
extractions() {
  in_c journalctl -u "${UNIT}" --no-pager -o cat |
    grep -c '^postgresql-appimage: extracted ' || true
}
# Start the unit and check the main process, its binary path, queries and reload.
# Usage: check_server <shell pattern of the postgres binary path>
check_server() {
  local exe_pattern="$1" pid exe jit want_jit='f' work_mem
  timeout 180 podman exec "${CURRENT}" systemctl start "${UNIT}" ||
    fail "systemctl start ${UNIT} failed"
  pid="$(in_c systemctl show -P MainPID "${UNIT}")"
  [[ "$(in_c cat "/proc/${pid}/comm")" == 'postgres' ]] ||
    fail "MainPID ${pid} of ${UNIT} is no postgres process"
  # root of a rootless container has no ptrace right to the process of postgres
  exe="$(in_c runuser -u postgres -- readlink "/proc/${pid}/exe")" ||
    fail "cannot read the binary of MainPID ${pid}"
  # shellcheck disable=2053
  [[ "${exe}" == ${exe_pattern} ]] ||
    fail "postgres runs from [${exe}], expected [${exe_pattern}]"
  SERVER_EXE="${exe}"
  [[ "$(pg_query 'select 1')" == '1' ]] || fail 'select 1 failed'
  [[ "$(pg_query 'show port')" == '5433' ]] || fail 'the server ignores PGPORT'
  jit="$(pg_query 'select pg_jit_available()')"
  [[ "${PG_JIT}" == '1' ]] && want_jit='t'
  [[ "${jit}" == "${want_jit}" ]] ||
    fail "pg_jit_available() is [${jit}] with PG_JIT=${PG_JIT}"
  # a value new for every start, so an earlier ALTER SYSTEM cannot pass the check
  work_mem="$((7 + STOPS))MB"
  pg_query "alter system set work_mem = '${work_mem}'" >/dev/null
  in_c systemctl reload "${UNIT}"
  for _ in $(seq 20); do
    [[ "$(pg_query 'show work_mem')" == "${work_mem}" ]] && return 0
    sleep 1
  done
  fail 'systemctl reload did not apply work_mem'
}
# Stop the unit and check a clean shutdown without SIGKILL to postgres: every stop
# of the container adds one shutdown message to the journal of the unit.
check_stop() {
  local journal shutdowns mounts
  local sigkill='Killing process [0-9]+ \(postgres\) with signal SIGKILL'
  timeout 180 podman exec "${CURRENT}" systemctl stop "${UNIT}" ||
    fail "systemctl stop ${UNIT} failed"
  [[ "$(in_c systemctl show -P Result "${UNIT}")" == 'success' ]] ||
    fail "${UNIT} did not stop with success"
  STOPS=$((STOPS + 1))
  # journald may get the last lines of postgres a little after the stop
  for _ in $(seq 10); do
    journal="$(in_c journalctl -u "${UNIT}" --no-pager -o cat)"
    shutdowns="$(grep -c 'database system is shut down' <<<"${journal}" || true)"
    [[ "${shutdowns}" == "${STOPS}" ]] && break
    sleep 1
  done
  [[ "${shutdowns}" == "${STOPS}" ]] ||
    fail "[database system is shut down] ${shutdowns} times after ${STOPS} stops"
  if grep -Eq "${sigkill}" <<<"${journal}"; then
    fail 'postgres got SIGKILL on stop'
  fi
  mounts="$(in_c grep '/\.mount_' /proc/mounts || true)"
  [[ -z "${mounts}" ]] || fail "mounts of the AppImage left after the stop: ${mounts}"
}
echo '=== extracted copy without FUSE ==='
# the tmpfs holds the AppImage with a 255-byte name, which the overlay of some hosts
# cannot create
LONG_DIR='/opt/pgai-long'
start_container "pgai-extract-${SUFFIX}" --tmpfs "${LONG_DIR}:rw,exec,mode=0755"
# the explicit --auth-host must override the default of the launcher
INITDB_LINE='INITDB_ARGS="--encoding=UTF8 --locale=C.UTF-8 --auth-host=reject"'
install_unit -e APPIMAGE_EXTRACT_AND_RUN=1
check_server "${STATE_DIR}/${APPIMAGE_NAME}-*/usr/lib/postgresql/${PG_MAJOR}/bin/postgres"
check_hba reject
key="$(check_copy_exe)"
podman cp _shared/install/postgres/check-libs.sh "${CURRENT}:/tmp/check-libs.sh"
podman cp _shared/install/ansible/common.sh "${CURRENT}:/tmp/common.sh"
in_c env COMMON_SH=/tmp/common.sh bash /tmp/check-libs.sh "${STATE_DIR}/${key}" ||
  fail 'libraries of the extracted copy resolve outside of it'
jit_files="$(in_c find "${STATE_DIR}/${key}" -name 'llvmjit*' -o -name 'libLLVM*' \
  -o -name bitcode)"
if [[ "${PG_JIT}" == '0' && -n "${jit_files}" ]]; then
  fail "JIT files in the AppImage with PG_JIT=0: ${jit_files}"
fi
# the unit passes PGPORT as -p, so a port of the cluster configuration is ignored
pg_query 'alter system set port = 5432' >/dev/null
check_stop
check_server "${STATE_DIR}/${key}/usr/lib/postgresql/${PG_MAJOR}/bin/postgres"
pg_query 'alter system reset port' >/dev/null
check_stop
inode="$(in_c stat -c %i "${STATE_DIR}/${key}")"
check_server "${STATE_DIR}/${key}/usr/lib/postgresql/${PG_MAJOR}/bin/postgres"
check_stop
new_inode="$(in_c stat -c %i "${STATE_DIR}/${key}")"
[[ "$(extractions)" == '1' && "${new_inode}" == "${inode}" ]] ||
  fail 'the second start extracted the AppImage again'
# Unusual names get a valid copy name, extracted once, whatever the locale of the
# launcher: a backslash with a space, the longest file name of 255 bytes, whose copy
# name must still fit into 255 bytes.
#
# Names cut by the launcher inside a UTF-8 character and names that are not UTF-8 are
# printf %b templates expanded in the container: podman exec cannot carry such bytes.
name_run() {
  # shellcheck disable=2016
  in_c runuser -u postgres -- env LC_ALL="$3" LANG="$3" bash -c \
    'APPIMAGE="$(printf %b "$1")" exec "$2" "$3" run postgres --version 2>&1' \
    name-run "$1" "${LAUNCHER}" "$2"
}
# a copy name of the launcher format in bytes, whatever the locale of this script
copy_name_ok() {
  local LC_ALL=C
  [[ "$1" =~ ^[^/]+-[0-9a-f]{64}$ && "${#1}" -le 255 ]]
}
check_name() {
  local template="$1" instance="$2" locale="$3" first second copy
  # shellcheck disable=2016
  in_c bash -c 'cp "$1" "$(printf %b "$2")"' name-cp "${APPIMAGE_PATH}" "${template}"
  first="$(name_run "${template}" "${instance}" "${locale}")" ||
    fail "the launcher failed for an unusual name in [${locale}]: ${first}"
  second="$(name_run "${template}" "${instance}" "${locale}")" ||
    fail "the second run failed for an unusual name in [${locale}]: ${second}"
  copy="$(in_c cat "${STATE_DIR}/instances/${instance}")"
  copy_name_ok "${copy}" || fail "invalid copy name [${copy}] in [${locale}]"
  # shellcheck disable=2016
  in_c bash -c 'test -x "$1/$(<"$1/instances/$2")/AppRun"' name-test \
    "${STATE_DIR}" "${instance}" || fail "no copy [${copy}] was extracted"
  [[ "${first}" == *'extracted '* && "${second}" != *'extracted '* ]] ||
    fail "the unusual name was extracted again in [${locale}]: ${second}"
  # a copy no instance uses is swept by the next run of the launcher; a copy the
  # launcher does not recognize as its own would stay
  # shellcheck disable=2016
  in_c bash -c 'state="$1" copy="$(<"$1/instances/$2")"
    rm -f "$state/instances/$2" "$(printf %b "$3")"
    runuser -u postgres -- env APPIMAGE="$4" LC_ALL="$5" LANG="$5" "$6" "$2" run \
      postgres --version >/dev/null 2>&1 || exit 2
    rm -f "$state/instances/$2"
    ! test -e "$state/$copy"' name-sweep "${STATE_DIR}" "${instance}" "${template}" \
    "${APPIMAGE_PATH}" "${locale}" "${LAUNCHER}" ||
    fail "the copy of the unusual name was not swept in [${locale}]"
}
DIR_OF_APPIMAGE="$(dirname "${APPIMAGE_PATH}")"
ascii127="$(head -c 127 /dev/zero | tr '\0' 'n')"
long_name="$(head -c 255 /dev/zero | tr '\0' 'n')"
check_name "${DIR_OF_APPIMAGE}"'/odd\\ name.AppImage' odd-4 C.UTF-8
check_name "${LONG_DIR}/${long_name}" long-4 C.UTF-8
for locale in C C.UTF-8; do
  # the 128-byte cut falls inside the two bytes of é
  check_name "${LONG_DIR}/${ascii127}"'\xc3\xa9.AppImage' multibyte-4 "${locale}"
  # a lone lead byte of a UTF-8 sequence at the cut, and bytes no UTF-8 can hold
  check_name "${LONG_DIR}/${ascii127}"'\xe9.AppImage' latin-4 "${locale}"
  check_name "${LONG_DIR}"'/bad\xff\xfe-name.AppImage' invalid-4 "${locale}"
done
# Another file under the same name, replaced under a running server: clients keep
# using the copy of the server until the next start of the unit switches to a new one.
check_server "${STATE_DIR}/${key}/usr/lib/postgresql/${PG_MAJOR}/bin/postgres"
in_c bash -c "printf 'test-appimage' >>'${APPIMAGE_PATH}'"
[[ "$(pg_query 'select 1')" == '1' ]] || fail 'select 1 after the replacement failed'
in_c test -x "${STATE_DIR}/${key}/AppRun" ||
  fail "a client removed the copy [${key}] of the running server"
[[ "$(in_c cat "${STATE_DIR}/instances/${INSTANCE}")" == "${key}" ]] ||
  fail "a client switched the instance away from the copy [${key}] of the server"
# CREATE EXTENSION loads a module of the running server from its copy only now
pg_query 'create extension pg_trgm' >/dev/null
[[ "$(pg_query "select similarity('abc', 'abc')")" == '1' ]] ||
  fail 'a module of the running server cannot be loaded from its copy'
check_stop
check_server "${STATE_DIR}/${APPIMAGE_NAME}-*/usr/lib/postgresql/${PG_MAJOR}/bin/postgres"
new_key="$(check_copy_exe)"
check_stop
[[ "${new_key}" != "${key}" ]] || fail 'a replaced AppImage was not extracted anew'
# a failed write into the state directory must fail the launcher, not pass silently
in_c rm -f "${STATE_DIR}/instances/${INSTANCE}"
in_c chmod 0555 "${STATE_DIR}/instances"
if out="$(in_c runuser -u postgres -- env APPIMAGE="${APPIMAGE_PATH}" "${LAUNCHER}" \
  "${INSTANCE}" run postgres --version 2>&1)"; then
  fail "the launcher succeeded without write access to the state directory: ${out}"
fi
[[ "${out}" != *'extracted '* ]] || fail "the failed launcher reported success: ${out}"
in_c chmod 0755 "${STATE_DIR}/instances"
# a failed step of the sweep must fail the launcher: the unused copy cannot be moved
# away (a directory needs a write right to move), no pointer of the instance exists
launcher_fails() {
  local what="$1"
  if out="$(in_c runuser -u postgres -- env APPIMAGE="${APPIMAGE_PATH}" "${LAUNCHER}" \
    "${INSTANCE}" run postgres --version 2>&1)"; then
    fail "the launcher succeeded though ${what}: ${out}"
  fi
  [[ "${out}" != *'extracted '* ]] || fail "the failed launcher reported success: ${out}"
}
in_c test -x "${STATE_DIR}/${new_key}/AppRun" || fail 'no unused copy for the sweep test'
in_c chmod 0555 "${STATE_DIR}/${new_key}"
launcher_fails 'the unused copy cannot be removed'
in_c chmod 0755 "${STATE_DIR}/${new_key}"
# the pointers of other instances cannot be listed: search right without read right,
# the copy another instance points to must stay
in_c runuser -u postgres -- bash -c \
  "printf '%s\n' '${new_key}' >'${STATE_DIR}/instances/other-5'"
in_c chmod 0311 "${STATE_DIR}/instances"
launcher_fails 'the pointers of other instances cannot be listed'
in_c chmod 0755 "${STATE_DIR}/instances"
in_c test -x "${STATE_DIR}/${new_key}/AppRun" ||
  fail "the copy [${new_key}] of another instance was removed"
in_c rm -f "${STATE_DIR}/instances/other-5"
# the sweep cannot list the state directory: search right without read right
state_mode="$(in_c stat -c %a "${STATE_DIR}")"
in_c chmod 0311 "${STATE_DIR}"
launcher_fails 'the state directory cannot be listed'
in_c chmod "${state_mode}" "${STATE_DIR}"
# run by root, the launcher works as postgres: no file of root in the state directory
in_c rm -rf "${STATE_DIR}/instances/${INSTANCE}" "${STATE_DIR}/${new_key}"
out="$(in_c env APPIMAGE="${APPIMAGE_PATH}" "${LAUNCHER}" "${INSTANCE}" run postgres \
  --version 2>&1)" || fail "the launcher run by root failed: ${out}"
[[ "${out}" == *"(PostgreSQL) ${PG_MAJOR}"* ]] || fail "unexpected version output: ${out}"
foreign="$(in_c find "${STATE_DIR}" -mindepth 1 ! -user postgres)"
[[ -z "${foreign}" ]] || fail "files in the state directory not of postgres: ${foreign}"
if in_c runuser -u nobody -- env APPIMAGE="${APPIMAGE_PATH}" "${LAUNCHER}" \
  "${INSTANCE}" run postgres --version >/dev/null 2>&1; then
  fail 'the launcher run by another user did not fail'
fi
check_server "${STATE_DIR}/${APPIMAGE_NAME}-*/usr/lib/postgresql/${PG_MAJOR}/bin/postgres"
check_stop
# copies and leftovers of extraction only: PGDATA of the instance lies there as well
copies="$(in_c find "${STATE_DIR}" -mindepth 1 -maxdepth 1 -type d \
  \( -name .extract -o -regextype posix-extended -regex '.*-[0-9a-f]{64}' \) \
  -printf '%f\n')"
[[ "${copies}" == "${new_key}" ]] ||
  fail "only the copy [${new_key}] must be left, found: ${copies//$'\n'/ }"
echo '=== mounted through FUSE ==='
[[ -c /dev/fuse ]] || fail 'the host has no /dev/fuse, the FUSE scenario cannot run'
INITDB_LINE=''
start_container "pgai-fuse-${SUFFIX}" --device /dev/fuse --cap-add SYS_ADMIN
timeout 300 podman exec "${CURRENT}" bash -c \
  'apt-get update -q && apt-get install -y --no-install-recommends fuse3' ||
  fail 'cannot install fuse3 into the test container'
in_c test -u /usr/bin/fusermount3 || fail 'fusermount3 is not setuid'
install_unit
if ! out="$(timeout 60 podman exec "${CURRENT}" runuser -u postgres -- \
  "${APPIMAGE_PATH}" postgres --version 2>&1)"; then
  fail "the AppImage cannot be mounted through FUSE by postgres here: ${out}"
fi
check_server '/tmp/.mount_*/usr/lib/postgresql/*/bin/postgres'
check_hba scram-sha-256
check_stop
if in_c test -e "${STATE_DIR}/instances/${INSTANCE}"; then
  fail 'the FUSE scenario used an extracted copy'
fi
echo "test-appimage.sh: all checks of ${APPIMAGE_NAME} passed"
