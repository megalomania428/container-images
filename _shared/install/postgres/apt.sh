#!/usr/bin/env bash
# cspell:ignore createcluster patchelf
#
# Installs PostgreSQL from distribution packages and the tools of build-appimage.sh.
set -ueo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -y --no-install-recommends postgresql-common
# the cluster layer of postgresql-common is not used, so no default cluster is made
conf='/etc/postgresql-common/createcluster.conf'
sed -ri 's/^#?[[:space:]]*(create_main_cluster)[[:space:]]*=.*$/\1 = false/' "${conf}"
grep -qx 'create_main_cluster = false' "${conf}"
apt-get install -y --no-install-recommends \
  "postgresql-${PG_MAJOR}" "postgresql-client-${PG_MAJOR}" \
  ca-certificates curl file fuse3 patchelf shellcheck
rm -rf /var/lib/apt/lists/* /files
