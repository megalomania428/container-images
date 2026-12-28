// Package release runs the tests jobs of an AppImage.
package release

// cspell:ignore appimage

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/run"
)

// Test runs the steps of a post job against the AppImage at path, which a dry run does
// not need to exist.
func Test(ctx context.Context, root, path string, recipe *manifest.Recipe,
	job *manifest.TestJob, env *images.Env, runner *run.Runner) error {
	if !runner.DryRun {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("%s: not a non-empty regular file", path)
		}
	}
	vars := []string{
		"GANTRY_SOURCE=" + recipe.Name,
		"GANTRY_VERSION=" + recipe.Version,
		"GANTRY_REGISTRY=" + env.Registry,
		"GANTRY_APPIMAGE_FILE=" + path,
	}
	for _, name := range slices.Sorted(maps.Keys(recipe.Params)) {
		vars = append(vars, "GANTRY_PARAM_"+name+"="+recipe.Params[name])
	}
	// The old names serve the scripts that the shell builder runs too. The empty
	// GH_TOKEN hides the inherited one from the steps.
	vars = append(vars, "TAG="+recipe.Name, "IMAGE_VER="+recipe.Version,
		"TARGET_REGISTRY="+env.Registry, "APPIMAGE_FILE="+path, "GH_TOKEN=")
	return runner.Steps(ctx, root, vars, job.Steps)
}
