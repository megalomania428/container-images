// Package tests mounts the checkouts that a pre container would not reach otherwise.
package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/megalomania428/container-images/golang/internal/manifest"
)

// externalMounts returns the volumes of the declared checkouts that the mount of root
// does not reach, as below a _shared that links to a directory elsewhere.
func externalMounts(root, sourceDir string, recipe *manifest.Recipe) ([]string, error) {
	checkouts := slices.Clone(recipe.Upstream)
	if recipe.Profile != nil {
		checkouts = append(checkouts, *recipe.Profile)
	}
	var mounts []string
	for _, checkout := range checkouts {
		dir := filepath.Join(sourceDir, checkout.Dir)
		// It also rejects a loop of links before the walk below.
		physical, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, err
		}
		target, outside, err := containerPath(root, dir)
		if err != nil {
			return nil, err
		}
		if outside {
			mounts = append(mounts, physical+":"+target)
		}
	}
	slices.Sort(mounts)
	return slices.Compact(mounts), nil
}

// containerPath follows the links of dir as a container with only root mounted would.
// Once they leave root, it returns the path the container looks for, which is not the
// physical one when there are more links outside.
func containerPath(root, dir string) (path string, outside bool, err error) {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return "", false, err
	}
	rest := strings.Split(rel, string(filepath.Separator))
	current := root
	for len(rest) > 0 {
		next := filepath.Join(current, rest[0])
		rest = rest[1:]
		if !within(root, next) {
			// An absolute link or ".." may pass above root on the way back into it.
			if within(next, root) {
				current = next
				continue
			}
			return filepath.Join(append([]string{next}, rest...)...), true, nil
		}
		info, err := os.Lstat(next)
		if err != nil {
			return "", false, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			current = next
			continue
		}
		link, err := os.Readlink(next)
		if err != nil {
			return "", false, err
		}
		if filepath.IsAbs(link) {
			current = string(filepath.Separator)
		}
		rest = append(strings.Split(link, string(filepath.Separator)), rest...)
	}
	return current, false, nil
}

func within(base, path string) bool {
	rel, err := filepath.Rel(base, path)
	return err == nil && filepath.IsLocal(rel)
}
