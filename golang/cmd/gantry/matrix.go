// Command gantry writes the matrices of the workflow jobs with its matrix command.
package main

// cspell:ignore appimages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/selector"
)

// runMatrix writes the outputs containers, has_containers, appimages and has_appimages.
func runMatrix(ctx context.Context, root string) error {
	env, err := images.FromEnv()
	if err != nil {
		return err
	}
	s := &selector.Selector{Root: root, Env: env, Log: os.Stderr}
	recipes, err := s.Select(ctx)
	if err != nil {
		return err
	}
	// A push to master or a tag comes after the pull request that has run the tests.
	event := os.Getenv("GITHUB_EVENT_NAME")
	m := selector.NewMatrices(recipes, event == "pull_request" || event == "schedule")
	file := os.Getenv("GITHUB_OUTPUT")
	if file == "" {
		return writeMatrices(os.Stdout, m)
	}
	out, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return errors.Join(writeMatrices(out, m), out.Close())
}
func writeMatrices(w io.Writer, m selector.Matrices) error {
	containers, err := json.Marshal(m.Containers)
	if err != nil {
		return err
	}
	appImages, err := json.Marshal(m.AppImages)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w,
		"containers=%s\nhas_containers=%t\nappimages=%s\nhas_appimages=%t\n",
		containers, len(m.Containers.Include) > 0,
		appImages, len(m.AppImages.Include) > 0)
	return err
}
