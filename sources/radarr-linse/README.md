<!-- cspell:ignore radarr servarr linse jhxf -->
<!-- markdownlint-disable MD013 -->
# Radarr container built from source

The image repeats [linuxserver/docker-radarr](https://github.com/linuxserver/docker-radarr), but Radarr is compiled from its sources instead of being unpacked from the archive of Servarr. Both upstreams are pinned in `vars.sh` to a tag together with its full commit, and a moved tag fails the build.

- `linuxserver/docker-radarr`: tag `7.0.3.10918-ls331`, commit `5ded2f4d149ccdc4c44ad658d945117005cebf60`.
- `Radarr/Radarr`: tag `v7.0.3.10918`, commit `af772b051ac27a0615c7f8b7f78622b6dc183be0`.

Only `linux/amd64` with the runtime `linux-musl-x64` is built. Radarr reports the version `7.0.3.10918` in its API; `PackageVersion` of `/app/radarr/package_info` and the image label carry `7.0.3.10918-ls331-p001`, where `p001` marks the packaging of this recipe.

Both checkouts live next to each other in `_shared/upstream`, and that directory is the build context. `patches/*.patch` are applied to it from the common root in the order of their names, without fuzz. The `Dockerfile` of LinuxServer is changed by a patch, and its `root/` with the s6 services is used as is.

## Build

From the root of the project:

```bash
MANUAL_IMAGES_DIRS='radarr-linse/' _shared/_all/build.sh
```

Podman builds the image with `--platform linux/amd64`, the filter `.containerignore` for the context and two build arguments: `VERSION` and `BUILD_DATE`, the current UTC time. The filter drops `.git` and the local products of Node.js and .NET builds from the context.

The container listens on port `7878` and keeps its state in `/config`. The image is not byte-for-byte reproducible: the base image and APK packages of LinuxServer move on, and Radarr is built by another toolchain than the official archive, so its assemblies differ from the official ones.

## Patches

### 001-build-radarr-from-source.patch

The patch changes only `docker-radarr/Dockerfile`: the stages are added before the original `FROM`, and the download of the archive is replaced by copying the result of the stage `builder`. The base image, packages, environment, port, volume and `root/` stay the same.

- `frontend-deps`, `frontend`: `yarn install --frozen-lockfile` and the production webpack of Radarr on `node:24.24.0-alpine3.24`. TypeScript errors stop the production webpack through ForkTsChecker.
- `frontend-checks`: `yarn lint` and `yarn stylelint-linux` of upstream on the same installed sources.
- `backend`: `build.sh --backend` on `dotnet/sdk:10.0.404-alpine3.24` with the analyzers and `TreatWarningsAsErrors` of upstream. It is the only compilation of the solution, the test assemblies come from it too.
- `builder`: the production UI is added and `build.sh --packages` makes the package; `Radarr.Update` is removed, and the modes follow the official archive.
- `test`: the unit tests of upstream run directly by `dotnet test` as an unprivileged user on SQLite, with the filter of `test.sh Linux Unit`.
  - The marker `/radarr-checks-passed` appears only after the tests and the checks of the frontend passed.
- The final stage copies the package from `builder` and the marker from `test`, then removes the marker, so a failed check stops the image build and nothing of the checks stays in the image.

### 002-update-vulnerable-bcl-cryptography.patch

The only change of Radarr: `Radarr.Http.csproj` references `Microsoft.Bcl.Cryptography` 10.0.16. Radarr takes 10.0.2 from `Microsoft.IdentityModel.Tokens` 8.19.2, which is affected by the advisory GHSA-jhxf-6qff-p2jg (patched in 10.0.16), and the audit of NuGet with `TreatWarningsAsErrors` of upstream fails the restore with NU1903. The audit stays enabled.

## Checks

The build runs `yarn lint`, `yarn stylelint-linux`, the production webpack with the TypeScript check, the backend with analyzers and the unit tests of upstream. The tests of the categories `ManualTest`, `WINDOWS`, `IntegrationTest` and `AutomationTest` are excluded by the filter, as in `test.sh Linux Unit`, and no other test is excluded. The summary of the run is printed in the build log.

`test/test.sh` is the `IMAGE_TEST` of the recipe. It runs `test/smoke.sh` with a new isolated volume for `/config`. Inside the container, it waits up to 240 seconds for `/ping`, reads the API key from `config.xml`, requests `/api/v3/system/status` and requires version `7.0.3.10918`. The key never leaves the container. The container and volume are explicitly removed.
