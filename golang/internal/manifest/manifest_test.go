package manifest

// cspell:ignore appimage devx dmisu

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// validRecipe sets every field once; the shell builder defaults fill the rest.
var validRecipe = "version: '006'\ndepends: [base]\npython: 3.14.8\n" +
	"assets: ['_shared/sudoers:_shared/sudoers', '_shared/install/ansible/:_shared', " +
	"'_shared/parts/*/:_shared/parts', '_shared/parts/*:_shared/parts']\n" +
	"upstream: [{url: 'https://example.test/up.git', ref: v1.0.0, commit: " +
	strings.Repeat("a", 40) + ", depth: 1, submodules: [third-party/dht]}]\n" +
	"profile: {git_config: _shared/profile/config}\n" +
	"downloads: [{url: 'https://example.test/a.tar.xz', sha256: " +
	strings.Repeat("b", 64) + ", dest: _shared/downloads/a.tar.xz}]\n" +
	"extract: [{archive: _shared/downloads/a.tar.xz, dest: _shared/upstream/a, " +
	"strip: 1, clean: _shared/upstream/a}]\n" +
	"files: [{path: _shared/upstream/versions.env, content: \"A='1'\\n\"}]\n" +
	"copy: [{src: files, dst: _shared/upstream/files, replace: true}]\n" +
	"patches: {target: _shared/upstream, strict: true}\nprepare: [prepare.sh]\n" +
	"file: _shared/Dockerfile\nstage: ansible\nplatform: linux/amd64\n" +
	"build_args: {BASE_IMAGE: 'mirror.gcr.io/ubuntu:24.04'}\n" +
	"build_args_env: [ANDROID_SDK_REPOSITORY]\n" +
	"extra_images: [{name: docker-app, stage: docker}]\n" +
	"appimage: {image: 'localhost/app:local', script: ansible/build-appimage.sh}\n"

// tree writes the files below a new repository root.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// link makes the symlink name below the repository root.
func link(t *testing.T, root, name, target string) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
}
func TestLoad(t *testing.T) {
	root := tree(t, map[string]string{"sources/app/build.yaml": validRecipe})
	r, err := Load(root, "app")
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "app" || r.Version != "006" || !*r.Container || r.Context != "." ||
		r.Upstream[0].Dir != "_shared/upstream" || r.Patches.Dir != "patches" ||
		r.Assets[1].Source != "_shared/install/ansible" || r.Assets[1].Kind != AssetDir ||
		r.Assets[2].Source != "_shared/parts/*" || r.Assets[2].Kind != AssetGlobDirs ||
		r.Assets[3].Source != "_shared/parts/*" || r.Assets[3].Kind != AssetGlob ||
		r.Files[0].Content != "A='1'\n" {
		t.Fatalf("%+v", r)
	}
	profile := Checkout{
		URL:       "https://github.com/raven428/profile.git",
		Ref:       "master",
		Dir:       "_shared/profile-dmisu",
		GitConfig: "_shared/profile/config",
	}
	if !reflect.DeepEqual(*r.Profile, profile) {
		t.Fatalf("%+v", *r.Profile)
	}
	file := filepath.Join(root, "sources", "app", "build.yaml")
	data := []byte(validRecipe + "container: false\n")
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if r, err = Load(root, "app"); err != nil || *r.Container {
		t.Fatal(r, err)
	}
}
func TestLoadErrors(t *testing.T) {
	for _, tt := range []struct{ name, recipe, want string }{
		{"version", "python: 3.11.17\n", "version"},
		{"unknown field", "bogus: 1\n", "build.yaml: bogus: line 2: field not found"},
		{"two documents", "---\n---\n", "exactly one YAML document"},
		{"empty field", "container:\n", "build.yaml: container: line 2: must not be empty"},
		{
			"empty nested",
			"profile: {git_config: c, ref: null}\n",
			"profile.ref: line 2: must not be empty",
		},
		{
			"download host",
			"downloads: [{url: 'http://:80/a', sha256: " + strings.Repeat("b", 64) +
				", dest: _shared/a}]\n",
			"downloads[0].url",
		},
		{
			"shallow commit",
			"upstream: [{url: u, ref: " + strings.Repeat("A", 40) + ", depth: 1}]\n",
			"upstream[0].ref",
		},
		{
			"asset mapping",
			"assets: [{assets: a}]\n",
			"assets[0].assets: line 2: field not found",
		},
		{"asset dest", "assets: ['a.sh:files/a.sh']\n", "assets[0]"},
		{"asset escape", "assets: ['../a.sh:_shared/a.sh']\n", "assets[0]"},
		{"depends twice", "depends: [a, a]\n", "depends[1]"},
		{"appimage pair", "appimage: {image: i}\n", "appimage: image and script"},
		{
			"extra image twice",
			"extra_images: [{name: d, stage: s}, {name: d, stage: s}]\n",
			"extra_images[1].name",
		},
		{"extra image main", "extra_images: [{name: x, stage: s}]\n", "extra_images[0]"},
		{
			"upstream dir",
			"upstream: [{url: u, ref: r}, {url: u, ref: r}]\n",
			"upstream[0].dir",
		},
		{
			"upstream overlap",
			"upstream:\n  - {url: u, ref: r, dir: _shared/up}\n" +
				"  - {url: u, ref: r, dir: _shared/up/sub}\n",
			"upstream[1].dir: overlaps upstream[0].dir",
		},
		{"commit", "upstream: [{url: u, ref: r, commit: abc}]\n", "upstream[0].commit"},
		{"shared itself", "upstream: [{url: u, ref: r, dir: _shared/}]\n", "upstream[0].dir"},
		{"shared dot", "upstream: [{url: u, ref: r, dir: _shared/.}]\n", "upstream[0].dir"},
		{
			"clean shared",
			"extract: [{archive: a.tar, dest: _shared/a, clean: _shared/}]\n",
			"extract[0].clean",
		},
		{
			"unclean overlap",
			"upstream:\n  - {url: u, ref: r, dir: _shared/up/}\n" +
				"  - {url: u, ref: r, dir: _shared/up/sub}\n",
			"upstream[0].dir",
		},
		{"profile config", "profile: {}\n", "profile.git_config"},
		{
			"profile overlap",
			"upstream: [{url: u, ref: r, dir: _shared/p}]\n" +
				"profile: {dir: _shared/p, git_config: c}\n",
			"profile.dir",
		},
		{"null list item", "depends: [a, ~]\n", "depends[1]: line 2: must not be empty"},
		{
			"empty list item",
			"depends:\n  - a\n  -\n",
			"depends[1]: line 4: must not be empty",
		},
		{"nested list", "depends: [[a]]\n", "depends[0]: line 2: cannot unmarshal !!seq"},
		{
			"null in mapping list",
			"upstream: [{url: u, ref: r}, ~]\n",
			"upstream[1]: line 2: must not be empty",
		},
		{"null map value", "build_args: {A: ~}\n", "build_args.A: line 2: must not be empty"},
		{"type", "container: 0\n", "build.yaml: container: line 2: cannot unmarshal !!int"},
		{
			"list type",
			"depends: base\n",
			"build.yaml: depends: line 2: cannot unmarshal !!str",
		},
		{
			"nested type",
			"upstream: [{url: u, ref: r, depth: x}]\n",
			"upstream[0].depth: line 2: cannot unmarshal !!str",
		},
		{
			"nested unknown field",
			"upstream: [{url: u, ref: r, bogus: 1}]\n",
			"upstream[0].bogus: line 2: field not found",
		},
		{
			"profile unknown field",
			"profile: {git_config: c, bogus: 1}\n",
			"profile.bogus: line 2: field not found",
		},
		{
			"list item type",
			"depends: [{a: b}]\n",
			"depends[0]: line 2: cannot unmarshal !!map",
		},
		{
			"map value type",
			"build_args: {A: [x]}\n",
			"build_args.A: line 2: cannot unmarshal !!seq",
		},
		{
			"map key twice",
			"build_args: {A: x, A: y}\n",
			"build_args.A: line 2: field repeated",
		},
		{"field twice", "stage: a\nstage: b\n", "build.yaml: stage: line 3: field repeated"},
		{"name field", "name: x\n", "build.yaml: name: line 2: field not found"},
		{"glob without dest", "assets: ['_shared/parts/*']\n", "assets[0]"},
		{"glob dirs without dest", "assets: ['_shared/parts/*/']\n", "assets[0]"},
		{"python space", "python: '3.11 1'\n", "python"},
		{"python slash", "python: '3.11/1'\n", "python"},
		{"python empty part", "python: '3..1'\n", "python"},
		{"python dot", "python: '3.11.'\n", "python"},
		{"python word", "python: '3.11.x'\n", "python"},
		{
			"asset into checkout",
			"assets: ['a.sh:_shared/upstream']\nupstream: [{url: u, ref: r}]\n",
			"assets[0]: the destination is inside upstream[0].dir",
		},
		{
			"asset inside checkout",
			"assets: ['a.sh:_shared/up/sub/a.sh']\n" +
				"upstream: [{url: u, ref: r, dir: _shared/up}]\n",
			"assets[0]: the destination is inside upstream[0].dir",
		},
		{
			"asset inside second checkout",
			"assets: ['a.sh:_shared/b/a.sh']\nupstream:\n" +
				"  - {url: u, ref: r, dir: _shared/a}\n  - {url: u, ref: r, dir: _shared/b}\n",
			"assets[0]: the destination is inside upstream[1].dir",
		},
		{
			"asset into profile",
			"assets: ['a.sh:_shared/profile-dmisu/a.sh']\nprofile: {git_config: c}\n",
			"assets[0]: the destination is inside profile.dir",
		},
		{
			"asset into profile dir",
			"assets: ['a.sh:_shared/p']\nprofile: {git_config: c, dir: _shared/p}\n",
			"assets[0]: the destination is inside profile.dir",
		},
		{
			"key sequence",
			"build_args: {[foo]: bar}\n",
			"build.yaml: build_args.(key): line 2: a key must be a non-empty scalar",
		},
		{
			"key mapping",
			"build_args:\n  ? {a: b}\n  : c\n",
			"build.yaml: build_args.(key): line 3: a key must be a non-empty scalar",
		},
		{
			"key null",
			"build_args:\n  ? ~\n  : x\n",
			"build.yaml: build_args.(key): line 3: a key must be a non-empty scalar",
		},
		{
			"key null short",
			"build_args:\n  ~: x\n",
			"build.yaml: build_args.(key): line 3: a key must be a non-empty scalar",
		},
		{
			"key null field",
			"~: x\n",
			"build.yaml: (key): line 2: a key must be a non-empty scalar",
		},
		{
			"key tagged int",
			"build_args:\n  ? !!int abc\n  : x\n",
			"build.yaml: build_args.abc: line 3: yaml: cannot decode",
		},
		{
			"key number",
			"build_args: {1: x}\n",
			"build.yaml: build_args.1: must be a build argument",
		},
		{
			"key alias to sequence",
			"depends: &s [a]\nbuild_args: {*s : x}\n",
			"build.yaml: build_args.(key): line 3: a key must be a non-empty scalar",
		},
		{
			"key alias to unknown field",
			"depends: [&a bogus]\n*a : 1\n",
			"build.yaml: bogus: line 3: field not found",
		},
		{"key empty", "\"\": x\n", "build.yaml: \"\": line 2: field not found"},
		{
			"key empty nested",
			"profile: {git_config: c, \"\": x}\n",
			"profile.\"\": line 2: field not found",
		},
		{"key empty map", "build_args: {\"\": x}\n", "build_args.\"\": must be a build"},
		{"key dash", "\"-\": x\n", "build.yaml: -: line 2: field not found"},
		{
			"merge top",
			"<<: {stage: a}\n",
			"build.yaml: <<: line 2: merge keys are not supported",
		},
		{
			"merge nested",
			"profile: {git_config: c, <<: {ref: a}}\n",
			"profile.<<: line 2: merge keys are not supported",
		},
		{
			"merge map",
			"build_args: {<<: {A: x}}\n",
			"build_args.<<: line 2: merge keys are not supported",
		},
		{"python dev word", "python: 3.15-devx\n", "python"},
		{"python only dev", "python: -dev\n", "python"},
		{"python one number dev", "python: 3-dev\n", "python"},
		{"python dev suffix twice", "python: 3.15-dev-dev\n", "python"},
		{"build arg", "build_args: {TAG: x}\n", "build_args.TAG"},
		{"patches target", "patches: {target: up}\n", "patches.target"},
		{"copy dst", "copy: [{src: files, dst: _shared}]\n", "copy[0].dst"},
		{
			"download sha",
			"downloads: [{url: 'https://e.test/a', sha256: x, dest: _shared/a}]\n",
			"downloads[0].sha256",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"sources/x/build.yaml": tt.recipe}
			if tt.name != "version" {
				files["sources/x/build.yaml"] = "version: '1'\n" + tt.recipe
			}
			_, err := Load(tree(t, files), "x")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}
func TestLoadFileErrors(t *testing.T) {
	for _, tt := range []struct{ name, recipe, want string }{
		{"root list", "- a\n", "build.yaml: line 1: a recipe is a mapping of fields"},
		{"root scalar", "a\n", "build.yaml: line 1: a recipe is a mapping of fields"},
		{"syntax", "version: [\n", "build.yaml: yaml: line"},
		{"two documents", "version: '1'\n---\nversion: '2'\n", "exactly one YAML document"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := tree(t, map[string]string{"sources/x/build.yaml": tt.recipe})
			_, err := Load(root, "x")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}
func TestLoadAll(t *testing.T) {
	for _, files := range []map[string]string{nil, {"sources/doc/README.md": "x\n"}} {
		if recipes, err := LoadAll(tree(t, files)); err != nil || len(recipes) != 0 {
			t.Fatal(recipes, err)
		}
	}
	files := map[string]string{
		"sources/app/build.yaml":  strings.Replace(validRecipe, "[base]", "[base, b]", 1),
		"sources/base/build.yaml": "version: '1'\n",
		"sources/b/build.yaml":    "version: '1'\ndepends: [base]\n",
	}
	if recipes, err := LoadAll(tree(t, files)); err != nil || len(recipes) != 3 {
		t.Fatal(recipes, err)
	}
	for _, tt := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			"unknown depends",
			map[string]string{"sources/a/build.yaml": "version: '1'\ndepends: [nope]\n"},
			[]string{"sources/a/build.yaml: depends[0]: no recipe sources/nope/build.yaml"},
		},
		{
			"depends cycle",
			map[string]string{
				"sources/a/build.yaml": "version: '1'\ndepends: [b]\n",
				"sources/b/build.yaml": "version: '1'\ndepends: [a]\n",
			},
			[]string{"depends: cycle among a, b"},
		},
		{
			"two cycles",
			map[string]string{
				"sources/a/build.yaml": "version: '1'\ndepends: [b]\n",
				"sources/b/build.yaml": "version: '1'\ndepends: [a]\n",
				"sources/c/build.yaml": "version: '1'\ndepends: [c]\n",
			},
			[]string{"depends: cycle among a, b\n", "depends: cycle among c"},
		},
		{
			"cycles in one group",
			map[string]string{
				"sources/a/build.yaml": "version: '1'\ndepends: [b, c]\n",
				"sources/b/build.yaml": "version: '1'\ndepends: [c]\n",
				"sources/c/build.yaml": "version: 'bad version'\ndepends: [a]\n",
			},
			[]string{"sources/c/build.yaml: version", "depends: cycle among a, b, c"},
		},
		{
			"cycle through a broken recipe",
			map[string]string{
				"sources/a/build.yaml": "version: '1'\ndepends: [b]\n",
				"sources/b/build.yaml": "version: '1'\nbogus: 1\ndepends: [a]\n",
			},
			[]string{
				"b/build.yaml: bogus: line 2: field not found",
				"depends: cycle among a, b",
			},
		},
		{
			"dangling recipe",
			map[string]string{"sources/a/.keep": ""},
			[]string{"sources/a/build.yaml"},
		},
		{
			"recipe directory",
			map[string]string{"sources/a/build.yaml/x": "x\n"},
			[]string{"sources/a/build.yaml: not a regular file"},
		},
		{
			"depends itself",
			map[string]string{"sources/a/build.yaml": "version: '1'\ndepends: [a]\n"},
			[]string{"depends: cycle among a"},
		},
		{
			"every error",
			map[string]string{
				"sources/a/build.yaml": "version: '1'\nstage: 'bad stage'\n",
				"sources/b/build.yaml": "version: '1'\nbogus: 1\n",
			},
			[]string{"sources/a/build.yaml: stage", "sources/b/build.yaml"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := tree(t, tt.files)
			if tt.name == "dangling recipe" {
				link := filepath.Join(root, "sources", "a", "build.yaml")
				if err := os.Symlink("missing.yaml", link); err != nil {
					t.Fatal(err)
				}
			}
			_, err := LoadAll(root)
			for _, want := range tt.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("got %v, want %q", err, want)
				}
			}
		})
	}
}

// good is the shortest valid recipe.
const good = "version: '1'\n"

func TestLoadAllReportsEverything(t *testing.T) {
	for _, tt := range []struct {
		name          string
		files, links  map[string]string
		want, notWant []string
	}{
		{
			"directory recipe and siblings",
			map[string]string{
				"sources/a/build.yaml/x": "x\n",
				"sources/b/build.yaml":   good + "bogus: 1\n",
				"sources/c/build.yaml":   good + "depends: [d]\n",
				"sources/d/build.yaml":   good + "depends: [c]\n",
			},
			nil,
			[]string{
				"sources/a/build.yaml: not a regular file",
				"sources/b/build.yaml: bogus: line 2: field not found",
				"depends: cycle among c, d",
			},
			nil,
		},
		{
			"dangling recipe and siblings",
			map[string]string{
				"sources/b/build.yaml": good + "bogus: 1\n",
				"sources/c/build.yaml": good + "depends: [c]\n",
			},
			map[string]string{"sources/a/build.yaml": "missing.yaml"},
			[]string{
				"sources/a/build.yaml",
				"sources/b/build.yaml: bogus: line 2: field not found",
				"depends: cycle among c",
			},
			nil,
		},
		{
			"directory behind a recipe link",
			map[string]string{"elsewhere/dir/x": "x\n", "sources/b/build.yaml": good},
			map[string]string{"sources/a/build.yaml": "../../elsewhere/dir"},
			[]string{"sources/a/build.yaml: not a regular file"},
			nil,
		},
		{
			"source directory link",
			map[string]string{"elsewhere/real/build.yaml": good + "bogus: 1\n"},
			map[string]string{"sources/lnk": "../elsewhere/real"},
			[]string{"sources/lnk/build.yaml: bogus: line 2: field not found"},
			nil,
		},
		{
			"extra image is a source",
			map[string]string{
				"sources/a/build.yaml": good + "extra_images: [{name: b, stage: s}]\n",
				"sources/b/build.yaml": good,
			},
			nil,
			[]string{"sources/a/build.yaml: extra_images[0].name: is the name of source b"},
			nil,
		},
		{
			"extra image of another recipe",
			map[string]string{
				"sources/c/build.yaml": good + "extra_images: [{name: i, stage: s}]\n",
				"sources/a/build.yaml": good +
					"extra_images: [{name: x, stage: s}, {name: i, stage: s}]\n",
				"sources/b/build.yaml": good + "extra_images: [{name: i, stage: s}]\n",
			},
			nil,
			[]string{
				"sources/b/build.yaml: extra_images[0].name: is also an extra image of a",
				"sources/c/build.yaml: extra_images[0].name: is also an extra image of a",
			},
			[]string{"sources/a/build.yaml: extra_images"},
		},
		{
			"extra image of a broken recipe",
			map[string]string{
				"sources/a/build.yaml": good + "stage: 'bad stage'\n" +
					"extra_images: [{name: i, stage: s}]\n",
				"sources/b/build.yaml": good + "extra_images: [{name: i, stage: s}]\n",
			},
			nil,
			[]string{"sources/b/build.yaml: extra_images[0].name: is also an extra image of a"},
			nil,
		},
		{
			"source named in capitals",
			map[string]string{"sources/Foo/build.yaml": good},
			nil,
			[]string{"sources/Foo/build.yaml: name:"},
			nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := tree(t, tt.files)
			for name, target := range tt.links {
				link(t, root, name, target)
			}
			_, err := LoadAll(root)
			if err == nil {
				t.Fatal("no error")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("got %v, want %q", err, want)
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(err.Error(), notWant) {
					t.Errorf("got %v, unwanted %q", err, notWant)
				}
			}
		})
	}
}
func TestLoadAllSymlinks(t *testing.T) {
	root := tree(t, map[string]string{
		"elsewhere/real/build.yaml": good,
		"elsewhere/file.txt":        "x\n",
	})
	link(t, root, "sources/lnk", "../elsewhere/real")
	link(t, root, "sources/file", "../elsewhere/file.txt")
	link(t, root, "sources/gone", "../elsewhere/missing")
	names, err := Names(root)
	if err != nil || !reflect.DeepEqual(names, []string{"lnk"}) {
		t.Fatal(names, err)
	}
	if recipes, err := LoadAll(root); err != nil || len(recipes) != 1 {
		t.Fatal(recipes, err)
	}
}
func TestLoadValues(t *testing.T) {
	for _, tt := range []struct{ name, recipe string }{
		{"python rc", "python: 3.15.0rc1\n"},
		{"python free threaded", "python: 3.13t\n"},
		{"python alpha", "python: 3.14.0a2\n"},
		{"python beta free threaded", "python: 3.13.0b1t\n"},
		{"python plain", "python: 3.11.17\n"},
		{"python dev", "python: 3.15-dev\n"},
		{"python dev three numbers", "python: 3.14.1-dev\n"},
		{"key through alias", "depends: [&a foo]\nbuild_args: {*a : x}\n"},
		{"asset beside checkout", "assets: ['a.sh:_shared/upstream2/a.sh']\n" +
			"upstream: [{url: u, ref: r}]\n"},
		{"asset above checkout", "assets: ['a.sh:_shared']\nupstream: [{url: u, ref: r}]\n"},
		{"asset beside profile", "assets: ['a.sh:_shared/profile-dmisu2/a.sh']\n" +
			"profile: {git_config: c}\n"},
		{"glob with dest", "assets: ['_shared/p/*:_shared/p', '_shared/q/*/:_shared/q']\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Load(tree(t, map[string]string{
				"sources/ansible-06/build.yaml": good + tt.recipe,
			}), "ansible-06"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestAsset_parse(t *testing.T) {
	for _, tt := range []struct {
		line, source, dest string
		kind               AssetKind
	}{
		{"_shared/sudoers:_shared/sudoers", "_shared/sudoers", "_shared/sudoers", AssetFile},
		{"podman.sh:_shared/podman.sh", "podman.sh", "_shared/podman.sh", AssetFile},
		{"_shared/install/ansible/:_shared", "_shared/install/ansible", "_shared", AssetDir},
		{"./_shared/test/coding/", "_shared/test/coding", "_shared/test/coding", AssetDir},
		{"_shared/a/**/*.c:_shared/c", "_shared/a/**/*.c", "_shared/c", AssetGlob},
		{"_shared/a:", "_shared/a", "_shared/a", AssetFile},
		{"_shared/p/*/:_shared/p", "_shared/p/*", "_shared/p", AssetGlobDirs},
		{"_shared/p/*:_shared/p", "_shared/p/*", "_shared/p", AssetGlob},
	} {
		a := Asset{line: tt.line}
		if why := a.parse(); why != "" || a.Source != tt.source || a.Dest != tt.dest ||
			a.Kind != tt.kind {
			t.Errorf("%s: %+v %s", tt.line, a, why)
		}
	}
}
