// Package manifest loads the declarative image recipes sources/<name>/build.yaml.
package manifest

// cspell:ignore appimage dmisu pyenv

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const recipeFile = "build.yaml"

// Recipe is one image source. A path is relative to sources/<name>/ unless the comment
// of its field names another base.
//
// The host prepares the build context in this order: assets, prepare, upstream,
// profile, downloads, extract, files, copy, patches, copy with after_patches.
type Recipe struct {
	// Name is the source directory below sources/; YAML cannot set it.
	Name string `yaml:"-"`
	// Version is the IMAGE_VER of the image and AppImage tags.
	Version string `yaml:"version"`
	// Container publishes the image; it defaults to true, as CONTAINER_IMAGE.
	Container *bool `yaml:"container"`
	// Depends lists sources built before this one.
	Depends []string `yaml:"depends"`
	// Python overrides the pyenv Python version of the build.
	Python string `yaml:"python"`
	// Assets are copied from the repository into _shared.
	Assets []Asset `yaml:"assets"`
	// Upstream lists git clones.
	Upstream []Checkout `yaml:"upstream"`
	// Profile is the clone of the shell profile with a ready .git/config.
	Profile   *Checkout  `yaml:"profile"`
	Downloads []Download `yaml:"downloads"`
	Extract   []Extract  `yaml:"extract"`
	Files     []File     `yaml:"files"`
	Copy      []Copy     `yaml:"copy"`
	Patches   *Patches   `yaml:"patches"`
	// Prepare lists host scripts for what no field expresses, run right after the
	// assets.
	Prepare []string `yaml:"prepare"`
	// Context is the podman build context, "." by default.
	Context string `yaml:"context"`
	// File is passed to podman build --file when set.
	File      string            `yaml:"file"`
	Stage     string            `yaml:"stage"`
	Platform  string            `yaml:"platform"`
	BuildArgs map[string]string `yaml:"build_args"`
	// BuildArgsEnv passes these environment variables as build arguments when they
	// are not empty.
	BuildArgsEnv []string     `yaml:"build_args_env"`
	ExtraImages  []ExtraImage `yaml:"extra_images"`
	AppImage     *AppImage    `yaml:"appimage"`
	file         string
}

// AssetKind tells how the source of an asset is staged.
type AssetKind string

// Asset kinds: a file, a directory merged into the destination, a glob of all
// entries, or a glob of directories only (the glob has a trailing slash, as in
// dir/*/, and the shell expands it to directories alone).
const (
	AssetFile     AssetKind = "file"
	AssetDir      AssetKind = "dir"
	AssetGlob     AssetKind = "glob"
	AssetGlobDirs AssetKind = "glob-dirs"
)

// Asset is a path or glob staged to Dest, written as "source[:destination]".
type Asset struct {
	// Source is relative to the repository root.
	Source string
	Dest   string
	Kind   AssetKind
	line   string
}

// UnmarshalYAML keeps the line for validate, which reports a bad one with its field.
func (a *Asset) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: an asset is a string", node.Line)
	}
	return node.Decode(&a.line)
}

// Checkout is one git clone of Ref; Commit, when set, pins the checked out commit.
type Checkout struct {
	URL string `yaml:"url"`
	Ref string `yaml:"ref"`
	// Dir is the clone below _shared.
	Dir    string `yaml:"dir"`
	Commit string `yaml:"commit"`
	// Depth makes a shallow clone of the tag Ref; zero clones the whole history.
	Depth int `yaml:"depth"`
	// Submodules are paths relative to the root of this clone.
	Submodules []string `yaml:"submodules"`
	// GitConfig is a file relative to the repository root, copied over .git/config;
	// only the profile has it.
	GitConfig string `yaml:"git_config"`
}

// Download fetches URL to Dest below _shared and verifies its SHA256.
type Download struct {
	URL    string `yaml:"url"`
	SHA256 string `yaml:"sha256"`
	Dest   string `yaml:"dest"`
}

// Extract removes Clean below _shared when set, then unpacks Archive into Dest
// below _shared without Strip leading path components.
type Extract struct {
	Archive string `yaml:"archive"`
	Dest    string `yaml:"dest"`
	Strip   int    `yaml:"strip"`
	Clean   string `yaml:"clean"`
}

// File writes Content to Path below _shared.
type File struct {
	Path    string `yaml:"path"`
	Content string `yaml:"content"`
}

// Copy copies a file, or the contents of a directory without .git, to Dst below
// _shared; Replace removes Dst first.
type Copy struct {
	Src          string `yaml:"src"`
	Dst          string `yaml:"dst"`
	Replace      bool   `yaml:"replace"`
	AfterPatches bool   `yaml:"after_patches"`
}

// Patches applies Dir/*.patch with patch -p1 in Target, which is _shared or below
// it; Strict adds --batch --forward --fuzz=0.
type Patches struct {
	Dir    string `yaml:"dir"`
	Target string `yaml:"target"`
	Strict bool   `yaml:"strict"`
}

// ExtraImage is one more image built from Stage of the same build.
type ExtraImage struct {
	Name  string `yaml:"name"`
	Stage string `yaml:"stage"`
}

// AppImage packs an AppImage by running Script in Image.
type AppImage struct {
	Image string `yaml:"image"`
	// Script is relative to _shared/install/ of the repository root.
	Script string `yaml:"script"`
}

// Names lists the sources that have a recipe, sorted. A source is a directory below
// sources/ or a symlink to one, as the shell glob sources/*/ takes it. Its recipe
// counts when build.yaml exists in any form, even a dangling symlink or a
// directory, so that Load reports it instead of skipping it.
func Names(root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, "sources"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		dir := filepath.Join(root, "sources", entry.Name())
		info, err := os.Stat(dir)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
			continue
		}
		_, err = os.Lstat(filepath.Join(dir, recipeFile))
		if !errors.Is(err, fs.ErrNotExist) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// Load reads and validates the recipe of the source name below the repository root.
func Load(root, name string) (*Recipe, error) {
	r, err := load(root, name)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// load also returns a recipe that fails decode or validate, with at least its
// depends, so that LoadAll still finds every cycle.
func load(root, name string) (*Recipe, error) {
	file := filepath.Join(root, "sources", name, recipeFile)
	if info, err := os.Stat(file); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	r := &Recipe{Name: name, file: file}
	if err := decode(data, r, file); err != nil {
		var deps struct {
			Depends []string `yaml:"depends"`
		}
		_ = yaml.Unmarshal(data, &deps) // best effort: the error above is reported
		return &Recipe{Name: name, file: file, Depends: deps.Depends}, err
	}
	return r, r.validate(file)
}

// LoadAll loads every recipe and checks that depends names recipes without a cycle;
// the error reports all broken recipes at once.
func LoadAll(root string) ([]*Recipe, error) {
	names, err := Names(root)
	if err != nil {
		return nil, err
	}
	var recipes []*Recipe
	var errs []error
	byName := map[string]*Recipe{}
	for _, name := range names {
		r, err := load(root, name)
		if r != nil {
			byName[name] = r
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		recipes = append(recipes, r)
	}
	for _, r := range recipes {
		for i, dep := range r.Depends {
			if !slices.Contains(names, dep) {
				errs = append(errs, fmt.Errorf("%s: depends[%d]: no recipe sources/%s/%s",
					r.file, i, dep, recipeFile))
			}
		}
	}
	errs = append(errs, dependsCycles(byName, names)...)
	errs = append(errs, extraImageClashes(byName, names)...)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return recipes, nil
}

// extraImageClashes reports an extra image named like a source or like an extra image
// of an earlier recipe, as both would get the same image tag. A repeat inside one
// recipe is validate's job.
func extraImageClashes(byName map[string]*Recipe, names []string) []error {
	owner := map[string]string{}
	var errs []error
	for _, name := range names {
		r := byName[name]
		if r == nil {
			continue
		}
		bad := badField(r.file)
		for i, image := range r.ExtraImages {
			field, first := fmt.Sprintf("extra_images[%d].name", i), owner[image.Name]
			switch {
			case image.Name != name && slices.Contains(names, image.Name):
				errs = append(errs, bad(field, "is the name of source "+image.Name))
			case first != "" && first != name:
				errs = append(errs, bad(field, "is also an extra image of "+first))
			}
			if first == "" {
				owner[image.Name] = name
			}
		}
	}
	return errs
}

// dependsCycles reports each group of recipes that reach each other through depends,
// which would make a build wait for itself. Every recipe of every cycle is in one
// group, so listing the groups (Tarjan's strongly connected components) covers all
// cycles without enumerating them.
func dependsCycles(byName map[string]*Recipe, names []string) []error {
	index, low := map[string]int{}, map[string]int{}
	var stack []string
	var errs []error
	var visit func(name string)
	visit = func(name string) {
		index[name], low[name] = len(index), len(index)
		stack = append(stack, name)
		self := false
		for _, dep := range byName[name].Depends {
			_, seen := index[dep]
			switch {
			case byName[dep] == nil:
			case !seen:
				visit(dep)
				low[name] = min(low[name], low[dep])
			case slices.Contains(stack, dep):
				low[name] = min(low[name], index[dep])
			}
			self = self || dep == name
		}
		if low[name] != index[name] {
			return
		}
		i := slices.Index(stack, name)
		group := slices.Clone(stack[i:])
		stack = stack[:i]
		if len(group) > 1 || self {
			slices.Sort(group)
			errs = append(errs, fmt.Errorf("%s: depends: cycle among %s",
				byName[name].file, strings.Join(group, ", ")))
		}
	}
	for _, name := range names {
		if _, seen := index[name]; !seen && byName[name] != nil {
			visit(name)
		}
	}
	return errs
}

// decode reads exactly one YAML document into r. Every problem of its content is
// reported as "<file>: <field>: <reason>" with a field like upstream[0].depth, because
// yaml.v3 names only a line. A YAML syntax error, a second document and a root that
// is not a mapping concern the whole file, so they have no field.
func decode(data []byte, r *Recipe, file string) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var doc, extra yaml.Node
	if err := decoder.Decode(&doc); err != nil && err != io.EOF {
		return fmt.Errorf("%s: %w", file, err)
	}
	err := decoder.Decode(&extra)
	if err == nil {
		return fmt.Errorf("%s: expected exactly one YAML document", file)
	}
	if err != io.EOF {
		return fmt.Errorf("%s: %w", file, err)
	}
	if doc.Kind == 0 || doc.Content[0].Tag == "!!null" {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: line %d: a recipe is a mapping of fields", file, root.Line)
	}
	if err := walk(root, reflect.TypeOf(r), "", badField(file)); err != nil {
		return err
	}
	// walk has already decoded every node, so no field is left to name here; this
	// only keeps a surprise from yaml.v3 from reaching the user without the file.
	if err := root.Decode(r); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	return nil
}

var assetType = reflect.TypeFor[Asset]()

// walk checks a node against the Go type before it is decoded. It rejects an unknown
// or repeated field, a key that is no string and an empty value anywhere, as in a list
// item, since an empty field would silently pick the default and yaml.v3 drops a null
// list item.
func walk(node *yaml.Node, t reflect.Type, field string,
	bad func(field, why string) error) error {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if node.Tag == "!!null" {
		return bad(field, fmt.Sprintf("line %d: must not be empty", node.Line))
	}
	kind, items := t.Kind(), node.Content
	switch {
	case t != assetType && (kind == reflect.Struct || kind == reflect.Map) &&
		node.Kind == yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i+1 < len(items); i += 2 {
			key, name, err := keyName(items[i])
			sub := strings.TrimPrefix(field+"."+name, ".")
			if err != nil {
				return bad(sub, fmt.Sprintf("line %d: %v", items[i].Line, err))
			}
			var elem reflect.Type
			if kind == reflect.Map {
				elem = t.Elem()
			} else if f, ok := taggedField(t, key); ok {
				elem = f.Type
			} else {
				return bad(sub, fmt.Sprintf("line %d: field not found", items[i].Line))
			}
			if seen[key] {
				return bad(sub, fmt.Sprintf("line %d: field repeated", items[i].Line))
			}
			seen[key] = true
			if err := walk(items[i+1], elem, sub, bad); err != nil {
				return err
			}
		}
		return nil
	case kind == reflect.Slice && node.Kind == yaml.SequenceNode:
		for i, item := range items {
			err := walk(item, t.Elem(), fmt.Sprintf("%s[%d]", field, i), bad)
			if err != nil {
				return err
			}
		}
		return nil
	}
	if err := leaf(node, t); err != nil {
		return bad(field, err.Error())
	}
	return nil
}

// keyName names a mapping key in the field path and rejects a key that is no string,
// as every map of a recipe has string keys. A key without a string form, which is a
// sequence, a mapping or null, has no name to show, so its field is (key) and the line
// in the reason tells which one. A merge key gets its own message: it is no field.
func keyName(k *yaml.Node) (key, name string, err error) {
	if k.Kind == yaml.AliasNode {
		k = k.Alias
	}
	switch {
	case k.Kind != yaml.ScalarNode || k.Tag == "!!null":
		return "", "(key)", errors.New("a key must be a non-empty scalar")
	case k.Tag == "!!merge":
		return "", "<<", errors.New("merge keys are not supported, parsing is strict")
	}
	return k.Value, cmp.Or(k.Value, `""`), leaf(k, reflect.TypeFor[string]())
}

// leaf decodes a scalar and returns its problem without the yaml.v3 prefix.
func leaf(node *yaml.Node, t reflect.Type) error {
	err := node.Decode(reflect.New(t).Interface())
	var typeErr *yaml.TypeError
	if errors.As(err, &typeErr) {
		err = errors.New(typeErr.Errors[0])
	}
	return err
}

// taggedField finds the struct field that the YAML key names; a field without a tag
// or tagged "-" is no YAML field.
func taggedField(t reflect.Type, key string) (reflect.StructField, bool) {
	for f := range t.Fields() {
		if tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ","); tag == key && key != "" &&
			key != "-" {
			return f, true
		}
	}
	return reflect.StructField{}, false
}
