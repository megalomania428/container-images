# kics-scan disable=b03a748a-542d-44f4-bb86-9199ab4fd2d5,f45ea400-6bbe-4501-9fc7-1c3d75c32067,965a08d7-ef86-4f14-8792-4a3b2098937e,fd54f200-402c-4333-a5a4-36ef6709af2f
# cspell:ignore sigrtmin trixie
FROM mirror.gcr.io/debian:trixie-slim
ENV container=docker
COPY _shared/install /files/shared/install
COPY _shared/chicago95 /files/shared/chicago95
COPY _shared/redmond97 /files/shared/redmond97
COPY _shared/pastel2k /files/shared/pastel2k
COPY _shared/greymond /files/shared/greymond
COPY _shared/user-config /files/shared/user-config
RUN SKIP_CLEANUP=1 /files/shared/install/systemd-docker/install.sh
COPY files /files
RUN --mount=type=bind,source=_shared/downloads,target=/mnt/downloads,ro \
  /files/install.sh
ENV DISPLAY=:99
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
VOLUME ["/vault", "/config"]
EXPOSE 6080
