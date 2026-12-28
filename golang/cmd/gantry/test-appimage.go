// Command gantry tests an AppImage with its test-appimage command.
package main

// cspell:ignore appimage gantry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/megalomania428/container-images/golang/internal/appimage"
	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/release"
	runner "github.com/megalomania428/container-images/golang/internal/run"
)

// runTestAppImage takes the AppImage of the draft, or the local one in the skip mode.
func runTestAppImage(ctx context.Context, root string) error {
	env, err := images.FromEnv()
	if err != nil {
		return err
	}
	recipe, err := appimage.Load(root, env.Source)
	if err != nil {
		return err
	}
	job, err := recipe.Job(env.Target)
	if err != nil {
		return err
	}
	if !job.AppImage {
		return fmt.Errorf("GANTRY_TARGET %q: the job tests no AppImage", env.Target)
	}
	path := appimage.OutputPath(root, recipe)
	if env.Mode != images.ModeSkip {
		path, err = fetchAppImage(ctx, recipe, env, filepath.Dir(path))
		if err != nil {
			return err
		}
	}
	return release.Test(ctx, root, path, recipe, job, env,
		&runner.Runner{DryRun: env.DryRun, Out: os.Stderr})
}

func fetchAppImage(ctx context.Context, recipe *manifest.Recipe, env *images.Env,
	dir string) (string, error) {
	event, err := release.EventFromEnv()
	if err != nil {
		return "", err
	}
	if !event.Draft {
		return "", errors.New("only the draft of a pull request, a schedule or a push " +
			"to master is tested")
	}
	repo := os.Getenv("GITHUB_REPOSITORY")
	publisher, err := release.NewPublisher(repo, env.DryRun, os.Stderr)
	if err != nil {
		return "", err
	}
	id, err := release.IDFromEnv(repo, env.DryRun)
	if err != nil {
		return "", err
	}
	name, err := release.TestAssetName(recipe, env.DryRun)
	if err != nil {
		return "", err
	}
	return publisher.Fetch(ctx, id, name, dir)
}
