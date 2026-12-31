# Image gantry builds for packing the PostgreSQL AppImage, from the
# stage named by PG_SOURCE; a future stage src has to lay files out like Debian does.
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS apt
ARG PG_MAJOR
ARG PG_JIT
ENV PG_MAJOR=${PG_MAJOR}
ENV PG_JIT=${PG_JIT}
COPY _shared/files /files
RUN /files/apt.sh
