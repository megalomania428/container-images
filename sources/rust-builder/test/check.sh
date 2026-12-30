#!/usr/bin/env bash
set -ueo pipefail
# cspell:ignore rustc rustup xwin msvc makensis ayatana appindicator librsvg nsis libsoup
# cspell:ignore tauri nsdialogs nsisdl rstrtmgr propkey wordfunc strfunc filefunc
# cspell:ignore gnupghome linuxdeploy libwebkit rustfmt clippy profdata sysroot rustlib
# cspell:ignore p7zip
# The recipe feeds this script to Bash in the container for an offline smoke test.
rustc --version | grep '^rustc 1\.99\.1 '
rustup target list --installed | grep -x 'x86_64-pc-windows-msvc'
cargo fmt --version
cargo clippy --version
llvm_bin="$(rustc --print sysroot)/lib/rustlib/x86_64-unknown-linux-gnu/bin"
[[ -x "${llvm_bin}/llvm-profdata" && -x "${llvm_bin}/llvm-cov" ]]
cargo llvm-cov --version | grep '0\.9\.4'
cargo xwin --version
clang --version | grep 'clang version 19\.'
lld-link --version | grep 'LLD 19\.'
llvm-config --version | grep '^19\.'
7z | grep 'p7zip Version'
7zz | grep '^7-Zip (z) '
jq --version
typos --version | grep -x 'typos-cli 1\.53\.0'
pkg-config --exists --print-errors webkit2gtk-4.1 libsoup-3.0 gtk+-3.0 \
  ayatana-appindicator3-0.1 librsvg-2.0 openssl
work="$(mktemp -d)"
cargo new --quiet --vcs none --name smoke "${work}/smoke"
cargo build --quiet --offline --manifest-path "${work}/smoke/Cargo.toml"
"${work}/smoke/target/debug/smoke" | grep -x 'Hello, world!'
printf '\n#[test]\nfn smoke_test() {}\n' >>"${work}/smoke/src/main.rs"
cargo llvm-cov --offline --manifest-path "${work}/smoke/Cargo.toml"
makensis -VERSION | grep -x 'v3\.13'
# The directives, includes and plugins of the Tauri installer template.
cat >"${work}/smoke.nsi" <<NSI
Unicode true
ManifestDPIAware true
ManifestDPIAwareness PerMonitorV2
!include "MUI2.nsh"
!include "FileFunc.nsh"
!include "x64.nsh"
!include "WordFunc.nsh"
!include "StrFunc.nsh"
!include "Win\COM.nsh"
!include "Win\Propkey.nsh"
!include "Win\RestartManager.nsh"
OutFile "${work}/smoke.exe"
Section
  System::Call 'RSTRTMGR::RmShutdown(i 0, i \${RmForceShutdown}, p 0) i .r0'
  nsDialogs::Create 1018
  NSISdl::download 'https://example.com' "\$TEMP\x"
SectionEnd
NSI
makensis -V2 "${work}/smoke.nsi"
[[ -s "${work}/smoke.exe" ]]
# APT must trust exactly the pinned LLVM key and nothing else from the downloaded file.
export GNUPGHOME="${work}/gnupg"
install -d -m 0700 "${GNUPGHOME}"
keys="$(gpg --batch --show-keys --with-colons /etc/apt/keyrings/llvm.gpg)"
[[ "$(grep -c '^pub:' <<<"${keys}")" -eq 1 ]]
pinned='6084F3CF814B57C1CF12EFD515CF4D18AF4F7421'
[[ "$(awk -F: '$1 == "fpr" { print $10; exit }' <<<"${keys}")" == "${pinned}" ]]
unset GNUPGHOME
# linuxdeploy bundles these copyright files into the AppImage.
for package in libwebkit2gtk-4.1-0 libgtk-3-0; do
  [[ -s "/usr/share/doc/${package}/copyright" ]]
done
rm -rf "${work}"
