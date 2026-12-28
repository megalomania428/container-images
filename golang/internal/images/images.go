// Package images reads the GANTRY_* variables and names the tags of the images.
package images

// cspell:ignore appimage pyenv

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	ci "github.com/megalomania428/go-lib-ci"
)

// DefaultRegistry is GANTRY_REGISTRY when it is not set.
const DefaultRegistry = "ghcr.io/megalomania428"

// devVersion replaces the version of the recipe in the tags of the dev and skip modes.
const devVersion = "999"

// Mode is GANTRY_MODE; it is empty in a manual run, which tags as a release.
type Mode string

// Publication modes. Dev publishes under version 999 and a tag of its own, skip builds
// the same tags and publishes nothing.
const (
	ModeRelease  Mode = "release"
	ModeSchedule Mode = "schedule"
	ModeDev      Mode = "dev"
	ModeSkip     Mode = "skip"
)

var (
	suffixValue = regexp.MustCompile(`^[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*$`)
	leadingZero = regexp.MustCompile(`^0[0-9]+$`)
	targetValue = regexp.MustCompile(`^(build|(pre|post)(-[a-z0-9][a-z0-9_-]*)?)$`)
)

// Env holds the checked GANTRY_* variables.
type Env struct {
	// Sources is GANTRY_SOURCES, the sources picked by hand.
	Sources string
	// Source is GANTRY_SOURCE, the only source of a command that takes one.
	Source string
	// Diff is GANTRY_DIFF, the changed files instead of git diff.
	Diff string
	// DefaultBranch is GANTRY_DEFAULT_BRANCH, master by default.
	DefaultBranch string
	// Target is GANTRY_TARGET: build or the name of a tests job.
	Target string
	// Mode and VersionSuffix are GANTRY_MODE and GANTRY_VERSION_SUFFIX, set together.
	Mode          Mode
	VersionSuffix string
	// Registry is GANTRY_REGISTRY.
	Registry string
	// PyenvVersion is GANTRY_PYENV_VERSION; python of a recipe overrides it.
	PyenvVersion string
	// Date is GANTRY_DATE as YYYYMMDD, the local date by default. The jobs of one run
	// share it, or a tests job started on the next day looks for a missing tag.
	Date string
	// AppImage is GANTRY_APPIMAGE=1: build the image that packs the AppImage.
	AppImage bool
	// DryRun is GANTRY_DRY_RUN=1: print the podman commands and everything that writes
	// outside instead of running them. The build context is still prepared for real.
	DryRun bool
}

// Registry is GANTRY_REGISTRY, DefaultRegistry when it is empty.
func Registry() string {
	return ci.EnvDefault("GANTRY_REGISTRY", DefaultRegistry)
}

// FromEnv reads and checks the variables.
func FromEnv() (*Env, error) {
	e := &Env{
		Sources:       os.Getenv("GANTRY_SOURCES"),
		Source:        os.Getenv("GANTRY_SOURCE"),
		Diff:          os.Getenv("GANTRY_DIFF"),
		DefaultBranch: ci.EnvDefault("GANTRY_DEFAULT_BRANCH", "master"),
		Target:        os.Getenv("GANTRY_TARGET"),
		Mode:          Mode(os.Getenv("GANTRY_MODE")),
		VersionSuffix: os.Getenv("GANTRY_VERSION_SUFFIX"),
		Registry:      Registry(),
		PyenvVersion:  ci.EnvDefault("GANTRY_PYENV_VERSION", "3.11.17"),
		Date:          ci.EnvDefault("GANTRY_DATE", time.Now().Format("20060102")),
	}
	var err error
	if e.AppImage, err = flag("GANTRY_APPIMAGE"); err != nil {
		return nil, err
	}
	if e.DryRun, err = flag("GANTRY_DRY_RUN"); err != nil {
		return nil, err
	}
	if e.Target != "" && !targetValue.MatchString(e.Target) {
		return nil, fmt.Errorf("GANTRY_TARGET %q: expected build, pre, pre-<name>, "+
			"post or post-<name>", e.Target)
	}
	if _, err := time.Parse("20060102", e.Date); err != nil {
		return nil, fmt.Errorf("GANTRY_DATE %q: expected YYYYMMDD", e.Date)
	}
	return e, e.checkMode()
}

// flag rejects a value like true: read as unset, it would turn a dry run into a real
// publication.
func flag(name string) (bool, error) {
	switch value := os.Getenv(name); value {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, fmt.Errorf("%s %q: expected 1, 0 or nothing", name, value)
	}
}
func (e *Env) checkMode() error {
	if e.Mode == "" && e.VersionSuffix == "" {
		return nil
	}
	if e.Mode == "" || e.VersionSuffix == "" {
		return fmt.Errorf("GANTRY_MODE and GANTRY_VERSION_SUFFIX must both be set or "+
			"both be empty: GANTRY_MODE=%q, GANTRY_VERSION_SUFFIX=%q",
			string(e.Mode), e.VersionSuffix)
	}
	if !suffixValue.MatchString(e.VersionSuffix) {
		return fmt.Errorf("GANTRY_VERSION_SUFFIX %q: expected dot-separated ASCII "+
			"letters, digits, or hyphens", e.VersionSuffix)
	}
	if slices.ContainsFunc(strings.Split(e.VersionSuffix, "."), leadingZero.MatchString) {
		return fmt.Errorf("GANTRY_VERSION_SUFFIX %q: a numeric identifier has a "+
			"leading zero", e.VersionSuffix)
	}
	modes := []Mode{ModeRelease, ModeSchedule, ModeDev, ModeSkip}
	if !slices.Contains(modes, e.Mode) {
		return errors.New("GANTRY_MODE must be release, schedule, dev or skip, not " +
			string(e.Mode))
	}
	return nil
}

// LocalTag is the tag of an image that never leaves the host.
func LocalTag(image string) string {
	return "localhost/" + image + ":local" // DevSkim: ignore DS162092
}

// BuildTags lists the tags of a built image in the order of podman build -t; the
// first one is LocalTag, the others are removed after the publication.
func (e *Env) BuildTags(image, version string) []string {
	version = e.version(version)
	return append([]string{LocalTag(image)}, e.tags(image, append([]string{"latest",
		version, e.Date, version + "-" + e.Date}, e.devTag()...)...)...)
}

// PushTags lists the tags to publish in their order, none in the skip mode. The
// latest tag and the date belong to released images only.
func (e *Env) PushTags(image, version string) []string {
	if e.Mode == ModeSkip {
		return nil
	}
	version = e.version(version)
	var names []string
	if version != devVersion {
		names = append(names, "latest", e.Date)
	}
	names = append(names, version, version+"-"+e.Date)
	return e.tags(image, append(names, e.devTag()...)...)
}

// TestTag is the tag a post tests job takes: that of its own run and not latest, which
// another run may move. In the skip mode it is LocalTag, as nothing is published.
func (e *Env) TestTag(image, version string) string {
	switch e.Mode {
	case ModeSkip:
		return LocalTag(image)
	case ModeDev:
		return e.tags(image, e.devTag()...)[0]
	}
	return e.tags(image, version+"-"+e.Date)[0]
}
func (e *Env) version(version string) string {
	if e.Mode == ModeDev || e.Mode == ModeSkip {
		return devVersion
	}
	return version
}
func (e *Env) devTag() []string {
	if e.Mode == ModeDev || e.Mode == ModeSkip {
		return []string{"dev." + e.VersionSuffix}
	}
	return nil
}
func (e *Env) tags(image string, names ...string) []string {
	var tags []string
	for _, name := range names {
		tags = append(tags, e.Registry+"/"+image+":"+name)
	}
	return tags
}
