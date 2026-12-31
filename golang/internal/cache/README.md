# Registry layer cache

<!-- cspell:ignore dependabot gantry ghcr -->

`registry_cache: true` opts a container recipe with a Dockerfile pre stage into Podman layer caching. Use it only when the time saved in the final build exceeds the time spent transferring layers. AppImage builds, dependencies, and extra images keep their existing behavior.

All eligible sources share two repositories under `${GANTRY_REGISTRY}`: `gantry-cache-release` and `gantry-cache-devel`. Podman tags cache layers with their cache keys, not with a source name or run ID.

- PR stage tests run cold and write `gantry-cache-devel`. The final PR build reads `gantry-cache-devel` first, then `gantry-cache-release`, and writes only the development cache.
- Release builds write to `gantry-cache-release`. They do not read development cache manifests or select layers by key from the development cache.
- Scheduled builds run cold, including package installs, and only the final build writes `gantry-cache-release`.
- Readers ignore layers older than 192 hours. A missing or empty cache is a miss, not a build failure.
- `GANTRY_MODE=dev` uses the remote cache only when `GITHUB_ACTIONS=true`. An unset or empty `GANTRY_MODE` and `GANTRY_MODE=skip` never use the remote cache.

A release build executes each instruction unless a local layer or `gantry-cache-release` supplies a match. At export time, the registry can mount a blob from `gantry-cache-devel` if its digest matches the blob the release build would upload. The bytes are identical, so this avoids a transfer without importing a PR layer by key.

When Podman reports a cache write failure that Gantry recognizes, Gantry warns and retries the build once without `--cache-to`. Other errors still fail the build. Cold pre and scheduled builds rebuild all layers on retry. Only release and final PR builds can make the retry cheap by reusing local layers. Any layers exported before an error remain in the cache.

## Trust and storage

The project treats same-repository PR authors as trusted collaborators who can change workflows and releases. The workflow excludes forks and Dependabot. Separate packages isolate cache lookup by key, not the permissions of the repository's `GITHUB_TOKEN`.

The login step provides the token to Podman on standard input. The auth file stays on the runner, outside the build context, and is not mounted into Dockerfile steps. Do not copy it into a context or pass the token as a build argument.

The read TTL is not garbage collection. Cache versions accumulate in GHCR, but the number of cache packages does not grow with each run. No job deletes versions or touches retention for published images.

## Manual cleanup

To clear the remote cache, delete either or both packages, not published image packages. Delete both if cache formats become incompatible. The next build that reads a cleared cache misses until it is populated again. It runs cold on a fresh runner unless another allowed cache supplies a layer.

GitHub allows the name to be reused, but does not guarantee immediate availability. The 30-day window is for [restoring a deleted package](https://docs.github.com/en/packages/learn-github-packages/deleting-and-restoring-a-package#restoring-packages), not a reservation period.

If the name is temporarily unavailable or package settings need to be retained, remove the cache versions instead of deleting the package. Package deletion requires admin access. When the package is recreated, check that it is linked to `container-images` and that the workflow can write to it.

Old packages under `gantry-cache-v1/<source>/` are no longer used. They can be removed manually; Gantry never deletes them.
