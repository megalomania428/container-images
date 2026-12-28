// Package main is the gantry command line.
package main

// cspell:ignore commandrun gantry

import (
	"context"
	"fmt"
	"os"

	"github.com/megalomania428/container-images/golang/internal/builder"
	"github.com/megalomania428/container-images/golang/internal/images"
	commandrun "github.com/megalomania428/container-images/golang/internal/run"
	"github.com/megalomania428/container-images/golang/internal/selector"
	"github.com/megalomania428/container-images/golang/internal/upstream"
)

func checkBuildEnv() error {
	return upstream.CheckEnv()
}

func runBuild(ctx context.Context, root string) error {
	env, err := images.FromEnv()
	if err != nil {
		return err
	}
	s := &selector.Selector{Root: root, Env: env, Log: os.Stderr}
	recipes, err := s.Select(ctx)
	if err != nil {
		return err
	}
	b := &builder.Builder{Root: root, Env: env,
		Runner: &commandrun.Runner{DryRun: env.DryRun}}
	failed, err := b.Build(ctx, recipes)
	if failed > 0 {
		return &buildError{count: failed, cause: err}
	}
	return err
}

type buildError struct {
	count int
	cause error
}

func (e *buildError) Error() string {
	return fmt.Sprintf("%d selected source(s) failed:\n%v", e.count, e.cause)
}

func (e *buildError) Unwrap() error { return e.cause }
