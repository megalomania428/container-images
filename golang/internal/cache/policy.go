// Package cache selects the registry repositories that Podman can read and write.
package cache

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
)

// The weekly schedule has one day of slack before readers go cold.
const ttl = "192h"

var runID = regexp.MustCompile(`^[1-9][0-9]*$`)

// Flags applies to the main image and stage tests of a cache-enabled container.
func Flags(env *images.Env, recipe *manifest.Recipe, pre bool) ([]string, error) {
	prefix := strings.TrimRight(env.Registry, "/") + "/gantry-cache-v1/" + recipe.Name
	release := prefix + "/release"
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
		id := os.Getenv("GITHUB_RUN_ID")
		if id == "" {
			return nil, nil
		}
		if !runID.MatchString(id) {
			return nil, errors.New("GITHUB_RUN_ID must be a positive decimal run ID")
		}
		return devFlags(env.Target, recipe.Jobs, prefix+"/dev-"+id, release, pre)
	}
	return nil, nil
}

func devFlags(target string, jobs []manifest.TestJob, dev, release string,
	pre bool) ([]string, error) {
	args := []string{"--layers"}
	n := 0
	for _, job := range jobs {
		if job.Stage == "" {
			continue
		}
		n++
		// Parallel writers must not replace one another's cache tags.
		repo := dev + "-pre-" + strconv.Itoa(n)
		if !pre {
			args = append(args, "--cache-from", repo)
		} else if job.Name == target {
			// A cache hit must not stand in for running the tests.
			return []string{"--layers", "--no-cache", "--cache-to", repo}, nil
		}
	}
	if pre {
		return nil, fmt.Errorf("target %q is not a cacheable pre stage", target)
	}
	return append(args, "--cache-from", dev, "--cache-from", release,
		"--cache-to", dev, "--cache-ttl", ttl), nil
}
