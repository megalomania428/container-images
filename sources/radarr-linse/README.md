<!-- cspell:ignore radarr servarr linse blocklist blocklisted blocklists -->
<!-- markdownlint-disable MD013 -->
# Radarr container built from source

The image follows [linuxserver/docker-radarr](https://github.com/linuxserver/docker-radarr), but compiles Radarr from source instead of downloading its archive. Both upstreams are pinned to a tag and its full commit in `build.yaml`; a moved tag fails the build.

- `linuxserver/docker-radarr`: tag `7.0.3.10918-ls331`, commit `5ded2f4d149ccdc4c44ad658d945117005cebf60`.
- `Radarr/Radarr`: tag `v7.0.3.10918`, commit `af772b051ac27a0615c7f8b7f78622b6dc183be0`.

Only `linux/amd64` with runtime `linux-musl-x64` is built. The API reports `7.0.3.10918`. `PackageVersion` in `/app/radarr/package_info` and the `build_version` label use `7.0.3.10918-ls331-<IMAGE_VER>`, with `IMAGE_VER` read from the recipe (`001`). Development image tags may differ from this recipe version.

## Build

From the root of the project:

```bash
GANTRY_SOURCES=radarr-linse gantry build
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
- The final stage uses the production artifacts from `builder`, with no dependency on either test stage.

### 002-interactive-search-block-toggle.patch

The patch changes Radarr backend and frontend sources: one press in the `History` column of the interactive search table adds a release to the blocklist or removes it.

#### Interface

- Every row shows the blocklist icon: a muted icon adds the release, a red icon removes it, and rows without a matched movie show a disabled icon.
- The red icon removes every entry that rejects the release at that moment, including entries from failed downloads or created after the search.
- The icon spins while a request runs; a failed request turns it orange with the error as its tooltip.
- After a request the row takes rejections, rejection flags and `downloadAllowed` from the server. The row stays in the table, but an active rejection filter may hide it.
  - The server re-evaluates the cached release (cache key `indexerId` and `guid`) like a new interactive search of the movie the table was opened for.
- Other rows of the same release, for example the same torrent from another indexer, refresh on the next search.

#### API

- `GET /api/v3/release` adds `blocklistIds`: ids of the blocklist entries rejecting the release, otherwise empty.
- `POST /api/v3/release/blocklist` takes `guid`, `indexerId` and `movieId` of the searched movie and re-evaluates the cached release for that movie.
  - The release is blocklisted for the movie it is matched to; the response is the re-evaluated release with the new entry in `blocklistIds`.
  - An already blocklisted release gets no new entry.
- `DELETE /api/v3/release/blocklist` takes the same fields, deletes every entry matching the release and returns the re-evaluated release; `blocklistIds` in the body is ignored.
- Both endpoints validate the body as grabbing does and look up the cache before checking `movieId`.
  - `400`: an empty `guid` or `indexerId`, a missing `movieId` or a release without a matched movie.
  - `404`: the release is no longer cached or `movieId` is unknown.
- Existing endpoints and fields are unchanged; `src/Radarr.Api.V3/openapi.json` is not updated.

#### Matching and tests

- A torrent with an info hash also matches entries without a hash by title and indexer. Grabbing writes the hash into the cached release, and an entry blocklisted before the grab still rejects it and can be removed.
- New interface strings exist only in `en.json`; other languages fall back to English.
- Unit tests cover blocklist matching, the created entry and the re-evaluation criteria.
- Integration fixtures `BlocklistFixture` and `ReleaseFixture` run the tests that need no indexer; tests requiring releases keep `Ignore`.

## Checks

The independent `pre` and `pre-frontend-checks` jobs run backend unit tests and Yarn lint and stylelint, respectively. CI waits for both. The final build still runs production webpack with TypeScript checking and backend analyzers.

The backend pre log prints the test summary. Categories `ManualTest`, `WINDOWS`, `IntegrationTest` and `AutomationTest` are excluded, matching `test.sh Linux Unit`; no other test is excluded.

For both pre jobs from the repository root:

```bash
GANTRY_SOURCES=radarr-linse GANTRY_TARGET=pre gantry build
GANTRY_SOURCES=radarr-linse GANTRY_TARGET=pre-frontend-checks gantry build
```

The recipe post job runs `test/smoke.sh` with an isolated `/config` volume. It waits up to 240 seconds for `/ping`, reads the API key inside the container, then requires `/api/v3/system/status` version `7.0.3.10918`. The key stays inside; the container and volume are removed.
