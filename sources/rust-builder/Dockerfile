# kics-scan disable=b03a748a-542d-44f4-bb86-9199ab4fd2d5,f45ea400-6bbe-4501-9fc7-1c3d75c32067,965a08d7-ef86-4f14-8792-4a3b2098937e,fd54f200-402c-4333-a5a4-36ef6709af2f
# cspell:ignore rustup tauri
# Rust toolchain image for the Linux AppImage and the Windows cross-build of Tauri apps.
FROM mirror.gcr.io/ubuntu:22.04
# LLVM goes after the system directories: LLVM 19 tools without a suffix live only there.
ENV CARGO_HOME=/usr/local/cargo \
  RUSTUP_HOME=/usr/local/rustup \
  CARGO_INCREMENTAL=0 \
  PATH=/usr/local/cargo/bin:${PATH}:/usr/lib/llvm-19/bin
RUN rm -f /etc/apt/sources.list.d/* && \
  printf 'deb http://azure.archive.ubuntu.com/ubuntu jammy main restricted universe \
  multiverse\ndeb http://azure.archive.ubuntu.com/ubuntu jammy-updates main restricted \
  universe multiverse\ndeb http://azure.archive.ubuntu.com/ubuntu jammy-security main \
  restricted universe multiverse\n' >/etc/apt/sources.list
COPY files /files
RUN --mount=type=bind,source=_shared/downloads,target=/mnt/downloads,ro \
  /files/install.sh
