// Package appimage packs the AppImage of a source in a podman container.
package appimage

// cspell:ignore appimage pyenv

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/run"
	ci "github.com/megalomania428/go-lib-ci"
)

var sourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

// Load reads the recipe of a source that packs an AppImage. The name is checked first,
// as it becomes a part of the paths that are read.
func Load(root, source string, opts ...manifest.Option) (*manifest.Recipe, error) {
	if !sourceName.MatchString(source) {
		return nil, fmt.Errorf("GANTRY_SOURCE %q: expected a source like ansible-06",
			source)
	}
	recipe, err := manifest.Load(root, source, opts...)
	if err != nil {
		return nil, err
	}
	if recipe.AppImage == nil {
		return nil, fmt.Errorf("sources/%s: the recipe builds no AppImage", source)
	}
	return recipe, nil
}

// OutputPath is where the packer writes the AppImage.
func OutputPath(root string, recipe *manifest.Recipe) string {
	return filepath.Join(root, "appimage-output",
		recipe.Name+"-"+recipe.Version+".AppImage")
}

// Build runs the packer and returns the path of the new AppImage. A dry run only
// prints the command and touches no file.
func Build(ctx context.Context, root string, recipe *manifest.Recipe, env *images.Env,
	runner *run.Runner) (string, error) {
	path := OutputPath(root, recipe)
	args := []string{"run", "--log-driver=none", "--rm"}
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		// The build in this job already owns the tag, even for a registry ref.
		args = append(args, "--pull=never")
	}
	args = append(args, "--device", "/dev/fuse", "--cap-add", "SYS_ADMIN",
		"-v", root+":/workspace:ro", "-v", filepath.Dir(path)+":/output:z",
		"--workdir", "/workspace", "-e", "GANTRY_SOURCE="+recipe.Name,
		"-e", "GANTRY_VERSION="+recipe.Version,
		"-e", "GANTRY_PYENV_VERSION="+cmp.Or(recipe.Python, env.PyenvVersion),
		recipe.AppImage.Image, "bash", "/workspace/_shared/install/"+recipe.AppImage.Script)
	if runner.DryRun {
		return path, runner.Run(ctx, run.Command{Name: "podman", Args: args, Dir: root})
	}
	if err := prepareOutput(path); err != nil {
		return "", err
	}
	// The packer prints to stdout, which belongs to the outputs of the command.
	err := ci.RunCommand(ctx, ci.WithCommand("podman", args...), ci.WithCommandDir(root),
		ci.WithCommandStdout(os.Stderr))
	if err != nil {
		return "", fmt.Errorf("build the AppImage of %s: %w", recipe.Name, err)
	}
	return path, checkOutput(path)
}

// prepareOutput makes the directory and removes the file of an earlier run, which
// would pass for the result of this one.
func prepareOutput(path string) error {
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: not a directory", dir)
	}
	info, err = os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return fmt.Errorf("%s: not a regular file", path)
	}
	return os.Remove(path)
}

func checkOutput(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("the packer made no AppImage: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("%s: the packer made no non-empty regular file", path)
	}
	return nil
}
