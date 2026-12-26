# kics-scan disable=b03a748a-542d-44f4-bb86-9199ab4fd2d5,aa93e17f-b6db-4162-9334-c70334e7ac28,fd54f200-402c-4333-a5a4-36ef6709af2f
# cspell:ignore buildbot buildworker cortexa imagebuilder sunxi
FROM mirror.gcr.io/openwrt/imagebuilder:sunxi-cortexa53-24.10.1
# workaround to remove /builder volume from openwrt/buildbot/buildworker
WORKDIR /builder
COPY --chown=buildbot:buildbot files files
RUN files/install.sh "sxi-cora53.patch"
# hadolint ignore=DL3002
USER root:root
