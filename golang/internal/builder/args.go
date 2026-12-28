// Package builder lays out the podman build arguments of a recipe.
package builder

// cspell:ignore apparmor pyenv

import (
	"maps"
	"os"
	"slices"

	"github.com/megalomania428/container-images/golang/internal/manifest"
)

const pyenvRoot = "/pye"

func buildArgs(r *manifest.Recipe, python, file string) (base, extra []string) {
	base = []string{"build", "--network", "host",
		"--build-arg", "TAG=" + r.ImageName(),
		"--build-arg", "PYENV_VERSION_PYTHON=" + python,
		"--build-arg", "PYENV_ROOT=" + pyenvRoot,
		"--cap-add=MAC_ADMIN,SYS_ADMIN", "--security-opt", "apparmor=unconfined"}
	if file != "" {
		extra = append(extra, "--file", file)
	}
	if r.Platform != "" {
		extra = append(extra, "--platform", r.Platform)
	}
	for _, key := range slices.Sorted(maps.Keys(r.BuildArgs)) {
		extra = append(extra, "--build-arg", key+"="+r.BuildArgs[key])
	}
	for _, key := range r.BuildArgsEnv {
		if value := os.Getenv(key); value != "" {
			extra = append(extra, "--build-arg", key+"="+value)
		}
	}
	return base, extra
}

func buildCommand(base, tags []string, stage string, extra []string,
	dir string) []string {
	args := slices.Clone(base)
	for _, tag := range tags {
		args = append(args, "-t", tag)
	}
	if stage != "" {
		args = append(args, "--target", stage)
	}
	return append(append(args, extra...), dir)
}
