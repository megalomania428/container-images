// Package builder prepares a recipe's context and builds its images or a test stage.
package builder

// cspell:ignore appimage gantry pyenv

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/megalomania428/container-images/golang/internal/assets"
	"github.com/megalomania428/container-images/golang/internal/cache"
	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/run"
	"github.com/megalomania428/container-images/golang/internal/upstream"
)

// Builder prepares contexts below Root; Env controls variants and tags and Runner
// starts or prints podman. The same runner is used for dependencies.
type Builder struct {
	Root   string
	Env    *images.Env
	Runner *run.Runner
}

// Build visits the selected sources in order. A failure counts once per selected
// source, even if it happens in that source's dependency chain.
func (b *Builder) Build(ctx context.Context, selected []*manifest.Recipe) (int, error) {
	target := b.Env.Target
	pre := target == "pre" || strings.HasPrefix(target, "pre-")
	if !pre && target != "" && target != "build" {
		return 0, fmt.Errorf("target %q is not a build target; use gantry test", target)
	}
	var failures []error
	for _, recipe := range selected {
		if ctx.Err() != nil {
			break
		}
		if err := b.buildSelected(ctx, recipe, pre); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", recipe.Name, err))
		}
	}
	return len(failures), errors.Join(errors.Join(failures...), ctx.Err())
}

func (b *Builder) buildSelected(ctx context.Context, r *manifest.Recipe, pre bool) error {
	if b.Env.AppImage && r.AppImage != nil {
		var err error
		r, err = manifest.Load(b.Root, r.Name, manifest.WithAppImage())
		if err != nil {
			return err
		}
	}
	s := selection{pre: pre, local: pre, stage: r.Stage, python: b.Env.PyenvVersion}
	if pre {
		job, err := r.Job(b.Env.Target)
		if err != nil {
			return err
		}
		if job.Stage == "" {
			return fmt.Errorf("target %q has steps; use gantry test", b.Env.Target)
		}
		s.stage = job.Stage
	}
	return b.build(ctx, r, s)
}

type selection struct {
	pre        bool
	local      bool
	dependency bool
	stage      string
	python     string
}

func (b *Builder) build(ctx context.Context, r *manifest.Recipe, s selection) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	python := cmp.Or(r.Python, s.python)
	c, err := b.prepare(ctx, r, python, s.dependency)
	if err != nil {
		return err
	}
	for _, name := range r.Depends {
		if err := b.buildDependency(ctx, name, python, s.local); err != nil {
			return fmt.Errorf("depends %s: %w", name, err)
		}
	}
	return b.buildImages(ctx, r, c, s, python)
}

func (b *Builder) buildDependency(ctx context.Context, name, python string,
	local bool) error {
	r, err := manifest.Load(b.Root, name)
	if err != nil {
		return err
	}
	return b.build(ctx, r, selection{local: local, dependency: true, stage: r.Stage,
		python: python})
}

func (b *Builder) prepare(ctx context.Context, r *manifest.Recipe, python string,
	dependency bool) (*assets.Context, error) {
	if err := upstream.CheckBeforeStage(ctx, b.Root, r); err != nil {
		return nil, err
	}
	c := assets.New(b.Root, r)
	var stdout io.Writer = os.Stdout
	if b.Runner.DryRun {
		stdout = os.Stderr
	}
	env := []string{"GANTRY_PYENV_VERSION=" + python}
	if dependency {
		env = append(env, "GANTRY_APPIMAGE=0", "GANTRY_TARGET=build")
	}
	if err := c.StageWith(ctx, stdout, env); err != nil {
		return nil, err
	}
	if err := upstream.Checkout(ctx, b.Root, r); err != nil {
		return nil, err
	}
	if err := c.GitConfig(); err != nil {
		return nil, err
	}
	if err := c.Fill(ctx); err != nil {
		return nil, err
	}
	if err := upstream.Patch(ctx, b.Root, r); err != nil {
		return nil, err
	}
	if err := c.Finish(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func (b *Builder) buildImages(ctx context.Context, r *manifest.Recipe, c *assets.Context,
	s selection, python string) error {
	base, extra := buildArgs(r, python, c.File())
	image := r.ImageName()
	var tags []string
	if !s.pre {
		tags = b.buildTags(image, r.Version, s.local)
	}
	var flags []string
	if r.RegistryCache && !s.dependency && !b.Env.AppImage {
		var err error
		flags, err = cache.Flags(b.Env, r, s.pre)
		if err != nil {
			return err
		}
	}
	if err := b.podman(ctx, image, s.stage, c.Dir(), base, tags, extra,
		flags...); err != nil {
		return err
	}
	if s.pre {
		return nil
	}
	for _, additional := range r.ExtraImages {
		tags = b.buildTags(additional.Name, r.Version, s.local)
		if err := b.podman(ctx, additional.Name, additional.Stage, c.Dir(), base, tags,
			extra); err != nil {
			return err
		}
	}
	return nil
}

func (b *Builder) buildTags(image, version string, local bool) []string {
	if local {
		return []string{images.LocalTag(image)}
	}
	return b.Env.BuildTags(image, version)
}

func (b *Builder) podman(ctx context.Context, image, stage, dir string,
	base, tags, extra []string, cacheFlags ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	args := buildCommand(append(base, cacheFlags...), tags, stage, extra, dir)
	var err error
	if i := slices.Index(cacheFlags, "--cache-to"); i >= 0 && !b.Runner.DryRun {
		err = cache.Build(ctx, b.Root, args, len(base)+i, os.Stderr)
	} else {
		err = b.Runner.Run(ctx, run.Command{Name: "podman", Dir: b.Root, Args: args})
	}
	if err != nil {
		return fmt.Errorf("build image %s: %w", image, err)
	}
	return nil
}
