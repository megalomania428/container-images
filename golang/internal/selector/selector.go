// Package selector chooses the sources of a run and lays out the matrices of its jobs.
package selector

// cspell:ignore appimage pyenv

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	ci "github.com/megalomania428/go-lib-ci"
)

// inputs are the variables printed before the selection. A secret never gets here.
var inputs = []string{
	"GANTRY_SOURCES", "GANTRY_DIFF", "GANTRY_DEFAULT_BRANCH", "GITHUB_EVENT_NAME",
	"GITHUB_EVENT_BEFORE", "GITHUB_SHA", "GITHUB_REF", "GITHUB_BASE_REF",
	"GANTRY_SOURCE", "GANTRY_TARGET", "GANTRY_MODE", "GANTRY_VERSION_SUFFIX",
	"GANTRY_DATE", "GANTRY_REGISTRY", "GANTRY_PYENV_VERSION", "GANTRY_APPIMAGE",
	"GANTRY_DRY_RUN",
}

// Selector chooses the sources by the GANTRY_* variables and the GitHub event.
type Selector struct {
	// Root is the repository root.
	Root string
	Env  *images.Env
	// Log takes the inputs, the diff and the choice. It is not the output of the
	// command, which a dry run or a matrix prints to stdout.
	Log io.Writer
}

// Select returns the recipes to work on: those of GANTRY_SOURCES in the given order,
// otherwise sorted by name. They are the variants of the published images; the
// AppImage variant is loaded with manifest.WithAppImage.
func (s *Selector) Select(ctx context.Context) ([]*manifest.Recipe, error) {
	s.logf("\n———⟨ environment: ⟩———\n")
	for _, name := range inputs {
		s.logf("%s=%s\n", name, os.Getenv(name))
	}
	all, err := manifest.LoadAll(s.Root)
	if err != nil {
		return nil, err
	}
	picked, err := s.pick(ctx, all)
	if err != nil {
		return nil, err
	}
	for _, r := range picked {
		s.logf("image [sources/%s] to rebuild\n", r.Name)
	}
	return picked, nil
}
func (s *Selector) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(s.Log, format, args...)
}
func (s *Selector) pick(ctx context.Context, all []*manifest.Recipe) (
	[]*manifest.Recipe, error) {
	ref := os.Getenv("GITHUB_REF")
	switch {
	case s.Env.Sources != "":
		return fromList(s.Env.Sources, all)
	case os.Getenv("GITHUB_EVENT_NAME") == "schedule":
		return all, nil
	case strings.HasPrefix(ref, "refs/tags/"):
		// A release has to contain every AppImage, whatever the tag has changed.
		return all, nil
	}
	files, err := s.changedFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("changed files: %w", err)
	}
	s.logf("\n———⟨ diff: ⟩———\n%s\n\n———⟨ images: ⟩———\n",
		strings.Join(files, "\n"))
	if slices.ContainsFunc(files, func(file string) bool {
		return strings.HasPrefix(file, "golang/")
	}) {
		return all, nil
	}
	var picked []*manifest.Recipe
	for _, r := range all {
		hit, err := s.touched(r, files)
		if err != nil {
			return nil, err
		}
		if hit {
			picked = append(picked, r)
		}
	}
	if len(picked) > 0 {
		return picked, nil
	}
	if ref == "refs/heads/"+s.Env.DefaultBranch {
		return all, nil
	}
	s.logf("fallback to all images is allowed only on [%s] branch, skipping\n",
		s.Env.DefaultBranch)
	return nil, nil
}

// fromList keeps the first occurrence of a name: the order matters for depends.
func fromList(list string, all []*manifest.Recipe) ([]*manifest.Recipe, error) {
	var picked []*manifest.Recipe
	for _, word := range strings.Fields(list) {
		name := strings.TrimPrefix(strings.TrimRight(word, "/"), "sources/")
		i := slices.IndexFunc(all, func(r *manifest.Recipe) bool { return r.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("GANTRY_SOURCES: no recipe sources/%s/build.yaml", name)
		}
		if !slices.Contains(picked, all[i]) {
			picked = append(picked, all[i])
		}
	}
	return picked, nil
}

// changedFiles returns both paths of a renamed file, as its old place changes too.
func (s *Selector) changedFiles(ctx context.Context) ([]string, error) {
	if s.Env.Diff != "" {
		lines := strings.FieldsFunc(s.Env.Diff, func(r rune) bool {
			return r == '\n' || r == '\r'
		})
		return slices.DeleteFunc(lines, func(line string) bool {
			return strings.TrimSpace(line) == ""
		}), nil
	}
	opts := []ci.GitOption{ci.WithGitDir(s.Root)}
	switch os.Getenv("GITHUB_EVENT_NAME") {
	case "push":
		before := os.Getenv("GITHUB_EVENT_BEFORE")
		if strings.Trim(before, "0") == "" {
			// The first push of a branch has nothing before it.
			before = "HEAD^1"
		}
		opts = append(opts, ci.WithGitBase(before),
			ci.WithGitHead(ci.EnvDefault("GITHUB_SHA", "HEAD")))
	case "pull_request":
		base := ci.EnvDefault("GITHUB_BASE_REF", "master")
		opts = append(opts, ci.WithGitBase("remotes/origin/"+base),
			ci.WithGitMergeBase(true))
	default:
		// GitChangedFiles compares commits only, a local run needs the working tree.
		out, err := ci.CommandOutput(ctx, ci.WithCommandDir(s.Root), ci.WithCommand("git",
			"diff", "--name-only", "--no-relative", "--no-renames", "-z", "HEAD", "--"))
		return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), err
	}
	return ci.GitChangedFiles(ctx, opts...)
}

// touched reports a change below the source or in any file outside it that the recipe
// names in either variant: a fragment, an asset, the profile config, the AppImage
// packer or a test step.
func (s *Selector) touched(r *manifest.Recipe, files []string) (bool, error) {
	paths := []string{"sources/" + r.Name}
	for _, name := range r.Include {
		paths = append(paths, "_shared/recipes/"+name+".yaml")
	}
	if r.Profile != nil {
		paths = append(paths, path.Clean(r.Profile.GitConfig))
	}
	assets, jobs := r.Assets, r.Jobs
	if r.AppImage != nil {
		paths = append(paths, path.Join("_shared/install", r.AppImage.Script))
		variant, err := manifest.Load(s.Root, r.Name, manifest.WithAppImage())
		if err != nil {
			return false, err
		}
		assets = append(slices.Clone(assets), variant.Assets...)
		jobs = append(slices.Clone(jobs), variant.Jobs...)
	}
	for _, file := range files {
		if slices.ContainsFunc(paths, func(p string) bool { return within(file, p) }) {
			return true, nil
		}
		for _, asset := range assets {
			hit, err := matches(asset, file)
			if hit || err != nil {
				return hit, err
			}
		}
		for _, job := range jobs {
			for _, step := range job.Steps {
				if strings.Contains(step, file) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}
func within(file, dir string) bool {
	return file == dir || strings.HasPrefix(file, dir+"/")
}

// matches compares a glob with the path as text, so a removed file still hits. It also
// takes the files below a matched directory: dir/*/ hits only those.
func matches(asset manifest.Asset, file string) (bool, error) {
	pattern := asset.Source
	switch asset.Kind {
	case manifest.AssetFile, manifest.AssetDir:
		return within(file, pattern), nil
	case manifest.AssetGlobDirs:
		pattern += "/"
	}
	// **/ matches zero directories too.
	pattern = strings.ReplaceAll(pattern, "**/", "*")
	for _, p := range []string{pattern, strings.TrimSuffix(pattern, "/") + "/*"} {
		// path.Match stops * at a slash only, so without slashes * crosses directories.
		hit, err := path.Match(strings.ReplaceAll(p, "/", "\x00"),
			strings.ReplaceAll(file, "/", "\x00"))
		if hit || err != nil {
			return hit, err
		}
	}
	return false, nil
}
