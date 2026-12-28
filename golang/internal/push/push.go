// Package push publishes the images of the selected sources.
package push

// cspell:ignore appimage

import (
	"context"
	"fmt"
	"os"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/run"
	"github.com/megalomania428/container-images/golang/internal/selector"
)

// Publish pushes the images of the selected sources, the main one before the extra
// ones, and removes their tags. It stops at the first failure.
func Publish(ctx context.Context, root string, env *images.Env,
	runner *run.Runner) error {
	s := &selector.Selector{Root: root, Env: env, Log: os.Stderr}
	recipes, err := s.Select(ctx)
	if err != nil {
		return err
	}
	for _, r := range recipes {
		if !*r.Container {
			fmt.Fprintf(os.Stderr,
				"skipping [%s]: container: false, only its AppImage is published\n", r.Name)
			continue
		}
		names := []string{r.ImageName()}
		for _, extra := range r.ExtraImages {
			names = append(names, extra.Name)
		}
		for _, name := range names {
			if err := publish(ctx, root, env, runner, name, r.Version); err != nil {
				return fmt.Errorf("push %s: %w", name, err)
			}
		}
	}
	return nil
}

func publish(ctx context.Context, root string, env *images.Env, runner *run.Runner,
	image, version string) error {
	tags := env.PushTags(image, version)
	if len(tags) == 0 {
		return nil
	}
	podman := func(args ...string) error {
		return runner.Run(ctx, run.Command{Name: "podman", Args: args, Dir: root})
	}
	for _, tag := range tags {
		if err := podman("push", tag); err != nil {
			return err
		}
	}
	// The first build tag is the local one, which stays.
	remove := []string{"image", "rm", "-f"}
	return podman(append(remove, env.BuildTags(image, version)[1:]...)...)
}
