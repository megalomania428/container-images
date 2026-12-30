# Registry layer cache

<!-- cspell:ignore dependabot gantry ghcr -->

`registry_cache: true` opts a container recipe with a Dockerfile pre stage into Podman layer caching. Use it only when the time saved in the final build exceeds the time spent transferring layers. AppImage builds, dependencies, and extra images keep their existing behavior.

The cache lives below `${GANTRY_REGISTRY}/gantry-cache-v1/<source>/`. A PR run gets `dev-<GITHUB_RUN_ID>` for the final build and a separate `dev-<GITHUB_RUN_ID>-pre-<number>` for each stage test in recipe order. A retry uses the same run ID. The final build reads the stage repositories first, then its own dev repository and `release`.

Stage tests in PRs always run cold. Release builds never read a dev cache. Readers ignore layers older than 192 hours. A missing cache is a miss, not a build failure.

Scheduled builds run cold, including package installs, and only the final build writes `release`. Other readers can reuse a package-install layer from an earlier build until it reaches the TTL.

An explicit local dev build without `GITHUB_RUN_ID` does not use a remote cache. The default local mode and `skip` do not use one either.

## Trust and storage

The project treats same-repository PR authors as trusted collaborators who can change workflows and releases. The workflow excludes forks and Dependabot. Separate packages prevent accidental mixing; they do not restrict what a repository's `GITHUB_TOKEN` can write.

The login step provides the token to Podman on standard input. The auth file stays on the runner, outside the build context, and is not mounted into Dockerfile steps. Do not copy it into a context or pass the token as a build argument.

The read TTL is not garbage collection. Cache versions and per-run dev packages accumulate in GHCR; monitor their growth. No job deletes versions or touches retention for published images.
