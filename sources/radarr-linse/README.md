<!-- cspell:ignore radarr servarr linse -->
<!-- markdownlint-disable MD013 -->
# Radarr container built from source

The image follows [linuxserver/docker-radarr](https://github.com/linuxserver/docker-radarr), but compiles Radarr from source instead of downloading its archive. Both upstreams are pinned to a tag and its full commit in `vars.sh`; a moved tag fails the build.

- `linuxserver/docker-radarr`: tag `7.0.3.10918-ls331`, commit `5ded2f4d149ccdc4c44ad658d945117005cebf60`.
- `Radarr/Radarr`: tag `v7.0.3.10918`, commit `af772b051ac27a0615c7f8b7f78622b6dc183be0`.

Only `linux/amd64` with runtime `linux-musl-x64` is built. The API reports `7.0.3.10918`. `PackageVersion` in `/app/radarr/package_info` and the `build_version` label use `7.0.3.10918-ls331-<IMAGE_VER>`, with `IMAGE_VER` read from the recipe (`000`). Development image tags may differ from this recipe version.

## Build

From the root of the project:

```bash
MANUAL_IMAGES_DIRS='radarr-linse/' _shared/_all/build.sh
```

LinuxServer is checked out in `_shared/upstream/container`, Radarr in `_shared/upstream/sources`. Patches apply from `_shared/upstream` in filename order without fuzz. The recipe replaces `container/sources` with the patched Radarr working tree through `tar --exclude=.git`, retaining dotfiles but excluding Git metadata.

The build context is `_shared/upstream/container`, with its root `Dockerfile` and upstream `.dockerignore`. The ignore file excludes the container checkout's root `.git`; the copied `sources` has no `.git`. The LinuxServer `root/` services remain unchanged.

Podman receives `--platform linux/amd64` and build arguments `VERSION` and `BUILD_DATE`, the current UTC time. The container listens on port `7878` and keeps state in `/config`.

The image is not byte-for-byte reproducible: base images and APK packages move, and Radarr is compiled with a different toolchain than the official archive.

## Patch

### 001-build-radarr-from-source.patch

The patch changes only `container/Dockerfile`. Build stages precede the original runtime stage; copying the compiled package replaces the archive download. The runtime base, packages, environment, port, volume and `COPY root/ /` remain unchanged.

- `frontend-deps`, `frontend`: frozen Yarn installation and production webpack on `mirror.gcr.io/node:24.24.0-alpine3.24`; ForkTsChecker rejects TypeScript errors.
- `frontend-checks`: upstream `yarn lint` and `yarn stylelint-linux` on the same installed sources.
- `backend`: one `build.sh --backend` compilation on `mcr.microsoft.com/dotnet/sdk:10.0.404-alpine3.24`, retaining upstream analyzers and `TreatWarningsAsErrors`; it also supplies test assemblies.
- Backend restore receives `NuGetAudit=false` through its command environment. Vulnerability advisories do not block this restore; dependency versions follow upstream and are not asserted to be vulnerability-free.
- `builder`: adds the production UI and runs `build.sh --packages`; removes `Radarr.Update` and preserves the official archive's file modes.
- `test`: runs upstream unit tests directly with `dotnet test`, SQLite and an unprivileged user, using the `test.sh Linux Unit` filter.
- The final stage requires the test and frontend markers before removing them; any failed gate blocks the image build.

## Checks

The build runs Yarn lint and stylelint, production webpack with TypeScript checking, backend analyzers and upstream unit tests. Categories `ManualTest`, `WINDOWS`, `IntegrationTest` and `AutomationTest` are excluded, matching `test.sh Linux Unit`; no other test is excluded. The build log prints the test summary.

`test/test.sh` supplies `IMAGE_TEST`, running `test/smoke.sh` with an isolated `/config` volume. It waits up to 240 seconds for `/ping`, reads the API key inside the container, then requires `/api/v3/system/status` version `7.0.3.10918`. The key stays inside; the container and volume are removed.
