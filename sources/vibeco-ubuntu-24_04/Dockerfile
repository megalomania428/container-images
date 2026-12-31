# kics-scan disable=b03a748a-542d-44f4-bb86-9199ab4fd2d5,f45ea400-6bbe-4501-9fc7-1c3d75c32067,965a08d7-ef86-4f14-8792-4a3b2098937e,fd54f200-402c-4333-a5a4-36ef6709af2f,0008c003-79aa-42d8-95b8-1c2fe37dbfe6
# cspell:ignore dmisu userns
FROM mirror.gcr.io/ubuntu:24.04
RUN rm -f /etc/apt/sources.list.d/* && \
  printf 'deb http://azure.archive.ubuntu.com/ubuntu noble main restricted universe \
  multiverse\ndeb http://azure.archive.ubuntu.com/ubuntu noble-updates main restricted \
  universe multiverse\ndeb http://azure.archive.ubuntu.com/ubuntu noble-security main \
  restricted universe multiverse\n' >/etc/apt/sources.list
ENV _CONTAINERS_USERNS_CONFIGURED=''
ENV BUILDAH_ISOLATION='chroot'
ENV LANG='en_US.UTF-8'
ENV LC_TIME='en_GB.UTF-8'
ENV LANGUAGE='en_US.UTF-8'
COPY _shared/install /files/shared/install
COPY _shared/profile-dmisu /files/shared/profile-dmisu
COPY _shared/podman.sh _shared/sudoers /files/shared/
RUN --mount=type=bind,source=_shared/downloads,target=/downloads,ro \
  /files/shared/install/coder.sh
USER coder
VOLUME ["/srv/data/podman/main", "/home/coder"]
