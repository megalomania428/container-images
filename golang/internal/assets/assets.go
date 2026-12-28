// Package assets stages the assets of a recipe and prepares its build context.
package assets

// cspell:ignore gantry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	ci "github.com/megalomania428/go-lib-ci"

	"github.com/megalomania428/container-images/golang/internal/manifest"
)

// Context prepares the build context of one recipe. The caller runs its stages in the
// order of manifest.Recipe: Stage, the checkouts, GitConfig, Fill, the patches, Finish.
// All of them work for real in a dry run too.
type Context struct {
	root   string
	base   string
	recipe *manifest.Recipe
}

// New returns the context of the recipe in the repository root.
func New(root string, r *manifest.Recipe) *Context {
	return &Context{root: root, base: path.Join("sources", r.Name), recipe: r}
}

// Dir is the podman build context relative to the repository root.
func (c *Context) Dir() string {
	return path.Join(c.base, c.recipe.Context)
}

// File is the --file argument relative to the repository root, empty when the recipe
// has none.
func (c *Context) File() string {
	if c.recipe.File == "" {
		return ""
	}
	return path.Join(c.base, c.recipe.File)
}

// Stage copies the assets into an emptied _shared and runs the prepare scripts at the
// repository root with GANTRY_SOURCE. A recipe without assets keeps its _shared, and
// with it the clones and downloads of the previous build.
func (c *Context) Stage(ctx context.Context) error {
	return c.StageWith(ctx, os.Stdout, nil)
}

// StageWith sets the prepare script's stdout and adds environment overrides for this
// build only. In a dry run stdout belongs to the printed podman commands.
func (c *Context) StageWith(ctx context.Context, stdout io.Writer, env []string) error {
	info, err := os.Stat(filepath.Join(c.root, c.base))
	if err != nil {
		return fmt.Errorf("%s: %w", c.base, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: not a directory", c.base)
	}
	if len(c.recipe.Assets) > 0 {
		err := c.with(true, func(t *tree) error {
			for _, a := range c.recipe.Assets {
				if err := t.asset(ctx, a); err != nil {
					return fmt.Errorf("asset %s: %w", a.Source, err)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	for _, script := range c.recipe.Prepare {
		vars := append([]string{"GANTRY_SOURCE=" + c.recipe.Name}, env...)
		err := ci.RunCommand(ctx,
			ci.WithCommand(filepath.Join(c.root, c.base, script)), ci.WithCommandDir(c.root),
			ci.WithCommandEnv(vars...), ci.WithCommandStdout(stdout))
		if err != nil {
			return fmt.Errorf("%s: prepare: %w", c.base, err)
		}
	}
	return nil
}

// GitConfig replaces .git/config in the clone of the profile.
func (c *Context) GitConfig() error {
	p := c.recipe.Profile
	if p == nil {
		return nil
	}
	return c.with(false, func(t *tree) error {
		config := path.Join(inShared(p.Dir), ".git/config")
		if err := t.copyFile(t.repo, path.Clean(p.GitConfig), config); err != nil {
			return fmt.Errorf("profile: %w", err)
		}
		return nil
	})
}

// Fill does what precedes the patches: downloads, extract, files and copy.
func (c *Context) Fill(ctx context.Context) error {
	r, copies := c.recipe, c.copies(false)
	if len(r.Downloads)+len(r.Extract)+len(r.Files)+len(copies) == 0 {
		return nil
	}
	return c.with(false, func(t *tree) error {
		for _, d := range r.Downloads {
			if err := t.download(ctx, d); err != nil {
				return fmt.Errorf("download %s: %w", d.Dest, err)
			}
		}
		for _, e := range r.Extract {
			if err := t.extract(ctx, e); err != nil {
				return fmt.Errorf("extract %s: %w", e.Archive, err)
			}
		}
		for _, f := range r.Files {
			if err := t.write(f); err != nil {
				return fmt.Errorf("file %s: %w", f.Path, err)
			}
		}
		return t.copyAll(ctx, copies)
	})
}

// Finish does the copies that follow the patches and checks that the build context
// and its Dockerfile exist: a dry run has no podman to report them.
func (c *Context) Finish(ctx context.Context) error {
	if copies := c.copies(true); len(copies) > 0 {
		err := c.with(false, func(t *tree) error { return t.copyAll(ctx, copies) })
		if err != nil {
			return err
		}
	}
	info, err := os.Stat(filepath.Join(c.root, c.Dir()))
	if err != nil {
		return fmt.Errorf("%s: context: %w", c.base, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: context: %s is not a directory", c.base, c.Dir())
	}
	if c.recipe.File == "" {
		return nil
	}
	info, err = os.Stat(filepath.Join(c.root, c.File()))
	if err != nil {
		return fmt.Errorf("%s: file: %w", c.base, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s: file: %s is a directory", c.base, c.File())
	}
	return nil
}
func (c *Context) copies(afterPatches bool) []manifest.Copy {
	var out []manifest.Copy
	for _, item := range c.recipe.Copy {
		if item.AfterPatches == afterPatches {
			out = append(out, item)
		}
	}
	return out
}

// with opens the directories for do; clean empties _shared first.
func (c *Context) with(clean bool, do func(*tree) error) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", c.base, err)
		}
	}()
	repo, err := os.OpenRoot(c.root)
	if err != nil {
		return err
	}
	defer func() { _ = repo.Close() }()
	dir := path.Join(c.base, "_shared")
	if clean {
		if err := repo.RemoveAll(dir); err != nil {
			return err
		}
	}
	if err := repo.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	shared, err := repo.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = shared.Close() }()
	return do(&tree{base: c.base, root: c.root, repo: repo, shared: shared})
}
