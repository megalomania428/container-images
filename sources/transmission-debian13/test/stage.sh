#!/usr/bin/env bash
# cspell:ignore autoconf automake autoreconf ctest debhelper msmtp notarget trixie
# Behavior of the unchanged Dockerfile test stage: real dh_auto_test, CTest and
# Automake run light fixtures that replace the pinned sources in a temporary context.
set -euo pipefail
src=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/var/tmp}/transmission-stage.XXXXXX")
repo=${tmp##*/}
repo="localhost/${repo,,}" # DevSkim: ignore DS162092
tags=()
cleanup() {
  local tag
  for tag in "${tags[@]}"; do
    if podman image exists "$repo:$tag"; then podman rmi "$repo:$tag" >/dev/null; fi
  done
  rm -rf -- "$tmp"
}
trap cleanup EXIT

mkdir "$tmp/tools"
tags+=(tools)
podman build --force-rm --layers=false -t "$repo:tools" -f - "$tmp/tools" <<'EOF'
FROM mirror.gcr.io/debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
  autoconf automake cmake debhelper make && rm -rf /var/lib/apt/lists/*
EOF

# write_package <dir>
write_package() {
  mkdir -p "$1/debian"
  printf '%s\n' 'Source: fixture' \
    'Maintainer: Fixture <fixture@example.invalid>' \
    'Build-Depends: debhelper-compat (= 13)' '' \
    'Package: fixture' 'Architecture: any' 'Description: fixture' >"$1/debian/control"
  printf '%s\n' 'fixture (1) trixie; urgency=medium' '' '  * Fixture.' '' \
    ' -- Fixture <fixture@example.invalid>  Thu, 01 Jan 1970 00:00:00 +0000' \
    >"$1/debian/changelog"
}

# write_transmission <dir> <pass|fail|empty|skipped|disabled|notarget>
write_transmission() {
  write_package "$1"
  {
    printf '%s\n' 'cmake_minimum_required(VERSION 3.16)' \
      'project(fixture LANGUAGES NONE)'
    if [[ $2 != notarget ]]; then echo 'enable_testing()'; fi
    case $2 in
    pass | fail | skipped | disabled) echo 'add_test(NAME ok COMMAND /bin/true)' ;;
    esac
    case $2 in
    fail) echo 'add_test(NAME bad COMMAND /bin/false)' ;;
    skipped) echo 'set_tests_properties(ok PROPERTIES SKIP_RETURN_CODE 0)' ;;
    disabled) echo 'set_tests_properties(ok PROPERTIES DISABLED TRUE)' ;;
    esac
  } >"$1/CMakeLists.txt"
}

# write_test <file> <exit code>
write_test() {
  printf '#!/bin/sh\nexit %s\n' "$2" >"$1"
  chmod +x "$1"
}

# write_msmtp <dir> <pass|fail|empty|skipped|notarget>
write_msmtp() {
  local tests='ok.sh'
  write_package "$1"
  if [[ $2 == notarget ]]; then
    printf 'all:\n' >"$1/Makefile"
    return
  fi
  case $2 in
  pass) write_test "$1/ok.sh" 0 ;;
  skipped) write_test "$1/ok.sh" 77 ;;
  fail)
    tests='ok.sh bad.sh'
    write_test "$1/ok.sh" 0
    write_test "$1/bad.sh" 1
    ;;
  empty) tests='' ;;
  esac
  printf '%s\n' 'AC_INIT([fixture], [1])' 'AM_INIT_AUTOMAKE([foreign])' \
    'AC_CONFIG_FILES([Makefile])' 'AC_OUTPUT' >"$1/configure.ac"
  printf 'TESTS = %s\n' "$tests" >"$1/Makefile.am"
}

failed=()
# scenario <name> <transmission> <msmtp> <expected> <output regex>...
# expected: pass, refuse-<package> or runner (the runner status must survive)
scenario() {
  local name=$1 expected=$4 ctx="$tmp/$1" log="$tmp/$1.log" rc=0 ok=1 pattern
  mkdir -p "$ctx/files"
  write_transmission "$ctx/_shared/upstream/transmission" "$2"
  write_msmtp "$ctx/_shared/upstream/msmtp" "$3"
  printf '%s\n' '#!/usr/bin/env bash' 'set -euo pipefail' \
    'cd /build/transmission' 'dh_auto_configure' 'cd /build/msmtp' \
    'if [[ -f configure.ac ]]; then autoreconf -i && dh_auto_configure; fi' \
    >"$ctx/files/build.sh"
  chmod +x "$ctx/files/build.sh"
  shift 4
  tags+=("$name")
  echo "=== scenario $name: expected $expected"
  podman build --force-rm --layers=false --no-cache --from "$repo:tools" \
    --target test -f "$src/Dockerfile" -t "$repo:$name" "$ctx" >"$log" 2>&1 || rc=$?
  cat "$log"
  case $expected in
  pass) [[ $rc -eq 0 ]] || ok=0 ;;
  refuse-*)
    [[ $rc -ne 0 ]] &&
      grep -qxF "error: ${expected#refuse-}: no test passed" "$log" || ok=0
    ;;
  runner)
    [[ $rc -ne 0 ]] && grep -q '^dh_auto_test: error: ' "$log" || ok=0
    ;;
  esac
  for pattern; do
    grep -qE -- "$pattern" "$log" || ok=0
  done
  if [[ $ok -eq 1 ]]; then
    echo "=== scenario $name: ok, rc=$rc"
  else
    echo "=== scenario $name: FAILED, rc=$rc"
    failed+=("$name")
  fi
}

ctest_passed='^ *[0-9]/[0-9] +Test +#[0-9]: ok \.+ +Passed '
scenario both-pass pass pass pass "$ctest_passed" '^# PASS: +1$'
scenario transmission-notarget notarget pass refuse-transmission
scenario transmission-empty empty pass refuse-transmission '^No tests were found'
scenario transmission-skipped skipped pass refuse-transmission '\*\*\*Skipped '
scenario transmission-disabled disabled pass refuse-transmission \
  '\*\*\*Not Run \(Disabled\)'
scenario transmission-fail fail pass runner "$ctest_passed" \
  '^50% tests passed, 1 tests failed out of 2$'
scenario msmtp-notarget pass notarget refuse-msmtp "$ctest_passed"
scenario msmtp-empty pass empty refuse-msmtp "$ctest_passed" '^# TOTAL: +0$'
scenario msmtp-skipped pass skipped refuse-msmtp "$ctest_passed" '^# SKIP: +1$'
scenario msmtp-fail pass fail runner "$ctest_passed" '^# PASS: +1$' '^# FAIL: +1$'

if [[ ${#failed[@]} -ne 0 ]]; then
  echo "test stage: failed scenarios: ${failed[*]}"
  exit 1
fi
echo 'test stage: all scenarios passed'
