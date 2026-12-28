// Command gantry packs and publishes an AppImage with its appimage command.
package main

// cspell:ignore appimage gantry

import (
	"context"
	"os"

	"github.com/megalomania428/container-images/golang/internal/appimage"
	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/release"
	runner "github.com/megalomania428/container-images/golang/internal/run"
)

// runAppImage writes the output appimage_asset after a real upload.
func runAppImage(ctx context.Context, root string) error {
	env, err := images.FromEnv()
	if err != nil {
		return err
	}
	recipe, err := appimage.Load(root, env.Source, manifest.WithAppImage())
	if err != nil {
		return err
	}
	// Everything the publication needs is checked before the long build.
	skip := env.Mode == images.ModeSkip
	var publisher *release.Publisher
	var id int64
	var name string
	if !skip {
		event, err := release.EventFromEnv()
		if err != nil {
			return err
		}
		repo := os.Getenv("GITHUB_REPOSITORY")
		if publisher, err = release.NewPublisher(repo, env.DryRun, os.Stderr); err != nil {
			return err
		}
		if id, err = release.IDFromEnv(repo, env.DryRun); err != nil {
			return err
		}
		if name, err = release.AssetName(recipe, event.Draft); err != nil {
			return err
		}
	}
	path, err := appimage.Build(ctx, root, recipe, env,
		&runner.Runner{DryRun: env.DryRun, Out: os.Stderr})
	if err != nil || skip {
		return err
	}
	if err := publisher.Upload(ctx, id, path, name); err != nil || env.DryRun {
		return err
	}
	return writeOutputs("appimage_asset=" + name)
}
