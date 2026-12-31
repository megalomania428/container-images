// Package cache selects the registry repositories that Podman can read and write.
package cache

import (
	"fmt"
	"os"
	"strings"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
)

// The weekly schedule has one day of slack before readers go cold.
const ttl = "192h"

// Flags applies to the main image and stage tests of a cache-enabled container.
func Flags(env *images.Env, recipe *manifest.Recipe, pre bool) ([]string, error) {
	prefix := strings.TrimRight(env.Registry, "/") + "/gantry-cache-"
	release := prefix + "release"
	switch env.Mode {
	case images.ModeRelease:
		if !pre {
			return []string{"--layers", "--cache-from", release, "--cache-to", release,
				"--cache-ttl", ttl}, nil
		}
	case images.ModeSchedule:
		if pre {
			return []string{"--no-cache"}, nil
		}
		return []string{"--layers", "--no-cache", "--cache-to", release}, nil
	case images.ModeDev:
		if os.Getenv("GITHUB_ACTIONS") != "true" {
			return nil, nil
		}
		dev := prefix + "devel"
		if pre {
			job, err := recipe.Job(env.Target)
			if err != nil || job.Stage == "" {
				return nil, fmt.Errorf("target %q is not a cacheable pre stage", env.Target)
			}
			// A cache hit must not stand in for running the tests.
			return []string{"--layers", "--no-cache", "--cache-to", dev}, nil
		}
		return []string{"--layers", "--cache-from", dev, "--cache-from", release,
			"--cache-to", dev, "--cache-ttl", ttl}, nil
	}
	return nil, nil
}
