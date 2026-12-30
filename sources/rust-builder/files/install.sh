#!/usr/bin/env bash
set -ueo pipefail
# cspell:ignore rustup libayatana appindicator librsvg libwebkit libxdo libgtk libssl
# cspell:ignore libclang nsis xwin musl msvc keyrings dearmor gnupghome noninteractive
# cspell:ignore scons makensis makensisw SKIPSTUBS SKIPPLUGINS SKIPUTILS SKIPMISC SKIPDOC
# cspell:ignore tauri rustfmt clippy llvm p7zip
# Packages of the Linux AppImage and of the Windows cross-build with cargo-xwin,
# clang in clang-cl mode and NSIS, plus the pinned Rust toolchain with the Windows target.
export DEBIAN_FRONTEND=noninteractive
downloads='/mnt/downloads'
for download in llvm.asc rustup-init cargo-llvm-cov.tar.gz cargo-xwin.tar.gz \
  typos.tar.gz nsis-src.tar.bz2 nsis.zip; do
  path="${downloads}/${download}"
  if [[ ! -f "${path}" || ! -r "${path}" || ! -s "${path}" ]]; then
    echo "Missing or unreadable build download: ${path}" >&2
    exit 1
  fi
done
rust_version='1.99.1'
# The MSVC STL of the pinned CRT needs clang 19, jammy has 14.
llvm_version='19'
llvm_fingerprint='6084F3CF814B57C1CF12EFD515CF4D18AF4F7421'
# Tauri includes Win\RestartManager.nsh, which jammy NSIS 3.08 lacks; 3.13 is the version
# Tauri pins on Windows. Only makensis is built, stubs and plugins come from the zip.
nsis_version='3.13'
tmp="$(mktemp -d)"
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl gpg gpg-agent
# Only the pinned key may become trusted: the downloaded file can hold more keys.
export GNUPGHOME="${tmp}/gnupg"
install -d -m 0700 "${GNUPGHOME}"
gpg --batch --quiet --import "${downloads}/llvm.asc"
gpg --batch --export "${llvm_fingerprint}" >"${tmp}/llvm.gpg"
if [[ ! -s "${tmp}/llvm.gpg" ]]; then
  echo "apt.llvm.org key ${llvm_fingerprint} not found" >&2
  exit 1
fi
install -d -m 0755 /etc/apt/keyrings
install -m 0644 "${tmp}/llvm.gpg" /etc/apt/keyrings/llvm.gpg
unset GNUPGHOME
printf 'deb [signed-by=/etc/apt/keyrings/llvm.gpg] %s llvm-toolchain-jammy-%s main\n' \
  'https://apt.llvm.org/jammy/' "${llvm_version}" >/etc/apt/sources.list.d/llvm.list
apt-get update
apt-get install -y --no-install-recommends libayatana-appindicator3-dev \
  build-essential ca-certificates curl git unzip xz-utils file libgtk-3-dev \
  librsvg2-dev libssl-dev libwebkit2gtk-4.1-dev libxdo-dev pkg-config wget xdg-utils \
  7zip p7zip-full jq bzip2 scons zlib1g-dev "clang-${llvm_version}" \
  "libclang-${llvm_version}-dev" "lld-${llvm_version}" "llvm-${llvm_version}"
apt-get clean
install -m 0755 "${downloads}/rustup-init" "${tmp}/rustup-init"
"${tmp}/rustup-init" -y --no-modify-path --profile minimal \
  --default-toolchain "${rust_version}" --target x86_64-pc-windows-msvc \
  --component rustfmt --component clippy --component llvm-tools
tar -xzf "${downloads}/cargo-llvm-cov.tar.gz" -C "${CARGO_HOME:?}/bin" --no-same-owner \
  cargo-llvm-cov
tar -xzf "${downloads}/cargo-xwin.tar.gz" -C "${CARGO_HOME:?}/bin" \
  --no-same-owner cargo-xwin
tar -xzf "${downloads}/typos.tar.gz" -C /usr/local/bin --no-same-owner ./typos
unzip -q "${downloads}/nsis.zip" -d "${tmp}"
mv "${tmp}/nsis-${nsis_version}" /opt/nsis
rm -rf /opt/nsis/Bin /opt/nsis/Docs /opt/nsis/Examples /opt/nsis/makensis.exe \
  /opt/nsis/makensisw.exe /opt/nsis/NSIS.exe /opt/nsis/NSIS.chm
mkdir "${tmp}/src"
tar -xjf "${downloads}/nsis-src.tar.bz2" -C "${tmp}/src" --strip-components=1
# Without a constant data path makensis finds Stubs and Include next to its bin directory.
(cd "${tmp}/src" && scons -j"$(nproc)" VERSION="${nsis_version}" VER_MAJOR=3 \
  VER_MINOR="${nsis_version#3.}" SKIPSTUBS=all SKIPPLUGINS=all SKIPUTILS=all \
  SKIPMISC=all SKIPDOC=all NSIS_CONFIG_CONST_DATA_PATH=no PREFIX=/opt/nsis \
  install-compiler)
install -D -m 0755 /opt/nsis/makensis /opt/nsis/bin/makensis
rm /opt/nsis/makensis
ln -s /opt/nsis/bin/makensis /usr/local/bin/makensis
rm -rf "${tmp}" "${RUSTUP_HOME:?}/downloads" "${RUSTUP_HOME}/tmp" /var/lib/apt/lists/* \
  /usr/share/man /files
