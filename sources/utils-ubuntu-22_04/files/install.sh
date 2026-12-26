#!/usr/bin/env bash
# cspell:ignore arping bsdextrautils dmisu dnsutils gdisk groff grpcurl iftop iotop libcap
# cspell:ignore lshw lzop mongocli moreutils mysqltuner netcat nftables nmon overlayfs
# cspell:ignore pixz postgresqltuner psmisc reptyr rootok squashfuse unixodbc whois zstd
set -ueo pipefail

# generic packages
apt-get update
export DEBIAN_FRONTEND=noninteractive
apt-get install -y --no-install-recommends \
  bash apt-utils apt-file ca-certificates ethtool bash-completion tcpdump less xxd \
  vim tmux screen curl wget rsync xz-utils pixz nmap atop htop traceroute sudo \
  whois iotop netcat telnet bind9-utils bind9-host bind9-dnsutils gdisk p7zip \
  iftop nmon reptyr psmisc jq git bc lsof progress pv tree iproute2 net-tools \
  hostname dmidecode groff-base hdparm lshw iputils-ping iputils-arping locales \
  secure-delete moreutils less acl lz4 lzop lzma zstd unzip mtr patch ripgrep file \
  redis-tools mysqltuner mariadb-client postgresql-client nftables iptables \
  binutils bsdextrautils openssh-client fuse-overlayfs libcap2-bin squashfs-tools \
  squashfuse
apt-get upgrade -y
cat >/etc/locale.gen <<'EOF'
en_US.UTF-8 UTF-8
en_GB.UTF-8 UTF-8
EOF
locale-gen
pam_line='account sufficient pam_succeed_if.so uid = 0 use_uid quiet'
sed -i "/^auth[[:space:]]\+sufficient[[:space:]]\+pam_rootok\.so$/a ${pam_line}" \
  /etc/pam.d/su

# https://learn.microsoft.com/en-us/sql/linux/sql-server-linux-setup-tools
curl -sL https://packages.microsoft.com/keys/microsoft.asc |
  tee /etc/apt/trusted.gpg.d/microsoft.asc
curl -sL https://packages.microsoft.com/config/ubuntu/22.04/prod.list |
  tee /etc/apt/sources.list.d/mssql-release.list
apt-get update
export ACCEPT_EULA=Y
apt-get install -y --no-install-recommends mssql-tools18 unixodbc-dev

# https://www.mongodb.com/docs/mongocli/current/install/
curl -sL https://www.mongodb.org/static/pgp/server-6.0.asc |
  tee /etc/apt/trusted.gpg.d/mongo.asc
echo "deb [ arch=amd64,arm64 ] \
  https://repo.mongodb.org/apt/ubuntu jammy/mongodb-org/6.0 multiverse" |
  tee /etc/apt/sources.list.d/mongodb-org-6.0.list
apt-get update
apt-get install -y --no-install-recommends mongocli mongodb-mongosh mongodb-database-tools
apt-get clean

# direct download
mkdir -vp /usr/local/bin
curl -L --progress-bar -o /usr/local/bin/kubectl "https://dl.k8s.io/release/$(curl -L -s \
  https://dl.k8s.io/release/stable.txt)/bin/linux/amd64/kubectl"
curl -L https://github.com/mikefarah/yq/releases/latest/download/yq_linux_amd64 \
  -o /usr/local/bin/yq --progress-bar
curl -sL -o /usr/local/bin/postgresqltuner.pl \
  https://raw.githubusercontent.com/jfcoz/postgresqltuner/master/postgresqltuner.pl
cd /usr/local/bin
chmod -v 755 kubectl yq postgresqltuner.pl
curl -sL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash
curl -sL "https://github.com/fullstorydev/grpcurl/releases/download/v1.9.1/grpcurl\
_1.9.1_linux_amd64.deb" -o /files/grpcurl.deb && dpkg -i /files/grpcurl.deb

# image configuration
update-ca-certificates
rm -Rfv /root
mv -v /files/shared/profile-dmisu /root
# shellcheck disable=2016
echo 'PATH="${PATH}:/opt/mssql-tools18/bin"' >>~/.bashrc_local
find /root -type d -print0 | xargs chmod 755
find /root -type f -print0 | xargs chmod 644
mv -vf /files/shared/sudoers /etc/sudoers
chmod 400 /etc/sudoers

# cleanup
rm -Rf /usr/share/doc /usr/share/man /var/lib/apt/lists/* /root/.cache/pip /files
