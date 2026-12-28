// Command gantry publishes the images of the selected sources with its push command.
package main

// cspell:ignore gantry

import (
	"context"
	"os"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/push"
	runner "github.com/megalomania428/container-images/golang/internal/run"
)

func runPush(ctx context.Context, root string) error {
	env, err := images.FromEnv()
	if err != nil {
		return err
	}
	return push.Publish(ctx, root, env, &runner.Runner{DryRun: env.DryRun, Out: os.Stderr})
}
