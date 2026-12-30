// Package tests runs a single test job that uses recipe steps.
package tests

// cspell:ignore pipefail unsetenv

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/run"
	"github.com/megalomania428/container-images/golang/internal/upstream"
)

// Run executes the job selected by env in the ordinary variant of recipe.
func Run(ctx context.Context, root string, env *images.Env,
	recipe *manifest.Recipe) error {
	job, err := recipe.Job(env.Target)
	if err != nil {
		return err
	}
	switch {
	case job.AppImage:
		return fmt.Errorf("%s %s: use gantry test-appimage", recipe.Name, job.Name)
	case job.Stage != "":
		return fmt.Errorf("%s %s: use gantry build for a test stage", recipe.Name, job.Name)
	}
	sourceDir := filepath.Join(root, "sources", recipe.Name)
	vars := environment(sourceDir, env, recipe)
	runner := &run.Runner{DryRun: env.DryRun}
	if job.Name == "pre" || strings.HasPrefix(job.Name, "pre-") {
		err = pre(ctx, runner, root, sourceDir, recipe, job, vars)
	} else {
		err = post(ctx, runner, root, env, recipe, job, vars)
	}
	if err != nil {
		return fmt.Errorf("%s %s: %w", recipe.Name, job.Name, err)
	}
	return nil
}

func environment(sourceDir string, env *images.Env, recipe *manifest.Recipe) []string {
	vars := []string{
		"GANTRY_SOURCE=" + recipe.Name,
		"GANTRY_TARGET=" + env.Target,
		"GANTRY_VERSION=" + recipe.Version,
		"GANTRY_REGISTRY=" + env.Registry,
		"GANTRY_SOURCE_DIR=" + sourceDir,
	}
	for _, key := range slices.Sorted(maps.Keys(recipe.Params)) {
		vars = append(vars, "GANTRY_PARAM_"+key+"="+recipe.Params[key])
	}
	return vars
}

func pre(ctx context.Context, runner *run.Runner, root, sourceDir string,
	recipe *manifest.Recipe, job *manifest.TestJob, vars []string) error {
	if job.Host {
		return hostSteps(ctx, runner, root, vars, job.Steps)
	}
	if err := upstream.Checkout(ctx, root, recipe); err != nil {
		return fmt.Errorf("checkout: %w", err)
	}
	if err := upstream.Patch(ctx, root, recipe); err != nil {
		return fmt.Errorf("patch: %w", err)
	}
	mounts, err := externalMounts(root, sourceDir, recipe)
	if err != nil {
		return fmt.Errorf("mounts: %w", err)
	}
	args := []string{"run", "--rm", "--network", "host"}
	for _, volume := range append([]string{root + ":" + root}, mounts...) {
		args = append(args, "-v", volume+":ro")
	}
	args = append(args, "-w", root)
	if len(recipe.Upstream) == 1 {
		dir := filepath.Join(sourceDir, recipe.Upstream[0].Dir)
		vars = append(vars, "GANTRY_UPSTREAM_DIR="+dir)
	} else {
		args = append(args, "--unsetenv", "GANTRY_UPSTREAM_DIR")
	}
	for _, value := range vars {
		args = append(args, "-e", value)
	}
	return preSteps(ctx, runner, root, job, args)
}

func hostSteps(ctx context.Context, runner *run.Runner, root string,
	vars, steps []string) error {
	// These paths are outputs of other test modes and may be stale in the caller.
	for i, script := range steps {
		command := run.Command{
			Name: "env",
			Args: []string{"-u", "GANTRY_UPSTREAM_DIR", "-u", "GANTRY_IMAGE",
				"bash", "-euo", "pipefail", "-c", script},
			Dir: root,
			Env: vars,
		}
		if err := runner.Run(ctx, command); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return nil
}

func preSteps(ctx context.Context, runner *run.Runner, root string,
	job *manifest.TestJob, args []string) error {
	// Passing bash after the image would give it to the image's ENTRYPOINT.
	args = append(args, "--entrypoint", "bash", "--", job.Image)
	for i, script := range job.Steps {
		name := "gantry-pre-" + rand.Text()
		if runner.DryRun {
			name = fmt.Sprintf("gantry-pre-dry-run-%d", i+1)
		}
		step := slices.Insert(slices.Clone(args), 1, "--name", name)
		step = append(step, "-euo", "pipefail", "-c", script)
		command := run.Command{Name: "podman", Args: step, Dir: root}
		if err := runContainer(ctx, runner, command, name); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return nil
}

func post(ctx context.Context, runner *run.Runner, root string, env *images.Env,
	recipe *manifest.Recipe, job *manifest.TestJob, vars []string) error {
	ref := env.TestTag(job.Image, recipe.Version)
	if env.Mode != images.ModeSkip {
		command := run.Command{Name: "podman", Args: []string{"pull", "--", ref}, Dir: root}
		if err := runner.Run(ctx, command); err != nil {
			return fmt.Errorf("pull %q: %w", ref, err)
		}
	}
	vars = append(vars, "GANTRY_IMAGE="+ref)
	return runner.Steps(ctx, root, vars, job.Steps)
}
