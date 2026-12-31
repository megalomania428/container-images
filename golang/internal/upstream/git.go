// Package upstream runs git through go-lib-ci.
package upstream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	ci "github.com/megalomania428/go-lib-ci"
)

// retryBackoff keeps the defaults of go-lib-ci. Tests shorten it.
var retryBackoff ci.BackoffOptions

// lsRemoteTimeout limits git ls-remote: the speed guard of git does not work until a
// connection exists. Tests shorten it.
var lsRemoteTimeout = 30 * time.Second

// errNoAnswer marks a git ls-remote killed at its limit, which is worth a retry.
var errNoAnswer = errors.New("no answer")

// pipeWaitDelay limits the wait for stderr held open by children of a finished git, like
// sessionWaitDelay of go-lib-ci. Tests shorten it.
var pipeWaitDelay = 5 * time.Second

// remoteEnv repeats what ci.GitClone sets for its own commands: go-lib-ci does not export
// the limits of a stalled transfer.
var remoteEnv = []string{"GIT_TERMINAL_PROMPT=0", "GIT_HTTP_LOW_SPEED_LIMIT=1024",
	"GIT_HTTP_LOW_SPEED_TIME=60"}

func (c *clone) cloneShallow(ctx context.Context) error {
	// GitClone passes the stdout of git on, and a dry run prints its commands there. git
	// clone and its hooks write to stderr alone.
	err := ci.GitClone(ctx, ci.WithGitURL(c.URL), ci.WithGitRef(c.Ref),
		ci.WithGitDir(c.path), ci.WithGitDepth(c.Depth), ci.WithGitBackoff(retryBackoff))
	if err != nil {
		return c.notTag(err)
	}
	// --branch prefers a branch named like the tag, and --depth is ignored for a path.
	return c.fetchTag(ctx)
}

// retry repeats a git command that talks to a remote. The attempt tells whether its
// failure is final.
func (c *clone) retry(ctx context.Context, command string,
	attempt func(context.Context) (bool, error)) error {
	var final error
	err := ci.Retry(ctx, ci.RetryOptions{
		Name: "git " + command + " " + c.Ref, BackoffOptions: retryBackoff,
	}, func(ctx context.Context) error {
		stop, err := attempt(ctx)
		// Children of a killed git may still write to the clone.
		var exit *exec.ExitError
		if err != nil && !errors.Is(err, errNoAnswer) &&
			(stop || !errors.As(err, &exit) || !exit.Exited()) {
			// Retry has no public way to stop at an error.
			final = err
			return nil
		}
		return err
	})
	if final != nil {
		return final
	}
	return err
}

// checkTag fails without the tag in origin and tells whether that is the reason: git
// fetch exits with the same code for a missing tag and for a network failure.
func (c *clone) checkTag(ctx context.Context) (bool, error) {
	err := lsRemote(ctx, c.path, nil, "--exit-code", "--tags", "origin", "refs/tags/"+c.Ref)
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 2, err
}

// lsRemote asks a remote for an answer within lsRemoteTimeout, ahead of a command that
// has no such limit. The list of refs is dropped.
func lsRemote(ctx context.Context, dir string, env []string, args ...string) error {
	// A file, unlike a writer, does not keep RunCommand waiting for the children of a
	// killed git.
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer func() { _ = null.Close() }()
	limit := lsRemoteTimeout
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err = runGit(limited, dir, append([]string{"ls-remote"}, args...),
		ci.WithCommandStdout(null), ci.WithCommandEnv(env...))
	var exit *exec.ExitError
	if err != nil && ctx.Err() == nil && limited.Err() != nil &&
		(!errors.As(err, &exit) || !exit.Exited()) {
		return fmt.Errorf("git ls-remote: %w in %s", errNoAnswer, limit)
	}
	return err
}

// updateSubmodules takes a commit that the server does not have for a final failure.
func (c *clone) updateSubmodules(ctx context.Context) error {
	args := append([]string{"submodule", "update", "--init", "--"}, c.Submodules...)
	return c.retry(ctx, "submodule update", func(ctx context.Context) (bool, error) {
		reader, writer, err := os.Pipe()
		if err != nil {
			return true, err
		}
		var stderr bytes.Buffer
		copied := make(chan struct{})
		go func() {
			defer close(copied)
			// A child of a killed git that writes past the read deadline must not block.
			defer func() { _ = reader.Close() }()
			// The buffer comes first: a failed write to stderr loses no output.
			_, _ = io.Copy(io.MultiWriter(&stderr, os.Stderr), reader)
			// What such a failure left in the pipe goes to the buffer alone.
			_, _ = io.Copy(&stderr, reader)
		}()
		// Unlike a writer, a file lets RunCommand return while a child of a killed git
		// still holds stderr.
		err = runGit(ctx, c.path, args, ci.WithCommandStderr(writer))
		_ = writer.Close()
		// It fails only when the copy is over and has closed the reader.
		_ = reader.SetReadDeadline(time.Now().Add(pipeWaitDelay))
		<-copied
		return strings.Contains(stderr.String(), "not our ref"), err
	})
}

func (c *clone) git(ctx context.Context, args ...string) error {
	return runGit(ctx, c.path, args)
}

// runGit runs git with its output on stderr, unless the options say otherwise.
func runGit(ctx context.Context, dir string, args []string,
	options ...ci.CommandOption) error {
	err := ci.RunCommand(ctx, append([]ci.CommandOption{
		ci.WithCommand("git", args...), ci.WithCommandDir(dir),
		ci.WithCommandStdout(os.Stderr), ci.WithCommandStderr(os.Stderr),
		ci.WithCommandEnv(remoteEnv...),
	}, options...)...)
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
