#!/usr/bin/env bash
set -ueo pipefail
# cspell:ignore jbrsdk cmdline sdkmanager apksigner zipalign aapt keyout pkcs topk nocrypt
# cspell:ignore outform xmlns javac newkey
# The recipe feeds this script to Bash in the container for an offline smoke test.
expect() {
  if [[ "$2" != "$3" ]]; then
    printf '%s:\n%s\nexpected:\n%s\n' "$1" "$2" "$3" >&2
    return 1
  fi
}
# JetBrains Runtime of the Gradle daemon criteria, detected by Gradle in /usr/lib/jvm.
expect 'JAVA_HOME' "${JAVA_HOME}" '/usr/lib/jvm/jbrsdk-21'
grep -x 'IMPLEMENTOR="JetBrains s.r.o."' "${JAVA_HOME}/release"
grep -x 'JAVA_RUNTIME_VERSION="21.0.10+7-b1163.105"' "${JAVA_HOME}/release"
java -version 2>&1 | grep -F '(build 21.0.10+7-b1163.105'
expect 'javac' "$(javac -version 2>&1)" 'javac 21.0.10'
test -x "${JAVA_HOME}/bin/jar"
# Exactly the pinned SDK packages.
expect 'ANDROID_HOME' "${ANDROID_HOME}" '/opt/android-sdk'
expect 'ANDROID_SDK_ROOT' "${ANDROID_SDK_ROOT}" "${ANDROID_HOME}"
expect 'package.xml' \
  "$(cd "${ANDROID_HOME}" && find . -name package.xml -printf '%h\n' | sort)" \
  "$(printf '%s\n' ./build-tools/36.0.0 ./cmdline-tools/22.0 ./platforms/android-37.1)"
expect 'sdkmanager' "$(command -v sdkmanager)" \
  "${ANDROID_HOME}/cmdline-tools/22.0/bin/sdkmanager"
expect 'installed packages' \
  "$(sdkmanager --list_installed </dev/null 2>/dev/null | awk -F '|' 'NF == 4 {
    gsub(/ /, "")
    if ($1 != "Path" && $1 !~ /^-+$/) print $1 "|" $2
  }')" \
  "$(printf '%s\n' 'build-tools;36.0.0|36.0.0' 'cmdline-tools;22.0|22.0' \
    'platforms;android-37.1|1')"
build_tools="${ANDROID_HOME}/build-tools/36.0.0"
for tool in zipalign apksigner aapt2; do
  expect "${tool}" "$(command -v "${tool}")" "${build_tools}/${tool}"
done
expect 'apksigner version' "$(apksigner --version)" '0.9'
aapt2 version 2>&1 | grep -F 'Android Asset Packaging Tool (aapt) 2.20-13193326'
for tool in openssl python3 base64 unzip find sort; do
  command -v "${tool}"
done
# Google Maven mirror init script and empty Gradle caches.
test -f "${GOOGLE_MAVEN_MIRROR_INIT_SCRIPT}"
expect 'init.d' "$(ls -A /root/.gradle/init.d)" 'google-maven-mirror.gradle'
expect 'init.d script' \
  "$(readlink -f /root/.gradle/init.d/google-maven-mirror.gradle)" \
  "${GOOGLE_MAVEN_MIRROR_INIT_SCRIPT}"
expect 'Gradle user home' "$(ls -A /root/.gradle)" \
  "$(printf '%s\n' gradle.properties init.d)"
expect 'gradle.properties' "$(grep -v '^#' /root/.gradle/gradle.properties)" \
  'android.builder.sdkDownload=false'
# A minimal APK aligned and signed with a one-time key, as the release APK is.
work="$(mktemp -d)"
cd "${work}"
android_ns='http://schemas.android.com/apk/res/android' # DevSkim: ignore DS137138
cat >AndroidManifest.xml <<EOF
<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="${android_ns}"
  package="test.android.builder">
  <application android:hasCode="false" />
</manifest>
EOF
aapt2 link -I "${ANDROID_HOME}/platforms/android-37.1/android.jar" \
  --manifest AndroidManifest.xml --min-sdk-version 21 --target-sdk-version 37 \
  -o unsigned.apk
zipalign -f -p 4 unsigned.apk aligned.apk
openssl req -x509 -newkey rsa:2048 -nodes -keyout key.pem -out cert.pem \
  -subj '/CN=android-builder' -days 1
# apksigner takes the private key only as PKCS#8 DER.
openssl pkcs8 -topk8 -nocrypt -in key.pem -outform DER -out key.pk8
apksigner sign --key key.pk8 --cert cert.pem --out signed.apk aligned.apk </dev/null
apksigner verify --verbose signed.apk </dev/null
zipalign -c -p 4 signed.apk
cd /
rm -rf "${work}"
