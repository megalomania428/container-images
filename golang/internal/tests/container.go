// Package tests removes the container of an interrupted pre step on its own.
package tests

import (
	"context"
	"errors"
	"os/exec"
	"time"

	"github.com/megalomania428/container-images/golang/internal/run"
)

const (
	// stopGrace is how long a client may take to exit once its context is cancelled.
	stopGrace     = 10 * time.Second
	removeTimeout = 30 * time.Second
	removePause   = 200 * time.Millisecond
)

// runContainer runs a podman run command whose container has a name of its own. A
// cancelled context must not just kill the client: that leaves the container running.
func runContainer(ctx context.Context, runner *run.Runner, command run.Command,
	name string) error {
	if runner.DryRun {
		return runner.Run(ctx, command)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	clientCtx, kill := context.WithCancel(context.WithoutCancel(ctx))
	defer kill()
	done := make(chan error, 1)
	go func() { done <- runner.Run(clientCtx, command) }()
	remove := func() error {
		limit, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
		defer cancel()
		return runner.Run(limit, run.Command{Name: "podman", Dir: command.Dir,
			Args: []string{"rm", "--force", "--ignore", "--time", "0", "--", name}})
	}
	select {
	case err := <-done:
		// A signal to the process group may end the client before ctx is cancelled.
		if ctx.Err() == nil && !signaled(err) {
			return err
		}
		return errors.Join(ctx.Err(), err, remove())
	case <-ctx.Done():
	}
	grace := time.After(stopGrace)
	for {
		// The client may not have created the container yet, so this repeats until it
		// exits; only the error of the last removal matters.
		_ = remove()
		select {
		case err := <-done:
			return errors.Join(ctx.Err(), err, remove())
		case <-grace:
			kill()
		case <-time.After(removePause):
		}
	}
}

func signaled(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == -1
}
