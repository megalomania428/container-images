// Package cache runs Podman builds with registry cache and retries refused cache writes.
package cache

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"

	ci "github.com/megalomania428/go-lib-ci"
)

// Build retries a failed Podman cache export without the --cache-to pair at cacheTo.
func Build(ctx context.Context, dir string, args []string, cacheTo int,
	stderr io.Writer) error {
	var diagnostic lastLine
	run := func(argv []string, output io.Writer) error {
		return ci.RunCommand(ctx, ci.WithCommand("podman", argv...), ci.WithCommandDir(dir),
			ci.WithCommandStderr(output))
	}
	err := run(args, io.MultiWriter(stderr, &diagnostic))
	var exit *exec.ExitError
	repo := args[cacheTo+1]
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 125 ||
		!pushFailed(diagnostic.line(), repo) {
		return err
	}
	separator := ""
	if diagnostic.unterminated {
		separator = "\n"
	}
	if _, warningErr := fmt.Fprintf(stderr,
		"%s"+"gantry: warning: cache write to %s failed; retrying build without --cache-to\n",
		separator, repo); warningErr != nil {
		return errors.Join(err, warningErr)
	}
	// Cold retries rebuild all layers so pre tests and scheduled installs still run.
	retry := slices.Delete(slices.Clone(args), cacheTo, cacheTo+2)
	if retryErr := run(retry, stderr); retryErr != nil {
		return errors.Join(err, fmt.Errorf("retry without cache write: %w", retryErr))
	}
	return nil
}

// Podman 5.4.2 and 6.2.1 report this diagnostic, but it is not a CLI contract.
const pushError = "Error: failed pushing cache to "

func pushFailed(line, repo string) bool {
	host, path, ok := strings.Cut(repo, "/")
	if !ok {
		return false
	}
	tail, ok := strings.CutPrefix(line, fmt.Sprintf(`%s{{{%q %q} "`, pushError, host, path))
	if !ok {
		return false
	}
	key, _, ok := strings.Cut(tail, `"} %!q(bool=false)}: `)
	if !ok || len(key) != 64 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// Store only the prefix of each line; a registry can return a long error body.
const lineLimit = 512

type lastLine struct {
	current, last []byte
	unterminated  bool
}

func (w *lastLine) Write(p []byte) (int, error) {
	n := len(p)
	if n > 0 {
		w.unterminated = p[n-1] != '\n'
	}
	for len(p) > 0 {
		line, rest, complete := bytes.Cut(p, []byte{'\n'})
		w.current = append(w.current, line[:min(len(line), lineLimit-len(w.current))]...)
		if complete {
			w.finish()
		}
		p = rest
	}
	return n, nil
}

func (w *lastLine) finish() {
	if len(bytes.TrimSpace(w.current)) > 0 || len(w.current) == lineLimit {
		w.last, w.current = w.current, w.last
	}
	w.current = w.current[:0]
}

func (w *lastLine) line() string {
	w.finish()
	return string(w.last)
}
