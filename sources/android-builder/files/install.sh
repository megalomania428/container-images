#!/usr/bin/env bash
set -ueo pipefail
# cspell:ignore jbrsdk cmdline commandlinetools sdkmanager noninteractive
# cspell:ignore etree getroot findtext findall
# JetBrains Runtime of the Gradle daemon criteria of Neo Backup and the pinned Android SDK
# packages, installed by sdkmanager from a local copy of the verified archives.
export DEBIAN_FRONTEND=noninteractive
jbr_archive='jbrsdk-21.0.10-linux-x64-b1163.105.tar.gz'
jbr_sha256="87d\
145c5877b71236c34f075f923824a4bf9f24724c5a1ad68ade36e4a947a95" # DevSkim: ignore DS173237
# 22.0 is the last cmdline-tools with the Java sdkmanager, later ones fetch Android CLI.
cmdline_tools_archive='commandlinetools-linux-15859902_latest.zip'
cmdline_tools_sha256="4e4\
c464f145a7512b57d088ac6c278c03c9eea610886b35a5e0804e74eedf583" # DevSkim: ignore DS173237
platform_archive='platform-37.1_r01.zip'
platform_sha256="cad\
f0a541847820ea3d8ffc5c192562a18376cf9ba510bf9659c772f9a442184" # DevSkim: ignore DS173237
build_tools_archive='build-tools_r36_linux.zip'
build_tools_sha256="5d9\
ac77fb6ff43d9da518a337b4fcf8f9097113df531d99ccefe80ef7ce8250b" # DevSkim: ignore DS173237
# sdkmanager records the hash of the accepted license text, another text has another hash.
license_hash="243\
33f8a63b6825ea9c5514f83c2829b004d1fee" # DevSkim: ignore DS173237
packages=('cmdline-tools;22.0' 'platforms;android-37.1' 'build-tools;36.0.0')
repository="${ANDROID_SDK_REPOSITORY%/}/"
case "${repository}" in
http://?* | https://?*) ;; # DevSkim: ignore DS137138
*)
  echo "ANDROID_SDK_REPOSITORY must be an http or https URL," \
    "got: ${ANDROID_SDK_REPOSITORY}" >&2
  exit 1
  ;;
esac
tmp="$(mktemp -d)"
download() {
  curl -fsSL --retry 5 --retry-all-errors -o "$2" "$1"
}
download_verified() {
  download "$1" "$2"
  echo "$3  $2" | sha256sum -c -
}
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl openssl python3 unzip
download_verified "https://cache-redirector.jetbrains.com/intellij-jbr/${jbr_archive}" \
  "${tmp}/${jbr_archive}" "${jbr_sha256}"
mkdir -p "${JAVA_HOME}"
tar -xzf "${tmp}/${jbr_archive}" -C "${JAVA_HOME}" --strip-components=1
# The manifest of the repository gives sdkmanager the package metadata and the license
# text, it is not pinned: the archives next to it and the accepted license are checked.
local_repository="${tmp}/repository"
mkdir -p "${local_repository}"
download "${repository}repository2-3.xml" "${local_repository}/repository2-3.xml"
download_verified "${repository}${cmdline_tools_archive}" \
  "${local_repository}/${cmdline_tools_archive}" "${cmdline_tools_sha256}"
download_verified "${repository}${platform_archive}" \
  "${local_repository}/${platform_archive}" "${platform_sha256}"
download_verified "${repository}${build_tools_archive}" \
  "${local_repository}/${build_tools_archive}" "${build_tools_sha256}"
# sdkmanager downloads an archive by its URL in the manifest, and an absolute URL bypasses
# the verified copy: every Linux archive of the packages must name the verified file.
python3 - "${local_repository}/repository2-3.xml" "${cmdline_tools_archive}" \
  "${platform_archive}" "${build_tools_archive}" <<'EOF_PY'
import sys
import xml.etree.ElementTree as ET

manifest, *archives = sys.argv[1:]
expected = dict(zip(
    ['cmdline-tools;22.0', 'platforms;android-37.1', 'build-tools;36.0.0'], archives))
found = set()
for package in ET.parse(manifest).getroot().iter('remotePackage'):
    path = package.get('path')
    if path not in expected:
        continue
    for dependency in package.iter('dependency'):
        if dependency.get('path') not in expected:
            sys.exit(f'{path}: the manifest adds the dependency {dependency.get("path")}')
    for archive in package.iter('archive'):
        if archive.findtext('host-os', 'linux') != 'linux':
            continue
        urls = [url.text for url in archive.findall('complete/url')]
        if not urls or any(url != expected[path] for url in urls):
            sys.exit(f'{path}: the manifest names {urls}, not {expected[path]}')
        found.add(path)
missing = sorted(set(expected) - found)
if missing:
    sys.exit(f'the manifest has no Linux archive of {", ".join(missing)}')
EOF_PY
unzip -q "${local_repository}/${cmdline_tools_archive}" -d "${tmp}/bootstrap"
{ yes || true; } | SDK_TEST_BASE_URL="file://${local_repository}/" \
  "${tmp}/bootstrap/cmdline-tools/bin/sdkmanager" --sdk_root="${ANDROID_HOME}" \
  --install "${packages[@]}"
printf '\n%s' "${license_hash}" | cmp - "${ANDROID_HOME}/licenses/android-sdk-license"
# Whatever else the manifest makes sdkmanager install fails the build.
installed="$(cd "${ANDROID_HOME}" && find . -name package.xml -printf '%h\n' | sort)"
pinned="$(printf './%s\n' build-tools/36.0.0 cmdline-tools/22.0 platforms/android-37.1)"
if [[ "${installed}" != "${pinned}" ]]; then
  echo "sdkmanager installed other packages: ${installed//$'\n'/ }" >&2
  exit 1
fi
# AGP writes the list of installed packages at the first build; written here, it keeps
# the SDK tree of the image unchanged by builds.
"${ANDROID_HOME}/cmdline-tools/22.0/bin/sdkmanager" --list_installed >/dev/null
install -D -m 0644 /files/google-maven-mirror.gradle "${GOOGLE_MAVEN_MIRROR_INIT_SCRIPT}"
install -d /root/.gradle/init.d
ln -s "${GOOGLE_MAVEN_MIRROR_INIT_SCRIPT}" /root/.gradle/init.d/google-maven-mirror.gradle
install -m 0644 /files/gradle.properties /root/.gradle/gradle.properties
apt-get clean
rm -rf "${tmp}" "${ANDROID_HOME}/.temp" /root/.android /var/lib/apt/lists/* \
  /usr/share/man /files
