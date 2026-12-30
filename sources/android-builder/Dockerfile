# cspell:ignore jbrsdk cmdline trixie
# JetBrains Runtime 21 and the pinned Android SDK packages for building and signing APKs.
FROM mirror.gcr.io/debian:trixie-slim
# The address serves the SDK manifest and archives; install.sh checks both before use.
ARG ANDROID_SDK_REPOSITORY=https://dl.google.com/android/repository/
ENV JAVA_HOME=/usr/lib/jvm/jbrsdk-21 \
  ANDROID_HOME=/opt/android-sdk \
  ANDROID_SDK_ROOT=/opt/android-sdk \
  GOOGLE_MAVEN_MIRROR_INIT_SCRIPT=/opt/android-builder/google-maven-mirror.gradle \
  LANG=C.UTF-8 \
  PATH=/usr/lib/jvm/jbrsdk-21/bin:/opt/android-sdk/cmdline-tools/22.0/bin:/opt/android-sdk/build-tools/36.0.0:${PATH}
COPY files /files
RUN --mount=type=bind,source=_shared/downloads,target=/mnt/downloads,ro \
  /files/install.sh
