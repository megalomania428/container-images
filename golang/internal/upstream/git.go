// Package upstream runs git through go-lib-ci.
package upstream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	ci "github.com/megalomania428/go-lib-ci"
)

func (c *clone) cloneShallow(ctx context.Context) error {
	err := runGit(ctx, "", "clone", "--branch", c.Ref, "--depth",
		strconv.Itoa(c.Depth), "--", c.URL, c.path)
	if err != nil {
		return c.notTag(err)
	}
	// --branch prefers a branch named like the tag, and --depth is ignored for a path.
	return c.fetchTag(ctx)
}

func (c *clone) git(ctx context.Context, args ...string) error {
	return runGit(ctx, c.path, args...)
}

func runGit(ctx context.Context, dir string, args ...string) error {
	err := ci.RunCommand(ctx, ci.WithCommand("git", args...), ci.WithCommandDir(dir),
		ci.WithCommandStdout(os.Stderr))
	if err != nil {
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	return nil
}

// query returns the output of a git command.
func (c *clone) query(ctx context.Context, args ...string) (string, error) {
	return c.output(ctx, os.Stderr, args...)
}

// probe is query for a command whose failure is an answer: it gives nothing then. A git
// that is missing or killed is still an error: it says nothing about the clone.
func (c *clone) probe(ctx context.Context, args ...string) (string, error) {
	out, err := c.output(ctx, io.Discard, args...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.Exited() && ctx.Err() == nil {
		return "", nil
	}
	return out, err
}

// hasCommit tells whether the ref leads to a commit. Only the exit code 1 of git says
// that it does not: a failed check must not pass the choice on to a branch or a SHA.
func (c *clone) hasCommit(ctx context.Context, ref string) (bool, error) {
	_, err := c.output(ctx, os.Stderr, "rev-parse", "-q", "--verify", ref+"^{commit}")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

func (c *clone) output(ctx context.Context, stderr io.Writer, args ...string) (string,
	error) {
	out, err := ci.CommandOutput(ctx, ci.WithCommand("git", args...),
		ci.WithCommandDir(c.path), ci.WithCommandStderr(stderr))
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(out), nil
}
