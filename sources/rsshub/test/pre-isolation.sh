#!/usr/bin/env bash
# cspell:ignore corepack trixie pyvenv PYTHONPYCACHEPREFIX
# Behavior of the pre steps of ai-review and rsshub: they are read from the recipes and
# run as gantry runs them, with the project mounted read-write at its own path, and must
# leave it untouched. Command doubles replace the package managers and test runners and
# write where the real tools do under the same variables.
set -euo pipefail
sources=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/var/tmp}/pre-isolation.XXXXXX")
prefix=${tmp##*/}
prefix=${prefix//./-}
containers=()
cleanup() {
  local name
  for name in "${containers[@]}"; do
    podman rm --force --ignore --time 0 -- "$name" >/dev/null
  done
  rm -rf -- "$tmp"
}
trap cleanup EXIT

# The double records every call with its directory and checks what the call needs there.
mkdir "$tmp/doubles"
cat >"$tmp/doubles/double" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
tool=${0##*/}
bin=${0%/*}
self=$(readlink -f -- "$0")
state=none
if [[ -f package.json || -f pyproject.toml ]]; then state=manifests; fi
if [[ -f source.txt ]]; then state=sources; fi
line="$tool $* | $PWD | $state"
temp=${TMPDIR:-/tmp}
cache=${XDG_CACHE_HOME:-$HOME/.cache}
system=/usr/local/lib/python3
# keep <dir>: a new entry where the real tool keeps its files
keep() {
  mkdir -p "$1"
  mktemp "$1/$tool-XXXXXX" >/dev/null
}
case "$tool" in
pip | python) keep "${PYTHONPYCACHEPREFIX:-$system/__pycache__}" ;;
npm) keep "${npm_config_cache:-$HOME/.npm}/_logs" ;;
pnpm)
  keep "${COREPACK_HOME:-$cache/node/corepack}"
  keep "$cache/pnpm"
  keep "${XDG_STATE_HOME:-$HOME/.local/state}/pnpm"
  keep "$temp/node-compile-cache"
  # pnpm keeps its store locks here whatever TMPDIR says.
  runtime=/tmp
  if [[ ${XDG_RUNTIME_DIR:-} == /* && -d $XDG_RUNTIME_DIR ]]; then
    runtime=$XDG_RUNTIME_DIR
  fi
  keep "$runtime/pnpm-store-operation-locks-$UID"
  ;;
esac
case "$tool $*" in
'python -m venv '*)
  mkdir -p "$3/bin"
  touch "$3/pyvenv.cfg"
  ln -s "$self" "$3/bin/python"
  ln -s "$self" "$3/bin/pip"
  keep "$temp"
  ;;
'pip install '*)
  site=$system/site-packages
  if [[ -f $bin/../pyvenv.cfg ]]; then site=$bin/../lib/site-packages; fi
  keep "$site"
  keep "$temp/pip-ephem-wheel-cache"
  mkdir -p build installed
  ;;
'python -m pytest '*)
  [[ -d installed && -f $AI_REVIEW_CONFIG_FILE_YAML ]]
  keep "$temp/pytest-of-root"
  mkdir .pytest_cache
  ;;
'pnpm install '*)
  line+=" skip_browser=${PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD:-}"
  data=${XDG_DATA_HOME:-$HOME/.local/share}/pnpm
  keep "${pnpm_config_store_dir:-${PNPM_HOME:-$data}/store}/v11"
  mkdir node_modules
  ;;
'pnpm rb') [[ -d node_modules ]] ;;
'pnpm build:routes' | 'pnpm test')
  line+=" build_test=${RSSHUB_BUILD_TEST:-}"
  [[ -d node_modules ]]
  keep "${npm_config_cache:-$HOME/.npm}/_logs"
  echo "$tool" >>results.txt
  ;;
'npm install '*)
  prefix=${npm_config_prefix:-/usr/local}
  mkdir -p "$prefix/bin" "$prefix/lib/node_modules/corepack"
  ln -sf "$self" "$prefix/bin/corepack"
  ;;
'corepack enable '*)
  shims=$bin
  if [[ $2 == --install-directory ]]; then shims=$3; fi
  ln -sf "$self" "$shims/pnpm"
  ;;
*) exit 64 ;;
esac
printf '%s\n' "$line" >>"$CALLS"
if [[ "$tool $*" == "${FAIL:-}"* && -n ${FAIL:-} ]]; then exit 3; fi
EOF
chmod +x "$tmp/doubles/double"
# corepack and pnpm appear only when the steps install them.
for tool in pip python npm; do ln -s double "$tmp/doubles/$tool"; done

# write_project <dir> <source>: a checkout with the files a step could overwrite
write_project() {
  local upstream="$1/sources/$2/_shared/upstream"
  mkdir -p "$upstream/.git" "$upstream/patches" "$upstream/ai_review/tests/configs" \
    "$1/.git" "$1/patches"
  echo 'project' >"$1/control.txt"
  echo 'project' >"$1/README.md"
  echo 'project' >"$1/.git/index"
  echo 'project' >"$1/package.json"
  echo 'upstream' >"$upstream/README.md"
  echo 'upstream' >"$upstream/.git/index"
  echo 'upstream' >"$upstream/source.txt"
  echo 'upstream' >"$upstream/ai_review/tests/configs/config-test.yaml"
  touch "$upstream/package.json" "$upstream/pyproject.toml" "$upstream/tsconfig.json" \
    "$upstream/pnpm-workspace.yaml" "$upstream/pnpm-lock.yaml"
}

# snapshot <dir>: content and metadata of every entry
snapshot() {
  (
    cd -- "$1"
    find . -printf '%p %y %m %U %s %T@ %C@ %l\n' | LC_ALL=C sort
    find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum
  )
}

failed=()
# fail <message>
fail() {
  echo "FAILED $scenario: $1"
  failed+=("$scenario: $1")
}

# run_steps <source> <mount point of the project> <workdir> <failing command>
run_steps() {
  local recipe="$sources/$1/build.yaml" image version script count i name args
  image=$(yq -r '.tests.pre.image' "$recipe")
  version=$(yq -r '.params.PYTHON_VERSION // ""' "$recipe")
  image=${image//\$\{PYTHON_VERSION\}/$version}
  count=$(yq -r '.tests.pre.steps | length' "$recipe")
  [[ $count -gt 0 ]]
  # The fixed paths stay outside the mount points of the project, /tmp among them.
  args=(--network none -v "$proj:$2" -v "$out:/pre-test/out" -w "$3"
    -v "$tmp/doubles:/pre-test/doubles"
    -e "GANTRY_UPSTREAM_DIR=$2/sources/$1/_shared/upstream"
    -e 'PATH=/pre-test/doubles:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin'
    -e 'CALLS=/pre-test/out/calls' -e "FAIL=$4" --entrypoint bash -- "$image"
    -euo pipefail -c)
  # What podman itself adds to a container with these mounts.
  name="$prefix-$scenario-base"
  containers+=("$name")
  podman run --name "$name" "${args[@]}" true
  podman diff "$name" >"$out/base"
  : >"$out/diff"
  rc=0
  for ((i = 0; i < count; i++)); do
    script=$(i=$i yq -r '.tests.pre.steps[env(i)]' "$recipe")
    name="$prefix-$scenario-$i"
    containers+=("$name")
    podman run --name "$name" "${args[@]}" "$script" >>"$out/output" 2>&1 || rc=$?
    # A step must not leave anything at the fixed paths of its container either.
    podman diff "$name" >>"$out/diff"
    [[ $rc -eq 0 ]] || break
  done
}

# outside <private directory>: changes of the container filesystem that are not in it
outside() {
  grep -vxF -f "$out/base" "$out/diff" | grep -vE "^A $1(/|\$)" || true
}

# expected_calls <source> <directory>
expected_calls() {
  local d=$2 r=${2%/*}
  case $1 in
  ai-review)
    echo "python -m venv $r/venv | $d | sources"
    echo "pip install --no-cache-dir ${d}[test] | $d | sources"
    echo "python -m pytest --tb=short | $d | sources"
    ;;
  rsshub)
    echo "npm install -g corepack@latest | $d | none"
    echo "corepack enable --install-directory $r/bin pnpm | $d | none"
    echo "pnpm install --frozen-lockfile | $d | manifests skip_browser=true"
    echo "pnpm rb | $d | manifests"
    echo "pnpm build:routes | $d | sources build_test=1"
    echo "pnpm test | $d | sources build_test=1"
    ;;
  esac
}

# scenario_run <source> <host|app|home|tmp|root> <failing command>
# host: the project at its own path; app, home, tmp: the project at /app, /root, /tmp;
# root: the workdir is /
scenario_run() {
  local source=$1 layout=$2 failing=$3 mount workdir dir calls private extra
  scenario="$source-$layout${failing:+-fail-${failing// /-}}"
  proj="$tmp/$scenario/project"
  out="$tmp/$scenario/out"
  mkdir -p "$out"
  write_project "$proj" "$source"
  mount=$proj
  case $layout in
  app) mount=/app ;;
  home) mount=/root ;;
  tmp) mount=/tmp ;;
  esac
  workdir=$mount
  if [[ $layout == root ]]; then workdir=/; fi
  : >"$out/calls"
  snapshot "$proj" >"$out/before"
  echo "=== scenario $scenario"
  run_steps "$source" "$mount" "$workdir" "$failing"
  cat "$out/output" "$out/calls"
  snapshot "$proj" >"$out/after"
  diff "$out/before" "$out/after" || fail 'the project tree changed'
  if [[ $layout == root ]]; then
    [[ $rc -ne 0 ]] || fail 'the step did not refuse the root'
    grep -qx 'the project is mounted at /, no private directory' "$out/output" ||
      fail 'no refusal message'
    [[ ! -s $out/calls ]] || fail 'commands ran after the root check'
    if grep -E '^A /app' "$out/diff"; then fail 'a directory was made'; fi
    return
  fi
  # The directory of the last call is the private one; every call must agree with it.
  calls=$(tail -n 1 "$out/calls")
  dir=${calls#*| }
  dir=${dir%% |*}
  private=${dir%/*}
  extra=$(outside "$private")
  [[ -z $extra ]] || fail "changes outside '$private':"$'\n'"$extra"
  if [[ -n $failing ]]; then
    [[ $rc -eq 3 ]] || fail "rc=$rc instead of the status of the failing command"
    grep -q "^$failing" <<<"$calls" || fail 'the failing command was not the last one'
    return
  fi
  [[ $rc -eq 0 ]] || fail "rc=$rc"
  [[ $dir =~ ^/[^/]+/[^/]+$ && $private != "$mount" ]] ||
    fail "the commands ran in '$dir', not in a private directory under /"
  diff <(expected_calls "$source" "$dir") "$out/calls" || fail 'unexpected calls'
  grep -qx "A $private" "$out/diff" ||
    fail "'$private' is not new in the container filesystem"
}

for source in ai-review rsshub; do
  scenario_run "$source" host ''
  scenario_run "$source" app ''
  scenario_run "$source" root ''
done
scenario_run rsshub home ''
scenario_run rsshub tmp ''
scenario_run ai-review tmp ''
scenario_run ai-review app 'pip install'
scenario_run ai-review app 'python -m pytest'
scenario_run rsshub app 'pnpm install'
scenario_run rsshub app 'pnpm test'

if [[ ${#failed[@]} -ne 0 ]]; then
  printf 'pre isolation failed: %s\n' "${failed[@]}"
  exit 1
fi
echo 'pre isolation: all scenarios passed'
