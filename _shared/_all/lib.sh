#!/usr/bin/env bash
# cspell:ignore subshell
_validate_version_suffix() {
  local _suffix="$1"
  if [[ ! "${_suffix}" =~ ^[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*$ ]]; then
    echo "invalid VERSION_SUFFIX '${_suffix}': expected dot-separated ASCII" \
      'letters, digits, or hyphens' >&2
    return 66
  fi
  local -a _identifiers
  local _identifier
  IFS='.' read -r -a _identifiers <<<"${_suffix}"
  for _identifier in "${_identifiers[@]}"; do
    if [[ "${_identifier}" =~ ^[0-9]+$ && "${_identifier}" == 0* &&
      "${_identifier}" != '0' ]]; then
      echo "invalid VERSION_SUFFIX '${_suffix}': numeric identifier" \
        "'${_identifier}' has a leading zero" >&2
      return 66
    fi
  done
}
_set_dev_tag_args() {
  local -n _dev_tag_args="$1"
  _dev_tag_args=()
  if [[ -n "${DEV_TAG}" ]]; then
    _dev_tag_args=("${TARGET_REGISTRY}/${TAG}:${DEV_TAG}")
  fi
}
# shellcheck disable=SC2034
_set_image_version() {
  case "${PUBLISH_MODE:-}" in
  dev | skip) printf -v IMAGE_VER '%s' '999' ;;
  esac
}
# Resolve diff lines for the current event. Honors MANUAL_DIFF for local runs.
_diff_lines() {
  if [[ -n "${MANUAL_DIFF:-}" ]]; then
    /usr/bin/env printf '%s\n' "${MANUAL_DIFF}"
    return
  fi
  local _before _source _target
  local -a _range
  case "${GITHUB_EVENT_NAME:-${CI_PIPELINE_SOURCE:-}}" in
  push)
    _before="${GITHUB_EVENT_BEFORE:-${CI_COMMIT_BEFORE_SHA:-}}"
    # null SHA means first push to branch or force-push; fall back to HEAD^1
    if [[ -z "${_before}" ]] || [[ "${_before}" =~ ^0+$ ]]; then
      _before='HEAD^1'
    fi
    _range=("${_before}" "${GITHUB_SHA:-${CI_COMMIT_SHA:-HEAD}}")
    ;;
  pull_request)
    _range=("remotes/origin/${GITHUB_BASE_REF:-master}...HEAD")
    ;;
  merge_request_event)
    _target="remotes/origin/${CI_MERGE_REQUEST_TARGET_BRANCH_NAME:?is required}"
    _source="remotes/origin/${CI_MERGE_REQUEST_SOURCE_BRANCH_NAME:?is required}"
    # changes of the source branch since its merge base with the target branch
    _range=("${_target}...${_source}")
    ;;
  *)
    # local invocation: compare working tree to HEAD
    _range=('HEAD')
    ;;
  esac
  # a git failure must not look like an empty diff
  if ! /usr/bin/env git diff --name-only "${_range[@]}"; then
    echo "git diff --name-only ${_range[*]} failed" >&2
    return 66
  fi
}
# Fill IMAGES_DIRS with every directory under sources/ that has vars.sh.
_fill_all_images() {
  IMAGES_DIRS=()
  for _dir in sources/*/; do
    [[ -f "${_dir}vars.sh" ]] && IMAGES_DIRS+=("${_dir%/}")
  done
  return 0
}
# Fallback to every image only on the default branch; elsewhere build nothing.
_fill_fallback_images() {
  IMAGES_DIRS=()
  local _default="${DEFAULT_BRANCH:-${CI_DEFAULT_BRANCH:-master}}"
  local _ref="${GITHUB_REF:-refs/heads/${CI_COMMIT_BRANCH:-}}"
  if [[ "${_ref}" == "refs/heads/${_default}" ]]; then
    _fill_all_images
  else
    echo "fallback to all images is allowed only on [${_default}] branch, skipping"
  fi
}
# Source vars.sh without side effects and print the requested metadata.
# A missing or failing vars.sh returns 66 instead of printing defaults.
_probe_vars() {
  local _image="$1" _field="$2" _rc
  # errexit is reset inside command substitution: enable it in the subshell below
  # and keep it off here until the exit code is collected
  local -
  set +e
  (
    set -e
    # shellcheck disable=2034
    TAG="${_image#sources/}"
    # shellcheck disable=2034
    IMAGE_DIR="${_image}"
    # shellcheck disable=2034
    PUSHING=1
    # shellcheck disable=2034
    NPM_PACKAGE=''
    # shellcheck disable=2034
    APP_IMAGE=0
    # shellcheck disable=2034
    CONTAINER_IMAGE=1
    SHARED_ASSETS=()
    # shellcheck disable=SC1091,SC1090
    source "${_image}/vars.sh" >/dev/null
    case "${_field}" in
    package) /usr/bin/env printf '%s' "${NPM_PACKAGE}" ;;
    assets) /usr/bin/env printf '%s\n' "${SHARED_ASSETS[@]:-}" ;;
    metadata)
      /usr/bin/env printf '%s|%s|%s\n' "${NPM_PACKAGE}" "${APP_IMAGE}" \
        "${CONTAINER_IMAGE}"
      ;;
    esac
  )
  _rc=$?
  if [[ ${_rc} -ne 0 ]]; then
    echo "failed to read [${_image}/vars.sh]: exit code ${_rc}" >&2
    return 66
  fi
}
# Add every npm source to the associative array named by the first argument.
_pick_npm_sources() {
  local -n _picked="$1"
  local _dir _image _package
  for _dir in sources/*/; do
    [[ -f "${_dir}vars.sh" ]] || continue
    _image="${_dir%/}"
    _package="$(_probe_vars "${_image}" package)"
    [[ -n "${_package}" ]] && _picked["${_image}"]=1
  done
  return 0
}
DEV_TAG=''
if [[ -z "${PUBLISH_MODE:-}" && -z "${VERSION_SUFFIX:-}" ]]; then
  :
elif [[ -z "${PUBLISH_MODE:-}" || -z "${VERSION_SUFFIX:-}" ]]; then
  echo 'PUBLISH_MODE and VERSION_SUFFIX must both be set or both be empty:' \
    "PUBLISH_MODE='${PUBLISH_MODE:-}', VERSION_SUFFIX='${VERSION_SUFFIX:-}'" >&2
  (exit 66)
else
  _validate_version_suffix "${VERSION_SUFFIX}"
  case "${PUBLISH_MODE}" in
  dev | skip)
    DEV_TAG="dev.${VERSION_SUFFIX}"
    ;;
  release | schedule) ;;
  *)
    echo "invalid PUBLISH_MODE '${PUBLISH_MODE}': expected release, schedule," \
      'dev, or skip' >&2
    (exit 66)
    ;;
  esac
fi
