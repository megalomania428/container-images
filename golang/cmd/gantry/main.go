// The gantry command line takes one command name and runs it at the repository root;
// SIGINT and SIGTERM cancel the command.
package main

// cspell:ignore gantry toplevel

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	ci "github.com/megalomania428/go-lib-ci"
)

// command runs with the context stopped by SIGINT or SIGTERM and the repository
// root.
type command struct {
	run  func(ctx context.Context, root string) error
	help string
}

// commands registers every command with one line.
var commands = map[string]command{
	"build":  {runBuild, "build images or a pre-test stage"},
	"check":  {runCheck, "validate every sources/*/build.yaml"},
	"matrix": {runMatrix, "choose the sources and write the matrices of their jobs"},
	"test":   {runTest, "run one test job from a recipe"},

	"push":           {runPush, "publish the images of selected sources"},
	"appimage":       {runAppImage, "build and publish an AppImage"},
	"ensure-release": {runEnsureRelease, "ensure the AppImage release"},
	"test-appimage":  {runTestAppImage, "test an AppImage"},
}

func usage() string {
	var b strings.Builder
	b.WriteString("usage: gantry <command>\n\nCommands:\n")
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		fmt.Fprintf(&b, "  %-10s %s\n", name, commands[name].help)
	}
	return b.String()
}
func main() {
	os.Exit(start())
}
func start() int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return run(ctx, os.Args[1:])
}
func run(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Print(usage())
		return 0
	}
	var cmd command
	ok := len(args) == 1
	if ok {
		cmd, ok = commands[args[0]]
	}
	if !ok {
		fmt.Fprint(os.Stderr, usage())
		return 2
	}
	var err error
	if args[0] == "build" {
		err = checkBuildEnv()
	}
	if err == nil {
		var root string
		root, err = ci.CommandOutput(ctx,
			ci.WithCommand("git", "rev-parse", "--show-toplevel"))
		if err == nil {
			err = cmd.run(ctx, strings.TrimSpace(root))
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "gantry: %v\n", err)
		if failure, ok := err.(*buildError); ok {
			return min(failure.count, 255)
		}
		return 1
	}
	return 0
}
