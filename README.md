# Container images collection

<!-- cspell:ignore dmisu -->
<!-- markdownlint-disable MD013 -->

[![repo test](https://github.com/megalomania428/container-images/actions/workflows/repo-test.yaml/badge.svg)](https://github.com/megalomania428/container-images/actions/workflows/repo-test.yaml)
[![containers](https://github.com/megalomania428/container-images/actions/workflows/containers.yaml/badge.svg)](https://github.com/megalomania428/container-images/actions/workflows/containers.yaml)
[![app-images](https://github.com/megalomania428/container-images/actions/workflows/appimages.yaml/badge.svg)](https://github.com/megalomania428/container-images/actions/workflows/appimages.yaml)

## Layout

- [`golang/`](golang/) – the `gantry` CLI, its implementation, and Go tests.
- [`sources/`](sources/) – one `build.yaml` per source, with any local build files, patches, and tests.
- [`_shared/recipes/`](_shared/recipes/) – fragments shared by recipes, such as Ansible and PostgreSQL.
- [`AGENTS.md`](AGENTS.md) – instructions for changing recipes, tests, and upstream patches.

## Local development

Run commands from the repository root with Git, Podman, and the Go version in `golang/go.mod`. Some recipes also need `patch`, `tar`, or `xz` on the host. The examples run gantry with `go run`, which needs nothing else:

```bash
go -C golang run ./cmd/gantry check
```

To call `gantry` directly, install it and replace `go -C golang run ./cmd/gantry` with `gantry` in the examples. `go run` exits with 1 on any failure, while `gantry build` exits with the number of failed sources.

```bash
go -C golang build -o "$HOME/.local/bin/gantry" ./cmd/gantry
```

### Build and test a container

```bash
GANTRY_SOURCES=systemd-debian13 go -C golang run ./cmd/gantry build
GANTRY_MODE=skip GANTRY_VERSION_SUFFIX=local \
  GANTRY_SOURCE=systemd-debian13 GANTRY_TARGET=post go -C golang run ./cmd/gantry test
```

`build` includes `depends` sources and extra images. It reports the number of failed selected sources as its exit status, capped at 255. `test` runs one job and needs both `GANTRY_SOURCE` and `GANTRY_TARGET`. In `skip`, a container post job uses `localhost/<image>:local` without pulling it.

For a pre job with `stage`, use `gantry build` with `GANTRY_TARGET=pre` or `pre-<name>` and `GANTRY_SOURCES`. Gantry builds any `depends` sources first with local tags only, then builds the test stage without registry tags. For a pre job with `steps`, use `gantry test` with `GANTRY_SOURCE` and the same target.

### Publish containers

Use the same registry, mode, version suffix, and date for build and push. Authenticate to the registry before pushing. For example, with permission to push the selected image to the default registry:

```bash
podman login ghcr.io
export GANTRY_REGISTRY=ghcr.io/megalomania428
export GANTRY_DATE="$(date +%Y%m%d)"
export GANTRY_MODE=release GANTRY_VERSION_SUFFIX=manual
GANTRY_SOURCES=systemd-debian13 go -C golang run ./cmd/gantry build
GANTRY_SOURCES=systemd-debian13 go -C golang run ./cmd/gantry push
```

The build prepares `latest`, version, date, and version-date tags as well as a local tag. In `dev` and `skip`, registry tags use version `999` and the build also prepares `dev.<suffix>`. Push applies the publication mode and keeps the local tag. It skips recipes with `container: false` and does not publish in `skip`.

### Pack and test AppImages

- List one or more sources in `sources`

  ```bash
  sources='ansible-11 postgres17-debian13'
  GANTRY_APPIMAGE=1 GANTRY_SOURCES="$sources" go -C golang run ./cmd/gantry build
  export GANTRY_MODE=skip GANTRY_VERSION_SUFFIX=local
  for source in $sources; do
    GANTRY_SOURCE="$source" go -C golang run ./cmd/gantry appimage
  done
  ```

- `GANTRY_APPIMAGE=1` selects the packaging variant during build. `appimage` packs one source with the image declared by its recipe and writes to `appimage-output/`. With `skip`, it does not upload.

- Only recipes with an AppImage post job, such as the PostgreSQL ones, can test the packed local file:

  ```bash
  GANTRY_SOURCE=postgres17-debian13 GANTRY_TARGET=post go -C golang run ./cmd/gantry test-appimage
  ```

- AppImage packaging requires amd64. Gantry stages the pinned packaging tool and runtime during the build. Run the build and packaging commands in the same checkout so packaging can read those inputs.

### Publish an AppImage release

- Push a tag from `master`. The `appimages` workflow builds every AppImage source and uploads `<source>-<version>.AppImage` to the release of that tag, where `<version>` is the recipe `version`. Pushing the same tag again with `--force` rebuilds the files and replaces them in the release. Tags do not build containers.

  ```bash
  git checkout master && git pull
  git tag -fm "$(git branch --show-current)" 011 && git push origin --force "$(git describe)"
  ```

### Inputs and dry runs

- `GANTRY_SOURCES` – space-separated source names for `matrix`, `build`, and `push`. `GANTRY_SOURCE` selects one source for `test`, `appimage`, or `test-appimage`.
- `GANTRY_DIFF` – changed paths, one per line, overriding the Git diff. `GANTRY_DEFAULT_BRANCH` defaults to `master`.
- `GANTRY_MODE` – `release`, `schedule`, `dev`, or `skip`. Set `GANTRY_VERSION_SUFFIX` with it, or omit both.
  - Separate suffix identifiers with dots. Use ASCII letters, digits, or hyphens; numeric identifiers cannot have leading zeros.
- `GANTRY_TARGET` – `build`, `pre`, `pre-<name>`, `post`, or `post-<name>`, according to the command and recipe.
- `GANTRY_REGISTRY` defaults to `ghcr.io/megalomania428`; `GANTRY_DATE` sets the tag date (`YYYYMMDD`, local date by default).
- `GANTRY_PYENV_VERSION` defaults to `3.11.17`. A recipe can override it with `python`.
  - Ansible requires a pinned Python archive. For a new version, declare its URL and SHA256 with `dest: _shared/downloads/Python-<version>.tar.xz`. A missing archive stops the build without a network fallback in pyenv.

`GANTRY_DRY_RUN=1` shows Podman commands and the text of test steps instead of running them. Git checkouts, downloads, context preparation, and patches are real. Publication commands print planned actions without writing to registries or GitHub. Run dry builds in a disposable copy if the prepared context must stay untouched.

## Recipe schema

Every source has `sources/<name>/build.yaml`. `gantry check` validates all recipes, including shared fragments. Unknown fields, duplicate keys, and YAML merge keys are errors. Paths are relative to the source directory unless a field names another base.

### Build and publish

- `version` – required version string. Keep leading zeros by quoting it, for example `'001'`.
- `container` – true by default. `false` with `appimage` declares an AppImage-only source, not a published container.
- `include` – fragments from `_shared/recipes/`, merged in order before the source recipe. `params` supplies template values. Loading fails unless each `checks` entry's `value` template matches its `pattern`.
- `depends` – sources built first. `context`, `file`, `stage`, `platform`, `build_args`, and `build_args_env` control `podman build`.
- `extra_images` – additional names and stages from the same build. These image names are unique across recipes and must not also be source names.
- `appimage` – `image` and `script` for packaging. The script path is relative to `_shared/install/`. `appimage.variant` overrides build settings for the packaging build; `tag_suffix` selects a distinct image name.

Set `registry_cache: true` only for a container recipe with a Dockerfile pre stage and a measured benefit. PR builds write `gantry-cache-devel`. Releases read cache manifests and select layers by key only from `gantry-cache-release`, where they also write. Scheduled builds refresh the release cache without reading it. Readers can reuse layers for 192 hours.

When exporting a release layer, the registry may mount a blob from the development cache if its digest matches the blob the release build produced. This avoids uploading identical bytes without importing a PR layer by key. See [registry layer cache](golang/internal/cache/README.md) for retry behavior, trust, and cleanup.

Template strings accept `${TAG}` (source name), `${IMAGE_VER}` (recipe version), `${REGISTRY}`, `${BUILD_DATE}`, and `${NAME}` from `params`. The parser rejects unknown references; it does not expand `version`, `include`, `params`, or Bash steps. `when` can make assets and extra images conditional on the variant or a parameter.

### Build context

Gantry prepares `sources/<name>/_shared` in this order: assets, prepare, upstream, profile, downloads, extract, files, copy, patches, then copy entries with `after_patches: true`.

- `assets` – `source[:destination]` entries. The source is relative to the repository root. The destination is relative to the recipe directory and must be `_shared` or lie below it.
  - A missing destination mirrors the source path under the same restriction. A trailing slash denotes a directory, and a glob requires a destination.
  - For example, `_shared/install/docker.sh:_shared/docker.sh` copies the script to `sources/<name>/_shared/docker.sh`.
- `prepare` – executable source scripts run from the repository root with `GANTRY_SOURCE` set.
- `upstream` – a list of Git checkouts with `url`, `ref`, `dir`, and optional `commit`, `depth`, and `submodules`. A single checkout defaults to `_shared/upstream`. A pinned commit must match the checkout.
- `profile` – a checkout with defaults `raven428/profile`, `master`, and `_shared/profile-dmisu`. The required `git_config` path is relative to the repository root and replaces the checkout's `.git/config`.
- `downloads`, `extract`, and `files` verify downloads by SHA-256, unpack archives, and write files. `copy` merges or replaces paths in the context; directory copies omit Git metadata.
- `patches` – apply files in filename order, with an optional target directory. `strict: true` rejects fuzz.

### Test jobs

`tests.pre` and `tests.post` can each define a main job and named jobs under `jobs`. The targets are `pre`, `post`, `pre-<name>`, and `post-<name>`. Job names use lowercase ASCII letters, digits, underscores, and hyphens, beginning with a letter or digit. The default runner is `ubuntu-24.04` and the default timeout is 22 minutes.

- A pre job builds a Dockerfile `stage`, runs `steps` in an `image`, or runs `steps` on the runner with `host: true`.
  - Container steps run after checkout and patches. The repository and any external checkouts are mounted read-only.
  - Runner steps get no checkout or patches from gantry. `host: true` cannot be combined with `image`, `stage`, or `appimage`.
  - Named pre jobs inherit the section’s image by default, not its `host` setting. An explicit `host: true` opts out of the inherited image.
- A container post job runs `steps` on the host. It checks the source image unless `image` names an extra image. Outside `skip`, gantry pulls the tag of the build being tested, not `latest`.
- A post job with `appimage: true` runs steps against the built AppImage instead of a container image.

Steps run in order from the repository root and stop on failure. Container test steps and pre steps on the runner receive `GANTRY_SOURCE`, `GANTRY_TARGET`, `GANTRY_VERSION`, `GANTRY_REGISTRY`, `GANTRY_SOURCE_DIR`, and `GANTRY_PARAM_<NAME>`.

Gantry sets `GANTRY_UPSTREAM_DIR` for container pre steps only when they have one upstream checkout. Post steps get `GANTRY_IMAGE`; AppImage test steps get `GANTRY_APPIMAGE_FILE` and an empty `GH_TOKEN`.

## CI and release flow

`gantry matrix` writes `containers`, `appimages`, `has_containers`, and `has_appimages` to `GITHUB_OUTPUT` or stdout. It selects explicitly requested sources first, then all sources for a scheduled run or pushed tag, otherwise sources matching changed files. Changes under `golang/` select all sources. An empty selection falls back to all on the default branch and stays empty elsewhere.

Changes below a source directory select that source. Changes to a referenced fragment, asset, packaging script, profile config, or file named literally in a test step select the referencing recipes. A rename counts at both the old and new paths.

The workflows run tests for pull requests from this repository and on schedule; fork and Dependabot pull requests do not start these jobs automatically. Pushes to the default branch and tags build without test jobs. The pre jobs run in parallel before that chain's build. A source that publishes both formats runs pre jobs in the container chain only; an AppImage-only source runs them in the AppImage chain.

Container builds publish before the parallel post jobs. CI passes the build's date and version suffix to post jobs, including retries. A failed post does not remove the published result.

For AppImage publication, `gantry ensure-release` prepares a branch draft (`v999`) or a release for the pushed tag. The workflows pass `GANTRY_RELEASE_ID` and `GANTRY_RELEASE_REPO` for upload and use `GH_TOKEN` to access GitHub. The build returns `appimage_asset`; `GANTRY_APPIMAGE_ASSET` identifies that exact file for the downstream test.

Branch drafts use the source name and a version with the run number and attempt, replacing dots and slashes in the version with underscores. A tag release uses `<source>-<version>.AppImage`. AppImage post jobs download the asset from the draft, not from workflow artifacts.
