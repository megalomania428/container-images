# android-builder

<!-- cspell:ignore jbrsdk jcef cmdline sdkmanager apksigner zipalign aapt foojay gradlew pandroid topk nocrypt outform Dorg buildscript trixie -->
<!-- markdownlint-disable MD013 -->

Image for building and signing Android APKs such as Neo Backup: the JDK and the SDK packages the build needs are in the image, so Gradle downloads neither a JDK nor SDK packages, and the build runs the same way on a GitHub runner and on any host with podman.

## Contents

- Debian trixie slim, the default user is `root`.
- JetBrains Runtime 21: `jbrsdk-21.0.10-linux-x64-b1163.105` in `/usr/lib/jvm/jbrsdk-21`, `JAVA_HOME` points to it.
- Android SDK in `/opt/android-sdk` (`ANDROID_HOME`, `ANDROID_SDK_ROOT`), installed by `sdkmanager` with accepted licenses:
  - `cmdline-tools;22.0`, its `sdkmanager` is in `PATH`;
  - `platforms;android-37.1`;
  - `build-tools;36.0.0`, the default of AGP 9.5.3, in `PATH`: `zipalign`, `apksigner`, `aapt2`.
- `bash`, `curl`, `openssl`, `python3`, `unzip`, `ca-certificates`.
- `/root/.gradle` holds only the Google Maven mirror init script in `init.d` and `gradle.properties` with `android.builder.sdkDownload=false`: AGP neither downloads SDK packages nor queries the SDK repository.

Gantry fetches JetBrains Runtime before the image build using the URL and SHA-256 in `build.yaml`.

The install script still fetches `repository2-3.xml` and the three SDK archives from `ANDROID_SDK_REPOSITORY` so local builds can use a mirror. All four requests retry on errors, and the script verifies the archives against the pinned SHA-256 values in `files/install.sh`. The repository manifest itself is not pinned.

The build checks the manifest's archive names and package dependencies, the accepted license hash, and the set of packages installed by `sdkmanager`. The image test checks the installed package versions.

### Why JetBrains Runtime

Neo Backup declares the Gradle daemon JVM criteria `toolchainVendor=JETBRAINS` and `toolchainVersion=21` in `gradle/gradle-daemon-jvm.properties`. Gradle does not take any other JDK for the daemon: without a matching one it downloads JetBrains Runtime through foojay, and with `-Dorg.gradle.java.installations.auto-download=false` it fails. The image ships the build of the upstream link for Linux x86_64, `b1163.105`, in `/usr/lib/jvm`, where Gradle detects it without downloads.

The difference from the upstream link: the image has `jbrsdk` instead of `jbrsdk_jcef`. JCEF is the embedded browser of the IDE, the build does not use it, and it adds about 460 MB. Gradle accepts `jbrsdk` under the same criteria.

### Why cmdline-tools 22.0

`sdkmanager` of `cmdline-tools` 23.0 and newer is a wrapper of Android CLI, which it downloads at the first start without a pinned version or checksum. 22.0 is the last version with the Java `sdkmanager`.

## Not included

- Gradle and its caches: the wrapper of the project installs its own Gradle version.
- Emulator, system images, NDK, `platform-tools`.
- `linux/arm64`: Google does not publish `build-tools` for Linux aarch64.

## Usage

Build in the project directory with the standard Google Maven repository:

```bash
podman run --rm -v "${PWD}:/work" -w /work ghcr.io/megalomania428/android-builder:000 \
  ./gradlew --no-daemon assembleRelease
```

The same build with a Google Maven mirror:

```bash
podman run --rm -v "${PWD}:/work" -w /work \
  -e GOOGLE_MAVEN_MIRROR=https://maven.example.com/google \
  ghcr.io/megalomania428/android-builder:000 ./gradlew --no-daemon assembleRelease
```

Signing the unsigned APK with the tools of the image:

```bash
zipalign -f -p 4 app-release-unsigned.apk app-release-aligned.apk
apksigner sign --key key.pk8 --cert cert.pem --out app-release.apk app-release-aligned.apk
apksigner verify app-release.apk
```

`apksigner --key` takes the private key only as PKCS#8 DER, for example from `openssl pkcs8 -topk8 -nocrypt -outform DER`.

## Google Maven mirror

`GOOGLE_MAVEN_MIRROR` set at container start is the URL of a Maven repository that replaces Google Maven. Empty or unset, the build uses the standard `google()` as without the image.

- The init script replaces the URL of every repository of Google Maven: `google()` and `maven { url }` with `dl.google.com/dl/android/maven2` or `maven.google.com`, in `pluginManagement`, `dependencyResolutionManagement`, `buildscript` of settings and projects and the repositories of projects. Other repositories stay as they are.
- The repository with the replaced URL is kept last in its list and keeps its content filters, nothing is added. The other repositories of the build are searched first, so an artifact published there is resolved even when the mirror answers `404` or a server error for it; an artifact published in Google Maven and elsewhere comes from the other repository. The exceptions are dynamic versions such as `1.+`, changing modules and modules that only a `flatDir` repository provides: Gradle asks every repository for their metadata, and a server error of the mirror fails the build.
- A mirror over `http`, for example Nexus in a local network, gets `allowInsecureProtocol = true`; a mirror over `https` and the other repositories are not changed.
- Credentials in the URL, `https://user:password@nexus.example.com/google` with reserved characters percent-encoded, become the credentials of the repository, and its URL is used without them, so neither the build log nor errors show them. An unencoded `@` in the path, a query or a fragment fails the build: Gradle errors that name the repository would show a token of the query. The path is not hidden, the build log line and Gradle errors show it, so a secret belongs only in the credentials.
- A value that is not an `http` or `https` URL fails the build with an error naming `GOOGLE_MAVEN_MIRROR`, the error does not show the value. An enabled mirror is named by one line of the build log.

The script is `/opt/android-builder/google-maven-mirror.gradle`, its path is in `GOOGLE_MAVEN_MIRROR_INIT_SCRIPT`.

- With the default `GRADLE_USER_HOME` (`/root/.gradle`) the script works by itself through `init.d`.
- With another `GRADLE_USER_HOME` the script and the SDK property are passed on the command line:

```bash
podman run --rm -v "${PWD}:/work" -w /work -e GRADLE_USER_HOME=/work/.gradle-home \
  -e GOOGLE_MAVEN_MIRROR=https://maven.example.com/google \
  ghcr.io/megalomania428/android-builder:000 bash -c './gradlew --no-daemon \
  --init-script "${GOOGLE_MAVEN_MIRROR_INIT_SCRIPT}" -Pandroid.builder.sdkDownload=false \
  assembleRelease'
```

## Building the image

The published image uses Google's official SDK repository, the default of `ANDROID_SDK_REPOSITORY`. A local build can take both the manifest and the SDK archives from an HTTP or HTTPS mirror. Gantry always fetches JetBrains Runtime from the URL in the recipe:

```bash
ANDROID_SDK_REPOSITORY=https://sdk-mirror.example.com/android/repository/ \
  GANTRY_SOURCES=android-builder gantry build
```

The image is `ghcr.io/megalomania428/android-builder` with the tags `latest`, `000`, `<YYYYMMDD>` and `000-<YYYYMMDD>`.
