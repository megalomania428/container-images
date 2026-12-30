#!/usr/bin/env bash
# cspell:ignore debootstrap dosfstools fdisk fsprogs gdisk pixz repart xfsprogs zstd
set -ueo pipefail
mkosi_checkout='/mnt/mkosi'
if [[ ! -d "${mkosi_checkout}/.git" || ! -x "${mkosi_checkout}/bin/mkosi" ]]; then
  echo "Missing or incomplete mkosi checkout: ${mkosi_checkout}" >&2
  exit 1
fi
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends \
  git ca-certificates python3 debootstrap systemd-container xfsprogs e2fsprogs \
  dosfstools btrfs-progs squashfs-tools debian-archive-keyring ubuntu-keyring fdisk \
  util-linux udev kmod zstd xz-utils cpio curl grub-pc-bin grub-common python3-pefile \
  qemu-utils gdisk qemu-system-x86 expect systemd-repart pixz
install -d /opt/mkosi
cp -a --no-preserve=ownership "${mkosi_checkout}/." /opt/mkosi
ln -s /opt/mkosi/bin/mkosi /usr/local/bin/mkosi
apt-get clean
rm -Rf /usr/share/doc /usr/share/man /var/lib/apt/lists/* /files
