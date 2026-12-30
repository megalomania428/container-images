// Package manifest checks every field of a recipe against the schema rules.
package manifest

// cspell:ignore dmisu pyenv

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	sourceName    = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)
	envName       = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	argName       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	versionValue  = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]*$`)
	pythonVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+)+(((a|b|rc)[0-9]+)?t?|-dev)$`)
	stageName     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	imageName     = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)
	platformName  = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9_]+(/[a-z0-9]+)?$`)
	commitSHA     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	anyCaseSHA    = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	sha256Hex     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// builtInArgs are passed by every build, so a recipe cannot set them.
var builtInArgs = []string{"TAG", "PYENV_VERSION_PYTHON", "PYENV_ROOT"}

// badField makes the error of a recipe: <file>: <field>: <reason>.
func badField(file string) func(field, why string) error {
	return func(field, why string) error {
		return fmt.Errorf("%s: %s: %s", file, field, why)
	}
}

// validate checks the recipe and fills the omitted container, single upstream dir,
// profile, context, patches dir and test job settings.
func (r *Recipe) validate(bad func(field, why string) error) error {
	if !sourceName.MatchString(r.Name) {
		return bad("name", "the source directory must be lowercase like ansible-06")
	}
	if !versionValue.MatchString(r.Version) {
		return bad("version", "must be a version like 006")
	}
	if r.Container == nil {
		published := true
		r.Container = &published
	}
	for i, dep := range r.Depends {
		if !sourceName.MatchString(dep) || slices.Index(r.Depends, dep) != i {
			return bad(fmt.Sprintf("depends[%d]", i), "must name a source once")
		}
	}
	if r.Python != "" && !pythonVersion.MatchString(r.Python) {
		return bad("python",
			"must be a CPython version name like 3.11.17, 3.15.0rc1, 3.13t, 3.15-dev")
	}
	for i := range r.Assets {
		if why := r.Assets[i].parse(); why != "" {
			return bad(fmt.Sprintf("assets[%d]", i), why)
		}
	}
	if err := r.validateCheckouts(bad); err != nil {
		return err
	}
	if err := r.validateContext(bad); err != nil {
		return err
	}
	if err := r.validateBuild(bad); err != nil {
		return err
	}
	if err := r.validateMerged(bad); err != nil {
		return err
	}
	if err := r.validateTests(bad); err != nil {
		return err
	}
	if r.RegistryCache && (!*r.Container || !slices.ContainsFunc(r.Jobs,
		func(job TestJob) bool { return job.Stage != "" })) {
		return bad("registry_cache", "requires a container with a pre stage")
	}
	return nil
}

// validateCheckouts checks the clones, which replace their directories, so no two
// of them may overlap.
func (r *Recipe) validateCheckouts(bad func(field, why string) error) error {
	if len(r.Upstream) == 1 && r.Upstream[0].Dir == "" {
		r.Upstream[0].Dir = "_shared/upstream"
	}
	var fields []string
	var clones []Checkout
	for i, c := range r.Upstream {
		field := fmt.Sprintf("upstream[%d]", i)
		if c.GitConfig != "" {
			return bad(field+".git_config", "only the profile has it")
		}
		fields, clones = append(fields, field), append(clones, c)
	}
	if p := r.Profile; p != nil {
		p.URL = cmp.Or(p.URL, "https://github.com/raven428/profile.git")
		p.Ref = cmp.Or(p.Ref, "master")
		p.Dir = cmp.Or(p.Dir, "_shared/profile-dmisu")
		if !safeRelative(p.GitConfig) {
			return bad("profile.git_config", "must be a file of the repository")
		}
		fields, clones = append(fields, "profile"), append(clones, *p)
	}
	for i, c := range clones {
		field := fields[i]
		switch {
		case c.URL == "" || strings.ContainsAny(c.URL, " \t\r\n"):
			return bad(field+".url", "must be a URL")
		case c.Ref == "":
			return bad(field+".ref", "required")
		case !inShared(c.Dir):
			return bad(field+".dir", "must be a directory below _shared")
		case c.Commit != "" && !commitSHA.MatchString(c.Commit):
			return bad(field+".commit", "must be a full lowercase commit SHA")
		case c.Depth < 0:
			return bad(field+".depth", "must not be negative")
		case c.Depth > 0 && anyCaseSHA.MatchString(c.Ref):
			return bad(field+".ref", "must be a tag for a shallow clone")
		}
		for j, sub := range c.Submodules {
			if !safeRelative(sub) {
				return bad(fmt.Sprintf("%s.submodules[%d]", field, j), "must be relative")
			}
		}
		for j := range i {
			if within(clones[j].Dir, c.Dir) || within(c.Dir, clones[j].Dir) {
				return bad(field+".dir", "overlaps "+fields[j]+".dir "+clones[j].Dir)
			}
		}
	}
	for i, a := range r.Assets {
		for j, c := range clones {
			if within(a.Dest, c.Dir) {
				return bad(fmt.Sprintf("assets[%d]", i),
					"the destination is inside "+fields[j]+".dir "+c.Dir+
						", which the checkout erases")
			}
		}
	}
	return nil
}

// validateContext checks the files that prepare the build context.
func (r *Recipe) validateContext(bad func(field, why string) error) error {
	for i, d := range r.Downloads {
		field := fmt.Sprintf("downloads[%d]", i)
		switch {
		case !webURL(d.URL):
			return bad(field+".url", "must be an http or https URL with a host")
		case !sha256Hex.MatchString(d.SHA256):
			return bad(field+".sha256", "must be a lowercase SHA256")
		case !inShared(d.Dest):
			return bad(field+".dest", "must be a file below _shared")
		}
	}
	for i, e := range r.Extract {
		field := fmt.Sprintf("extract[%d]", i)
		switch {
		case !safeRelative(e.Archive):
			return bad(field+".archive", "must be relative")
		case !inShared(e.Dest):
			return bad(field+".dest", "must be a directory below _shared")
		case e.Clean != "" && !inShared(e.Clean):
			return bad(field+".clean", "must be below _shared")
		case e.Strip < 0:
			return bad(field+".strip", "must not be negative")
		}
	}
	for i, f := range r.Files {
		if !inShared(f.Path) {
			return bad(fmt.Sprintf("files[%d].path", i), "must be a file below _shared")
		}
	}
	for i, c := range r.Copy {
		field := fmt.Sprintf("copy[%d]", i)
		if !safeRelative(c.Src) {
			return bad(field+".src", "must be relative")
		}
		if !inShared(c.Dst) {
			return bad(field+".dst", "must be below _shared")
		}
	}
	if p := r.Patches; p != nil {
		p.Dir = cmp.Or(p.Dir, "patches")
		if !safeRelative(p.Dir) {
			return bad("patches.dir", "must be relative")
		}
		if p.Target != "_shared" && !inShared(p.Target) {
			return bad("patches.target", "must be _shared or below it")
		}
	}
	for i, script := range r.Prepare {
		if !safeRelative(script) {
			return bad(fmt.Sprintf("prepare[%d]", i), "must be relative")
		}
	}
	return nil
}

// validateBuild checks what goes to podman build and to the AppImage.
func (r *Recipe) validateBuild(bad func(field, why string) error) error {
	r.Context = cmp.Or(r.Context, ".")
	switch {
	case r.Context != "." && !safeRelative(r.Context):
		return bad("context", "must be relative")
	case r.File != "" && !safeRelative(r.File):
		return bad("file", "must be relative")
	case r.Stage != "" && !stageName.MatchString(r.Stage):
		return bad("stage", "must be a stage name")
	case r.Platform != "" && !platformName.MatchString(r.Platform):
		return bad("platform", "must look like linux/amd64")
	}
	for _, key := range slices.Sorted(maps.Keys(r.BuildArgs)) {
		if !argName.MatchString(key) || slices.Contains(builtInArgs, key) {
			return bad("build_args."+cmp.Or(key, `""`),
				"must be a build argument the build does not set")
		}
	}
	for i, name := range r.BuildArgsEnv {
		_, set := r.BuildArgs[name]
		if !envName.MatchString(name) || set || slices.Contains(builtInArgs, name) ||
			slices.Index(r.BuildArgsEnv, name) != i {
			return bad(fmt.Sprintf("build_args_env[%d]", i), "must be a new variable NAME")
		}
	}
	for i, image := range r.ExtraImages {
		field := fmt.Sprintf("extra_images[%d]", i)
		unique := !slices.ContainsFunc(r.ExtraImages[:i], func(other ExtraImage) bool {
			return other.Name == image.Name
		})
		if !imageName.MatchString(image.Name) || image.Name == r.Name ||
			image.Name == r.Name+r.variantSuffix() || !unique {
			return bad(field+".name", "must be a unique image name")
		}
		if !stageName.MatchString(image.Stage) {
			return bad(field+".stage", "must be a stage name")
		}
	}
	if a := r.AppImage; a != nil {
		if a.Image == "" || a.Script == "" {
			return bad("appimage", "image and script are set together")
		}
		if !safeRelative(a.Script) {
			return bad("appimage.script", "must be relative to _shared/install/")
		}
	}
	return nil
}

// variantSuffix is tag_suffix of the AppImage variant, whichever variant is loaded.
func (r *Recipe) variantSuffix() string {
	if r.AppImage == nil || r.AppImage.Variant == nil {
		return ""
	}
	return r.AppImage.Variant.TagSuffix
}

// parse splits the asset at the first colon. A missing destination mirrors the source.
func (a *Asset) parse() string {
	source, dest, _ := strings.Cut(a.line, ":")
	source = strings.TrimPrefix(source, "./")
	a.Kind = AssetFile
	switch dirs := strings.HasSuffix(source, "/"); {
	case strings.Contains(source, "*") && dirs:
		a.Kind = AssetGlobDirs
	case strings.Contains(source, "*"):
		a.Kind = AssetGlob
	case dirs:
		a.Kind = AssetDir
	}
	a.Source = strings.TrimSuffix(source, "/")
	a.Dest = strings.TrimSuffix(cmp.Or(dest, a.Source), "/")
	if _, err := path.Match(a.Source, ""); err != nil || !safeRelative(a.Source) {
		return "the source must be a path or glob inside the repository"
	}
	if a.Kind != AssetFile && a.Kind != AssetDir && dest == "" {
		return "a glob needs a destination, or every match lands on one path"
	}
	if a.Dest != "_shared" && !inShared(a.Dest) {
		return "the destination must be _shared or below it"
	}
	return ""
}
func webURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") &&
		u.Hostname() != "" && !strings.ContainsAny(s, " \t\r\n")
}

// inShared also wants the clean form, so that "_shared/" or "_shared/x/" cannot
// name _shared itself or hide an overlap of two directories.
func inShared(p string) bool {
	return p == path.Clean(p) && strings.HasPrefix(p, "_shared/") && safeRelative(p)
}
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/")
}
func safeRelative(s string) bool {
	return s != "" && !path.IsAbs(s) && !strings.Contains(s, "\\") &&
		s != "." && s != ".." && !strings.HasPrefix(s, "../") &&
		!strings.Contains(s, "/../") && !strings.HasSuffix(s, "/..")
}
