// Command gantry ensures the release of the AppImages with its ensure-release command.
package main

// cspell:ignore appimage gantry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/release"
)

// runEnsureRelease writes the outputs release_id and release_repo.
func runEnsureRelease(ctx context.Context, _ string) error {
	env, err := images.FromEnv()
	if err != nil || env.Mode == images.ModeSkip {
		return err
	}
	event, err := release.EventFromEnv()
	if err != nil {
		return err
	}
	repo := os.Getenv("GITHUB_REPOSITORY")
	publisher, err := release.NewPublisher(repo, env.DryRun, os.Stderr)
	if err != nil {
		return err
	}
	id, err := publisher.Ensure(ctx, event)
	if err != nil || env.DryRun {
		return err
	}
	return writeOutputs(fmt.Sprintf("release_id=%d", id), "release_repo="+repo)
}

// writeOutputs appends key=value lines to GITHUB_OUTPUT, or prints them without it.
func writeOutputs(lines ...string) error {
	text := strings.Join(lines, "\n") + "\n"
	file := os.Getenv("GITHUB_OUTPUT")
	if file == "" {
		_, err := os.Stdout.WriteString(text)
		return err
	}
	out, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = out.WriteString(text)
	return errors.Join(err, out.Close())
}
