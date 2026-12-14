#!/usr/bin/env bash
set -ueo pipefail
# cspell:ignore rustup libayatana appindicator librsvg libwebkit libxdo libgtk libssl
# cspell:ignore libclang nsis xwin musl msvc keyrings dearmor gnupghome noninteractive
# cspell:ignore scons makensis makensisw SKIPSTUBS SKIPPLUGINS SKIPUTILS SKIPMISC SKIPDOC
# cspell:ignore tauri rustfmt clippy llvm taiki p7zip
# Packages of the Linux AppImage and of the Windows cross-build with cargo-xwin,
# clang in clang-cl mode and NSIS, plus the pinned Rust toolchain with the Windows target.
export DEBIAN_FRONTEND=noninteractive
rustup_version='1.29.3'
rustup_sha256="b1c\
8cb14e30889e7e2999e6b69e62d9e9b9ffc0f4df8180564d306d9680e6c55" # DevSkim: ignore DS173237
rust_version='1.99.1'
llvm_cov_version='0.9.4'
llvm_cov_sha256="d01\
fe75620737e7319bedcee93cd3a44d312ed0c0702cff6d4ea3e1a1f98b482" # DevSkim: ignore DS173237
xwin_version='0.23.1'
xwin_sha256="c49\
2c6dfb7e5ac0eee586b796e0fc950ba13077e7f0bbb046f445d71790d5360" # DevSkim: ignore DS173237
typos_version='1.53.0'
typos_sha256="e9f\
7ad767336661a22b4977e929bdb8fef3d3d1ddb630e0cace651058e762681" # DevSkim: ignore DS173237
# The MSVC STL of the pinned CRT needs clang 19, jammy has 14.
llvm_version='19'
llvm_fingerprint='6084F3CF814B57C1CF12EFD515CF4D18AF4F7421'
# Tauri includes Win\RestartManager.nsh, which jammy NSIS 3.08 lacks; 3.13 is the version
# Tauri pins on Windows. Only makensis is built, stubs and plugins come from the zip.
nsis_version='3.13'
nsis_src_sha256="a8f\
fe024602d46b6d766f9e1ce30c324ad2a24daeacd3efc2642d436a0c157ac" # DevSkim: ignore DS173237
nsis_zip_sha256="ba6\
3dffc4410ee89193e1cb5a41989991bd77c61068da17e3156d136b7b0b3d8" # DevSkim: ignore DS173237
tmp="$(mktemp -d)"
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl gpg gpg-agent
curl -fsSLo "${tmp}/llvm.asc" 'https://apt.llvm.org/llvm-snapshot.gpg.key'
# Only the pinned key may become trusted: the downloaded file can hold more keys.
export GNUPGHOME="${tmp}/gnupg"
install -d -m 0700 "${GNUPGHOME}"
gpg --batch --quiet --import "${tmp}/llvm.asc"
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
rustup_url="https://static.rust-lang.org/rustup/archive/${rustup_version}"
curl -fsSLo "${tmp}/rustup-init" "${rustup_url}/x86_64-unknown-linux-gnu/rustup-init"
echo "${rustup_sha256}  ${tmp}/rustup-init" | sha256sum -c -
chmod 755 "${tmp}/rustup-init"
"${tmp}/rustup-init" -y --no-modify-path --profile minimal \
  --default-toolchain "${rust_version}" --target x86_64-pc-windows-msvc \
  --component rustfmt --component clippy --component llvm-tools
llvm_cov_url='https://github.com/taiki-e/cargo-llvm-cov/releases/download'
llvm_cov_url+="/v${llvm_cov_version}"
llvm_cov_asset='cargo-llvm-cov-x86_64-unknown-linux-gnu.tar.gz'
curl -fsSLo "${tmp}/${llvm_cov_asset}" "${llvm_cov_url}/${llvm_cov_asset}"
echo "${llvm_cov_sha256}  ${tmp}/${llvm_cov_asset}" | sha256sum -c -
tar -xzf "${tmp}/${llvm_cov_asset}" -C "${CARGO_HOME:?}/bin" --no-same-owner \
  cargo-llvm-cov
xwin_url="https://github.com/rust-cross/cargo-xwin/releases/download/v${xwin_version}"
xwin_asset="cargo-xwin-v${xwin_version}.x86_64-unknown-linux-musl.tar.gz"
curl -fsSLo "${tmp}/${xwin_asset}" "${xwin_url}/${xwin_asset}"
echo "${xwin_sha256}  ${tmp}/${xwin_asset}" | sha256sum -c -
tar -xzf "${tmp}/${xwin_asset}" -C "${CARGO_HOME:?}/bin" --no-same-owner cargo-xwin
typos_url="https://github.com/crate-ci/typos/releases/download/v${typos_version}"
typos_asset="typos-v${typos_version}-x86_64-unknown-linux-musl.tar.gz"
curl -fsSLo "${tmp}/${typos_asset}" "${typos_url}/${typos_asset}"
echo "${typos_sha256}  ${tmp}/${typos_asset}" | sha256sum -c -
tar -xzf "${tmp}/${typos_asset}" -C /usr/local/bin --no-same-owner ./typos
nsis_url="https://downloads.sourceforge.net/project/nsis/NSIS%203/${nsis_version}"
curl -fsSLo "${tmp}/nsis-src.tar.bz2" "${nsis_url}/nsis-${nsis_version}-src.tar.bz2"
echo "${nsis_src_sha256}  ${tmp}/nsis-src.tar.bz2" | sha256sum -c -
curl -fsSLo "${tmp}/nsis.zip" "${nsis_url}/nsis-${nsis_version}.zip"
echo "${nsis_zip_sha256}  ${tmp}/nsis.zip" | sha256sum -c -
unzip -q "${tmp}/nsis.zip" -d "${tmp}"
mv "${tmp}/nsis-${nsis_version}" /opt/nsis
rm -rf /opt/nsis/Bin /opt/nsis/Docs /opt/nsis/Examples /opt/nsis/makensis.exe \
  /opt/nsis/makensisw.exe /opt/nsis/NSIS.exe /opt/nsis/NSIS.chm
mkdir "${tmp}/src"
tar -xjf "${tmp}/nsis-src.tar.bz2" -C "${tmp}/src" --strip-components=1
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
