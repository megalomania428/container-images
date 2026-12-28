// Package run starts programs and the steps of tests jobs, or prints them in a dry run.
package run

// cspell:ignore pipefail

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	ci "github.com/megalomania428/go-lib-ci"
)

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// Command is a program to start. Env adds NAME=value entries to the environment and
// is printed in a dry run, so it cannot carry a secret.
type Command struct {
	Name string
	Args []string
	Dir  string
	Env  []string
}

// Runner starts commands. What a dry run has to do for real, like a checkout, goes
// around it.
type Runner struct {
	// DryRun prints every command to Out instead of starting it.
	DryRun bool
	// Out is os.Stdout by default.
	Out io.Writer
}

// Run starts the command with the output streams of gantry.
func (r *Runner) Run(ctx context.Context, c Command) error {
	if r.DryRun {
		return r.print(c)
	}
	return ci.RunCommand(ctx, c.options()...)
}

// Output returns the stdout of the command, or nothing in a dry run.
func (r *Runner) Output(ctx context.Context, c Command) (string, error) {
	if r.DryRun {
		return "", r.print(c)
	}
	return ci.CommandOutput(ctx, c.options()...)
}

// Steps runs the steps of a tests job one by one, each in its own bash at the
// repository root, and stops at the first one that fails.
func (r *Runner) Steps(ctx context.Context, root string, env, steps []string) error {
	for i, step := range steps {
		err := r.Run(ctx, Command{
			Name: "bash",
			Args: []string{"-euo", "pipefail", "-c", step},
			Dir:  root,
			Env:  env,
		})
		if err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return nil
}
func (r *Runner) print(c Command) error {
	out := r.Out
	if out == nil {
		out = os.Stdout
	}
	_, err := fmt.Fprintln(out, c)
	return err
}
func (c Command) options() []ci.CommandOption {
	return []ci.CommandOption{ci.WithCommand(c.Name, c.Args...),
		ci.WithCommandDir(c.Dir), ci.WithCommandEnv(c.Env...)}
}

// String is the command to paste into bash; only an argument with line breaks, as a
// script, takes more than one line.
func (c Command) String() string {
	var words []string
	if len(c.Env) > 0 {
		words = append(append(words, "env"), c.Env...)
	}
	words = append(append(words, c.Name), c.Args...)
	for i, word := range words {
		words[i] = quote(word)
	}
	line := strings.Join(words, " ")
	if c.Dir != "" {
		line = "(cd " + quote(c.Dir) + " && " + line + ")"
	}
	return line
}

// quote makes one bash word.
func quote(word string) string {
	if plainWord.MatchString(word) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
