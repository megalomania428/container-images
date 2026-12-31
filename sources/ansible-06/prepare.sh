#!/usr/bin/env bash
set -euo pipefail
patch="sources/${GANTRY_SOURCE}/_shared/files/async-check.patch"
tmp=$(mktemp "${patch}.XXXXXX")
trap 'rm -f -- "${tmp}"' EXIT
awk '/^--- .+site-packages\/ansible\/plugins\/action\/__init__/ { exit } { print }' \
  "${patch}" | sed -rz \
  's/\x0d\x0a/\x0a/g; s/\x0d/\x0a/g; s/[ \t]+\x0a/\x0a/g; s/\x0a*$/\x0a/g' >"${tmp}"
chmod --reference="${patch}" "${tmp}"
mv -f -- "${tmp}" "${patch}"
