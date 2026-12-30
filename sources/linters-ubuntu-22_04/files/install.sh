#!/usr/bin/env bash
# cspell:ignore promtool
set -ueo pipefail
downloads='/mnt/downloads'
for download in hashicorp.asc prettier.tar.xz prometheus.tar.gz; do
  path="${downloads}/${download}"
  if [[ ! -f "${path}" || ! -r "${path}" || ! -s "${path}" ]]; then
    echo "Missing or unreadable build download: ${path}" >&2
    exit 1
  fi
done
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends bash apt-utils shellcheck nodejs shfmt ruby \
  nodejs curl gnupg xz-utils rsync vim less
apt-get upgrade -y

# https://developer.hashicorp.com/terraform/tutorials/aws-get-started/install-cli
gpg --dearmor <"${downloads}/hashicorp.asc" \
  >/usr/share/keyrings/hashicorp-archive-keyring.gpg
echo "deb [signed-by=/usr/share/keyrings/hashicorp-archive-keyring.gpg] \
  https://apt.releases.hashicorp.com jammy main" \
  >/etc/apt/sources.list.d/hashicorp.list
apt-get update
apt-get install -y --no-install-recommends terraform

gem install mdl
mkdir -vp /usr/local/node
tar xf "${downloads}/prettier.tar.xz" -C /usr/local/node
ln -sf /usr/local/node/prettier/bin-prettier.js /usr/local/bin/prettier
prom_ver='2.54.1.linux-amd64'
tar xf "${downloads}/prometheus.tar.gz" -C /files
mv -vf "/files/prometheus-${prom_ver}/promtool" /usr/local/bin/promtool
chmod -v 755 /usr/local/bin/promtool

# cleanup
apt-get clean
rm -Rf /usr/share/doc /usr/share/man /var/lib/apt/lists/* /root/.cache/pip /files
