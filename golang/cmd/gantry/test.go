// Command gantry runs one test job of a recipe with its test command.
package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/tests"
)

func runTest(ctx context.Context, root string) error {
	env, err := images.FromEnv()
	if err != nil {
		return err
	}
	if env.AppImage {
		return errors.New("gantry test requires GANTRY_APPIMAGE to be unset or 0; " +
			"use gantry test-appimage to test an AppImage")
	}
	switch env.Target {
	case "":
		return errors.New("GANTRY_TARGET is required for gantry test")
	case "build":
		return errors.New("GANTRY_TARGET=build requires gantry build")
	}
	if env.Source == "" {
		return errors.New("GANTRY_SOURCE is required for gantry test")
	}
	// Load opens the recipe before validating its name.
	names, err := manifest.Names(root)
	if err != nil {
		return fmt.Errorf("list sources: %w", err)
	}
	if !slices.Contains(names, env.Source) {
		return fmt.Errorf("GANTRY_SOURCE %q: no recipe", env.Source)
	}
	recipe, err := manifest.Load(root, env.Source)
	if err != nil {
		return err
	}
	return tests.Run(ctx, root, env, recipe)
}
