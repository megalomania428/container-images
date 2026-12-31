// Package manifest merges shared fragments and the AppImage variant into a recipe.
package manifest

// cspell:ignore appimage

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/megalomania428/container-images/golang/internal/images"
	"gopkg.in/yaml.v3"
)

// fragmentsDir holds the shared fragments <name>.yaml, relative to the repository root.
const fragmentsDir = "_shared/recipes"

// Values of when.
const (
	whenContainer = "container"
	whenAppImage  = "appimage"
)

var (
	reference   = regexp.MustCompile(`\$\{[^}]*\}?`)
	suffixValue = regexp.MustCompile(`^-[a-z0-9][a-z0-9_.-]*$`)
)

// builtInValues are the references every recipe has, so a param cannot be named so.
var builtInValues = []string{"TAG", "IMAGE_VER", "BUILD_DATE", "REGISTRY"}

// Check is a condition on the params: Value must match the regular expression Pattern.
type Check struct {
	Value   string `yaml:"value"`
	Pattern string `yaml:"pattern"`
}

// Variant is merged over the recipe when it builds the image of the AppImage.
type Variant struct {
	Stage     string            `yaml:"stage"`
	BuildArgs map[string]string `yaml:"build_args"`
	// TagSuffix keeps the tags of the published image intact.
	TagSuffix string `yaml:"tag_suffix"`
}

// assetEntry is the mapping form of an asset.
type assetEntry struct {
	Asset string `yaml:"asset"`
	When  string `yaml:"when"`
}

// Option adjusts Load.
type Option func(*options)
type options struct {
	appImage bool
}

// WithAppImage loads the variant that builds the image of the AppImage.
func WithAppImage() Option {
	return func(o *options) { o.appImage = true }
}

// origin is the file and the field where a node of the merged recipe was written.
type origin struct{ file, field string }

// merger builds one variant of one recipe. It merges YAML nodes and not decoded
// values, because only a node leads an error back to its file and line.
type merger struct {
	root, recipe string
	origins      map[*yaml.Node]origin
	// included lists the merged fragments, direct and nested.
	included []string
	// includes maps a file to the fragments it names in include.
	includes map[string][]string
	// scalars are those a file sets itself in its mappings, lists left out.
	scalars map[string][]*yaml.Node
	// published names the extra images of the container variant.
	published []string
	// depends in the order of the merged list, as read until setDepends replaces them.
	depends []string
	// dependsIn is the file of the first item that names a source.
	dependsIn map[string]string
}

// read returns the file merged over the fragments it includes; chain names the
// fragments that led to it.
func (m *merger) read(file string, chain []string) (*yaml.Node, error) {
	var root *yaml.Node
	data, err := readFile(file)
	if err == nil {
		var deps struct {
			Depends []string `yaml:"depends"`
		}
		_ = yaml.Unmarshal(data, &deps) // best effort: parse reports the error
		// Deferred, as the lists of the fragments come before that of this file.
		defer func() {
			for _, name := range deps.Depends {
				m.depends = append(m.depends, name)
				m.dependsIn[name] = cmp.Or(m.dependsIn[name], file)
			}
		}()
		root, err = parse(data, file)
	}
	if err != nil && file != m.recipe {
		err = fmt.Errorf("%w (in %s)", err, m.recipe)
	}
	if err != nil {
		return nil, err
	}
	own := m.clone(root, file, "")
	merged := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: root.Line}
	m.origins[merged] = origin{file: file}
	if i := valueIndex(own, "include"); i > 0 {
		include := own.Content[i]
		own.Content = slices.Delete(own.Content, i-1, i+1)
		for _, item := range include.Content {
			if err := m.include(merged, item, chain); err != nil {
				return nil, err
			}
		}
		if err := m.conflicts(file); err != nil {
			return nil, err
		}
	}
	m.merge(merged, own)
	return merged, nil
}

// include merges the fragment named by item. A fragment reached twice is merged once,
// or its lists would repeat.
func (m *merger) include(merged, item *yaml.Node, chain []string) error {
	name := item.Value
	if !sourceName.MatchString(name) {
		return m.bad(item, "must be the name of a fragment")
	}
	chain = append(slices.Clone(chain), name)
	if slices.Index(chain, name) != len(chain)-1 {
		return m.bad(item, "include cycle "+strings.Join(chain, " -> "))
	}
	fragment := path.Join(fragmentsDir, name+".yaml")
	file := filepath.Join(m.root, fragment)
	parent := m.origins[item].file
	m.includes[parent] = append(m.includes[parent], file)
	if slices.Contains(m.included, name) {
		return nil
	}
	m.included = append(m.included, name)
	if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) {
		return m.bad(item, "no fragment "+fragment)
	}
	doc, err := m.read(file, chain)
	if err != nil {
		return err
	}
	m.merge(merged, doc)
	return nil
}

// clone copies a checked tree without aliases, so that a merge into one place of an
// anchor leaves the others alone, and records the origin of every node.
func (m *merger) clone(node *yaml.Node, file, field string) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	c := *node
	c.Anchor, c.Content = "", nil
	m.origins[&c] = origin{file, field}
	for i, item := range node.Content {
		sub := fmt.Sprintf("%s[%d]", field, i)
		if node.Kind == yaml.MappingNode {
			key := node.Content[i-i%2]
			if key.Kind == yaml.AliasNode {
				key = key.Alias
			}
			sub = joinField(field, key.Value)
		}
		c.Content = append(c.Content, m.clone(item, file, sub))
	}
	// Lists are joined, so only the scalars of mappings outside them can conflict.
	if c.Kind == yaml.MappingNode && !strings.Contains(field, "[") {
		for i := 1; i < len(c.Content); i += 2 {
			if c.Content[i].Kind == yaml.ScalarNode {
				m.scalars[file] = append(m.scalars[file], c.Content[i])
			}
		}
	}
	return &c
}

// merge puts src over dst: mappings by key, lists one after another, a scalar of src
// wins. A fragment is merged after those it includes, so the last scalar is the one no
// other overrides. The strict parse has already checked every field, so both sides of
// a field have the same kind.
func (m *merger) merge(dst, src *yaml.Node) {
	for i := 0; i+1 < len(src.Content); i += 2 {
		key, value := src.Content[i], src.Content[i+1]
		at := valueIndex(dst, key.Value)
		if at < 0 {
			dst.Content = append(dst.Content, key, value)
			continue
		}
		switch old := dst.Content[at]; value.Kind {
		case yaml.MappingNode:
			m.merge(old, value)
		case yaml.SequenceNode:
			old.Content = append(old.Content, value.Content...)
		default:
			dst.Content[at-1], dst.Content[at] = key, value
		}
	}
}

// conflicts reports different values of one scalar among all the fragments that the
// include list of file reaches. They have no order of importance, so only a fragment
// that includes another one overrides it. It does not depend on what is merged already,
// or the order of include would matter.
func (m *merger) conflicts(file string) error {
	all := m.reachable(file, nil)
	kept := map[string]*yaml.Node{}
	for _, fragment := range all {
		for _, node := range m.scalars[fragment] {
			field := m.origins[node].field
			if slices.ContainsFunc(all, func(other string) bool {
				return m.sets(other, field) &&
					slices.Contains(m.reachable(other, nil), fragment)
			}) {
				continue
			}
			if old := kept[field]; old == nil {
				kept[field] = node
			} else if old.Value != node.Value {
				return m.bad(node, fmt.Sprintf("%q differs from %q of %s",
					node.Value, old.Value, m.origins[old].file))
			}
		}
	}
	return nil
}

// reachable appends to list the fragments file includes, directly or through others,
// each one after those it includes.
func (m *merger) reachable(file string, list []string) []string {
	for _, next := range m.includes[file] {
		if !slices.Contains(list, next) {
			list = append(m.reachable(next, list), next)
		}
	}
	return list
}

// sets tells whether file itself sets the scalar field.
func (m *merger) sets(file, field string) bool {
	return slices.ContainsFunc(m.scalars[file], func(node *yaml.Node) bool {
		return m.origins[node].field == field
	})
}

// cycle makes the error of a depends cycle among group. It names the file of the first
// item that leads into the group, as the recipe itself may have no depends.
func (m *merger) cycle(group []string) error {
	i := slices.IndexFunc(m.depends, func(name string) bool {
		return slices.Contains(group, name)
	})
	return m.report(origin{m.dependsIn[m.depends[i]], "depends"},
		"cycle among "+strings.Join(group, ", "))
}

// setDepends replaces the names read from the files, which still hold references, with
// the decoded ones, which follow the merged list item by item.
func (m *merger) setDepends(doc *yaml.Node, names []string) {
	m.depends, m.dependsIn = names, map[string]string{}
	for i, name := range names {
		file := m.origins[child(doc, "depends").Content[i]].file
		m.dependsIn[name] = cmp.Or(m.dependsIn[name], file)
	}
}

// resolve applies the variant, expands the references and then drops the list items of
// the other variant, so that when may refer to a param.
func (m *merger) resolve(doc *yaml.Node, name string, o options) error {
	app := child(doc, "appimage")
	if o.appImage {
		if app == nil {
			return m.report(origin{m.recipe, "appimage"}, "the recipe builds no AppImage")
		}
		if overlay := child(app, "variant"); overlay != nil {
			m.merge(doc, overlay)
		}
	}
	values, err := m.values(doc, name)
	if err != nil {
		return err
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		switch value := doc.Content[i+1]; doc.Content[i].Value {
		case "version", "params":
		case "tests":
			// A step is a bash script with ${} of its own.
			err = m.expand(value, values, "steps")
		default:
			err = m.expand(value, values)
		}
		if err != nil {
			return err
		}
	}
	for _, key := range []string{"assets", "extra_images", "downloads"} {
		if list := child(doc, key); list != nil {
			if err := m.filter(list, key, app != nil, o.appImage); err != nil {
				return err
			}
		}
	}
	return nil
}

// filter keeps the items of the wanted variant and turns the mapping form of an asset
// into its string form.
func (m *merger) filter(list *yaml.Node, key string, hasApp, appImage bool) error {
	var kept []*yaml.Node
	for _, item := range list.Content {
		when, asset := child(item, "when"), child(item, "asset")
		switch {
		case when != nil && when.Value != whenContainer && when.Value != whenAppImage:
			return m.bad(when, "must be "+whenContainer+" or "+whenAppImage)
		case when != nil && when.Value == whenAppImage && !hasApp:
			return m.bad(when, "the recipe builds no AppImage")
		case key == "assets" && item.Kind == yaml.MappingNode && asset == nil:
			return m.bad(item, "asset is required")
		}
		if name := child(item, "name"); name != nil &&
			(when == nil || when.Value != whenAppImage) {
			m.published = append(m.published, name.Value)
		}
		if when != nil && (when.Value == whenAppImage) != appImage {
			continue
		}
		if asset != nil {
			item = asset
		}
		kept = append(kept, item)
	}
	list.Content = kept
	return nil
}

// values returns what the references of the recipe stand for. ${IMAGE_VER} is the
// version of the recipe in every mode, 999 appears only in tags.
func (m *merger) values(doc *yaml.Node, name string) (map[string]string, error) {
	values := map[string]string{
		"TAG":        name,
		"REGISTRY":   images.Registry(),
		"BUILD_DATE": time.Now().UTC().Format("2006-01-02T15:04:05Z"),
	}
	if version := child(doc, "version"); version != nil {
		values["IMAGE_VER"] = version.Value
	}
	params := child(doc, "params")
	if params == nil {
		return values, nil
	}
	for i := 0; i+1 < len(params.Content); i += 2 {
		key, value := params.Content[i], params.Content[i+1]
		if !envName.MatchString(key.Value) || slices.Contains(builtInValues, key.Value) {
			return nil, m.bad(key, "must be a NAME other than "+
				strings.Join(builtInValues, ", "))
		}
		if strings.Contains(value.Value, "${") {
			return nil, m.bad(value, "a param cannot have a reference")
		}
		values[key.Value] = value.Value
	}
	return values, nil
}

// expand replaces the references in every string below node except the values of the
// literal keys.
func (m *merger) expand(node *yaml.Node, values map[string]string,
	literal ...string) error {
	if node.Kind == yaml.ScalarNode {
		unknown := ""
		node.Value = reference.ReplaceAllStringFunc(node.Value, func(ref string) string {
			value, ok := values[strings.TrimSuffix(ref[2:], "}")]
			if !ok || !strings.HasSuffix(ref, "}") {
				unknown = ref
			}
			return value
		})
		if unknown != "" {
			return m.bad(node, "unknown reference "+unknown)
		}
		return nil
	}
	for i, item := range node.Content {
		if node.Kind == yaml.MappingNode &&
			(i%2 == 0 || slices.Contains(literal, node.Content[i-1].Value)) {
			continue
		}
		if err := m.expand(item, values, literal...); err != nil {
			return err
		}
	}
	return nil
}

// bad makes the error of one node.
func (m *merger) bad(node *yaml.Node, why string) error {
	o := m.origins[node]
	return m.report(o, fmt.Sprintf("line %d: %s", node.Line, why))
}

// report also names the recipe when a fragment has the field, since the same fragment
// may suit the other recipes.
func (m *merger) report(o origin, why string) error {
	if o.file != m.recipe {
		why += " (in " + m.recipe + ")"
	}
	return badField(o.file)(o.field, why)
}

// fields returns the error maker for the merged recipe: it turns a field like
// assets[3] into the file and the field where the value was written. A field that is
// not written anywhere belongs to its nearest written parent.
func (m *merger) fields(doc *yaml.Node) func(field, why string) error {
	index := map[string]origin{}
	var visit func(node *yaml.Node, field string)
	visit = func(node *yaml.Node, field string) {
		index[field] = m.origins[node]
		for i, item := range node.Content {
			switch {
			case node.Kind == yaml.SequenceNode:
				visit(item, fmt.Sprintf("%s[%d]", field, i))
			case i%2 == 1:
				visit(item, joinField(field, node.Content[i-1].Value))
			}
		}
	}
	visit(doc, "")
	return func(field, why string) error {
		at := field
		o, ok := index[at]
		for !ok {
			at = at[:max(strings.LastIndexAny(at, ".["), 0)]
			o, ok = index[at]
		}
		o.field = strings.TrimPrefix(o.field+field[len(at):], ".")
		return m.report(o, why)
	}
}

// validateMerged checks what only a merged recipe has. The stage and the build
// arguments of the variant are checked in the recipe they are merged into.
func (r *Recipe) validateMerged(bad func(field, why string) error) error {
	for i, c := range r.Checks {
		field := fmt.Sprintf("checks[%d]", i)
		pattern, err := regexp.Compile(c.Pattern)
		if err != nil || c.Pattern == "" {
			return bad(field+".pattern", "must be a regular expression")
		}
		if !pattern.MatchString(c.Value) {
			return bad(field+".value", fmt.Sprintf("%q does not match %s",
				c.Value, c.Pattern))
		}
	}
	if r.AppImage == nil || r.AppImage.Variant == nil {
		return nil
	}
	v := r.AppImage.Variant
	if v.TagSuffix != "" && !suffixValue.MatchString(v.TagSuffix) {
		return bad("appimage.variant.tag_suffix", "must look like -appimage")
	}
	if r.appImage {
		r.TagSuffix = v.TagSuffix
	}
	return nil
}

// ImageName is the name of the main image in the tags of the loaded variant.
func (r *Recipe) ImageName() string {
	return r.Name + r.TagSuffix
}

// child returns the value of a key, or nil when node is no mapping or lacks the key.
func child(node *yaml.Node, key string) *yaml.Node {
	if i := valueIndex(node, key); i > 0 {
		return node.Content[i]
	}
	return nil
}

// valueIndex returns the index of the value of a key in node.Content, or -1.
func valueIndex(node *yaml.Node, key string) int {
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				return i + 1
			}
		}
	}
	return -1
}
func joinField(field, key string) string {
	return strings.TrimPrefix(field+"."+key, ".")
}
