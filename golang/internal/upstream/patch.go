// Package upstream applies the patches of a recipe to its clones.
package upstream

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/megalomania428/container-images/golang/internal/manifest"
	ci "github.com/megalomania428/go-lib-ci"
)

// Patch applies the *.patch files of the recipe by name. A patches section without any
// of them is an error, so a typo cannot build an unpatched image.
func Patch(ctx context.Context, root string, r *manifest.Recipe) error {
	if r.Patches == nil {
		return nil
	}
	dir, err := sourcePath(root, r, r.Patches.Dir)
	if err != nil {
		return err
	}
	target, err := sourcePath(root, r, r.Patches.Target)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("patches: %w", err)
	}
	// ApplyPatches of go-lib-ci has no --fuzz and also takes *.diff and hidden files.
	args := []string{"-d", target, "-p1", "--batch", "--forward"}
	if r.Patches.Strict {
		args = append(args, "--fuzz=0")
	}
	applied := 0
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".patch") {
			continue
		}
		file := filepath.Join(dir, name)
		fmt.Fprintln(os.Stderr, "applying", file)
		err := ci.RunCommand(ctx,
			ci.WithCommand("patch", append(args[:len(args):len(args)], "-i", file)...),
			ci.WithCommandStdout(os.Stderr))
		if err != nil {
			return fmt.Errorf("apply %s: %w", file, err)
		}
		applied++
	}
	if applied == 0 {
		return fmt.Errorf("patches: no *.patch in %s", dir)
	}
	return nil
}
