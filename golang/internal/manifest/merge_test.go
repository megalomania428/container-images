package manifest

// cspell:ignore appimage includer trixie

import (
	"cmp"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/megalomania428/container-images/golang/internal/images"
)

const pgFragment = `checks:
- {value: '${PG_JIT}', pattern: '^[01]$'}
- {value: '${TAG}', pattern: '^postgres${PG_MAJOR}-.+$'}
stage: ${PG_SOURCE}
file: _shared/Dockerfile
assets: ['_shared/install/postgres/:_shared']
build_args: {PG_MAJOR: '${PG_MAJOR}', BASE_IMAGE: debian}
appimage: {image: 'localhost/${TAG}:local', script: postgres/build-appimage.sh}
`

const downloadDigest = "0000000000000000000000000000000000000000000000000000000000000000"

const ansibleFragment = `stage: ansible
build_args: {BASE_IMAGE: 'ubuntu:24.04', KEEP: x}
assets:
- _shared/install/ansible/:_shared
- {asset: 'podman.sh:_shared/podman.sh', when: container}
- {asset: 'old.sh:_shared/old.sh', when: appimage}
downloads:
- {url: 'https://example.test/common', dest: _shared/common,
sha256: ` + downloadDigest + `}
- {url: 'https://example.test/container', dest: _shared/container,
sha256: ` + downloadDigest + `, when: container}
- {url: 'https://example.test/appimage', dest: _shared/appimage,
sha256: ` + downloadDigest + `, when: appimage}
extra_images: [{name: 'docker-${TAG}', stage: docker, when: container}]
appimage: {image: 'localhost/${TAG}-appimage:local',
script: ansible/build-appimage.sh,
variant: {stage: builder, build_args: {BASE_IMAGE: 'ubuntu:18.04'},
tag_suffix: -appimage}}
tests: {post: {image: 'docker-${TAG}', steps: ['echo ${HOME}']}}
`

func sources(assets []Asset) string {
	var lines []string
	for _, a := range assets {
		lines = append(lines, a.Source)
	}
	return strings.Join(lines, " ")
}
func TestLoadFragment(t *testing.T) {
	root := tree(t, map[string]string{
		"_shared/recipes/pg.yaml": pgFragment,
		"sources/postgres17-debian13/build.yaml": "include: [pg]\nversion: 003\n" +
			"params: {PG_MAJOR: 17, PG_JIT: 0, PG_SOURCE: apt}\n" +
			"assets: ['podman.sh:_shared/podman.sh']\n" +
			"build_args: {BASE_IMAGE: trixie, VERSION: 'x-${IMAGE_VER}'," +
			" DATE: '${BUILD_DATE}', FROM: '${REGISTRY}/a'}\n",
	})
	t.Setenv("GANTRY_REGISTRY", "r.test")
	r, err := Load(root, "postgres17-debian13")
	if err != nil {
		t.Fatal(err)
	}
	date := r.BuildArgs["DATE"]
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`).MatchString(date) {
		t.Errorf("BUILD_DATE %q", date)
	}
	args := map[string]string{
		"PG_MAJOR":   "17",
		"BASE_IMAGE": "trixie",
		"VERSION":    "x-003",
		"DATE":       date,
		"FROM":       "r.test/a",
	}
	if !reflect.DeepEqual(r.BuildArgs, args) || r.Stage != "apt" || r.Version != "003" ||
		r.AppImage.Image != "localhost/postgres17-debian13:local" ||
		sources(r.Assets) != "_shared/install/postgres podman.sh" ||
		!reflect.DeepEqual(r.Include, []string{"pg"}) || r.Params["PG_JIT"] != "0" {
		t.Fatalf("%+v", r)
	}
}
func TestLoadVariant(t *testing.T) {
	root := tree(t, map[string]string{
		"_shared/recipes/ansible.yaml": ansibleFragment,
		"sources/ansible-11/build.yaml": good + "include: [ansible]\n" +
			"build_args: {OWN: y}\n",
	})
	r, err := Load(root, "ansible-11")
	if err != nil {
		t.Fatal(err)
	}
	if r.ImageName() != "ansible-11" || r.Stage != "ansible" ||
		r.BuildArgs["BASE_IMAGE"] != "ubuntu:24.04" ||
		sources(r.Assets) != "_shared/install/ansible podman.sh" ||
		len(r.ExtraImages) != 1 || r.ExtraImages[0].Name != "docker-ansible-11" ||
		r.Jobs[0].Image != "docker-ansible-11" || r.Jobs[0].Steps[0] != "echo ${HOME}" {
		t.Fatalf("%+v", r)
	}
	commonDownload := Download{URL: "https://example.test/common", Dest: "_shared/common",
		SHA256: downloadDigest}
	containerDownload := Download{URL: "https://example.test/container",
		Dest: "_shared/container", SHA256: downloadDigest, When: "container"}
	if !reflect.DeepEqual(r.Downloads, []Download{commonDownload, containerDownload}) {
		t.Fatalf("container downloads: %+v", r.Downloads)
	}
	r, err = Load(root, "ansible-11", WithAppImage())
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]string{"BASE_IMAGE": "ubuntu:18.04", "KEEP": "x", "OWN": "y"}
	if r.ImageName() != "ansible-11-appimage" || r.Name != "ansible-11" ||
		r.Stage != "builder" || !reflect.DeepEqual(r.BuildArgs, args) ||
		sources(r.Assets) != "_shared/install/ansible old.sh" || len(r.ExtraImages) != 0 ||
		r.AppImage.Image != "localhost/ansible-11-appimage:local" {
		t.Fatalf("%+v", r)
	}
	appDownload := Download{URL: "https://example.test/appimage", Dest: "_shared/appimage",
		SHA256: downloadDigest, When: "appimage"}
	if !reflect.DeepEqual(r.Downloads, []Download{commonDownload, appDownload}) {
		t.Fatalf("AppImage downloads: %+v", r.Downloads)
	}
	if _, err := LoadAll(root); err != nil {
		t.Fatal(err)
	}
}

// A fragment reached twice is merged once, a nested one is overridden by its includer
// and an anchor shared by two fields is not changed through one of them.
func TestLoadNested(t *testing.T) {
	root := tree(t, map[string]string{
		"_shared/recipes/base.yaml": "stage: base\ndepends: [x]\n" +
			"build_args: &a {A: '1'}\nparams: *a\n",
		"_shared/recipes/one.yaml": "include: [base]\nstage: one\n",
		"_shared/recipes/two.yaml": "include: [base]\nfile: two\n",
		"_shared/recipes/top.yaml": "include: [one]\nstage: top\n",
		"sources/app/build.yaml":   good + "include: [one, two]\nbuild_args: {A: '2'}\n",
		"sources/base-first/build.yaml": good +
			"include: [base, one, two]\nbuild_args: {A: '2'}\n",
		"sources/deep/build.yaml": good +
			"include: [base, top, two]\nbuild_args: {A: '2'}\n",
	})
	for _, tt := range []struct {
		name, stage string
		include     []string
	}{
		{"app", "one", []string{"one", "base", "two"}},
		{"base-first", "one", []string{"base", "one", "two"}},
		{"deep", "top", []string{"base", "top", "one", "two"}},
	} {
		r, err := Load(root, tt.name)
		if err != nil {
			t.Fatal(err)
		}
		if r.Stage != tt.stage || r.File != "two" || len(r.Depends) != 1 ||
			!reflect.DeepEqual(r.Include, tt.include) ||
			r.BuildArgs["A"] != "2" || r.Params["A"] != "1" {
			t.Fatalf("%s: %+v", tt.name, r)
		}
	}
}
func TestLoadMergeErrors(t *testing.T) {
	const fragment, second = "_shared/recipes/f.yaml", "_shared/recipes/g.yaml"
	const app = "appimage: {image: i, script: s.sh}\n"
	for _, tt := range []struct {
		name, recipe, f, g string
		want               []string
	}{
		{
			"no fragment", "include: [nope]\n", "", "",
			[]string{"build.yaml: include[0]: line 2: no fragment _shared/recipes/nope.yaml"},
		},
		{
			"fragment name", "include: ['../f']\n", "", "",
			[]string{"build.yaml: include[0]: line 2: must be the name of a fragment"},
		},
		{
			"cycle", "include: [f]\n", "include: [g]\n", "stage: a\ninclude: [f]\n",
			[]string{second + ": include[0]: line 2: include cycle f -> g -> f"},
		},
		{
			"fragment field", "include: [f]\n", "stage: a\nbogus: 1\n", "",
			[]string{fragment + ": bogus: line 2: field not found (in ",
				"sources/x/build.yaml)"},
		},
		{
			"fragment value", "include: [f]\nassets: ['a:_shared/a']\n",
			"assets: ['b:_shared/b', 'c:bad']\n", "",
			[]string{fragment + ": assets[1]: ", "(in ", "sources/x/build.yaml)"},
		},
		{
			"recipe value after a fragment", "include: [f]\nassets: ['a:bad']\n",
			"assets: ['b:_shared/b', 'c:_shared/c']\n", "",
			[]string{"sources/x/build.yaml: assets[0]: "},
		},
		{
			"missing part of a fragment item", "include: [f]\n",
			"extra_images: [{name: a}]\n", "",
			[]string{fragment + ": extra_images[0].stage: must be a stage name"},
		},
		{
			"conflict", "include: [f, g]\nstage: c\n", "stage: a\n", "stage: b\n",
			[]string{second + `: stage: line 1: "b" differs from "a" of `, fragment},
		},
		{
			"unknown depends of a fragment", "include: [f]\n", "depends: [nope]\n", "",
			[]string{fragment + ": depends[0]: no recipe sources/nope/build.yaml"},
		},
		{
			"cycle through a fragment", "include: [f]\nstage: 'bad stage'\n",
			"depends: [x]\n", "",
			[]string{"build.yaml: stage: ",
				fragment + ": depends: cycle among x (in ", "sources/x/build.yaml)"},
		},
		{
			"cycle of a fragment", "include: [f]\n", "depends: [x]\n", "",
			[]string{fragment + ": depends: cycle among x (in ", "sources/x/build.yaml)"},
		},
		{
			"cycle of a nested fragment", "include: [f]\n", "include: [g]\n",
			"depends: [x]\n",
			[]string{second + ": depends: cycle among x (in ", "sources/x/build.yaml)"},
		},
		{
			"reference of the recipe", "depends: ['${TAG}']\n", "", "",
			[]string{"build.yaml: depends: cycle among x"},
		},
		{
			"reference of a fragment", "include: [f]\n", "depends: ['${TAG}']\n", "",
			[]string{fragment + ": depends: cycle among x (in "},
		},
		{
			"reference of a nested fragment", "include: [f]\n", "include: [g]\n",
			"depends: ['${TAG}']\n",
			[]string{second + ": depends: cycle among x (in "},
		},
		{
			"first item of a cycle through a param",
			"include: [f]\ndepends: [x]\nparams: {BASE: x}\n",
			"depends: ['${BASE}']\n", "",
			[]string{fragment + ": depends: cycle among x (in "},
		},
		{
			"cycle of a recipe that does not resolve", "include: [f]\nstage: '${NOPE}'\n",
			"depends: [x]\n", "",
			[]string{fragment + ": depends: cycle among x (in "},
		},
		{
			"first item of a cycle", "include: [f]\ndepends: [x]\n", "depends: [x]\n", "",
			[]string{fragment + ": depends: cycle among x (in "},
		},
		{
			"first item of an unresolved cycle",
			"include: [f]\ndepends: [x]\nstage: '${NOPE}'\n", "depends: [x]\n", "",
			[]string{fragment + ": depends: cycle among x (in "},
		},
		{
			"unknown reference", "stage: 'a${NOPE}'\n", "", "",
			[]string{"build.yaml: stage: line 2: unknown reference ${NOPE}"},
		},
		{
			"open reference", "stage: 'a${TAG'\n", "", "",
			[]string{"build.yaml: stage: line 2: unknown reference ${TAG"},
		},
		{
			"reserved param", "params: {TAG: a}\n", "", "",
			[]string{"build.yaml: params.TAG: line 2: must be a NAME other than TAG"},
		},
		{
			"reference in a param", "params: {A: '${TAG}'}\n", "", "",
			[]string{"build.yaml: params.A: line 2: a param cannot have a reference"},
		},
		{
			"check", "include: [f]\nparams: {A: '2'}\n",
			"checks: [{value: '${A}', pattern: '^[01]$'}]\n", "",
			[]string{fragment + `: checks[0].value: "2" does not match ^[01]$ (in `},
		},
		{
			"check pattern", "checks: [{value: a, pattern: '['}]\n", "", "",
			[]string{"build.yaml: checks[0].pattern: must be a regular expression"},
		},
		{
			"when", app + "assets: [{asset: 'a:_shared/a', when: never}]\n", "", "",
			[]string{"assets[0].when: line 3: must be container or appimage"},
		},
		{
			"when without appimage", "assets: [{asset: 'a:_shared/a', when: appimage}]\n",
			"", "", []string{"assets[0].when: line 2: the recipe builds no AppImage"},
		},
		{
			"download when", app + "downloads: [{url: 'https://example.test/file', " +
				"dest: _shared/file, sha256: " + downloadDigest + ", when: never}]\n", "", "",
			[]string{"downloads[0].when: line 3: must be container or appimage"},
		},
		{
			"download when without appimage", "downloads: [{url: 'https://example.test/file', " +
				"dest: _shared/file, sha256: " + downloadDigest + ", when: appimage}]\n",
			"", "", []string{"downloads[0].when: line 2: the recipe builds no AppImage"},
		},
		{
			"when alone", "assets: [{when: container}]\n", "", "",
			[]string{"assets[0]: line 2: asset is required"},
		},
		{
			"broken variant", "appimage: {image: i, script: s, variant: {stage: 'a b'}}\n",
			"", "", []string{"build.yaml: appimage.variant.stage: must be a stage name"},
		},
		{
			"variant key", "appimage: {image: i, script: s, variant: {file: a}}\n", "", "",
			[]string{"build.yaml: appimage.variant.file: line 2: field not found"},
		},
		{
			"variant suffix", "appimage: {image: i, script: s, variant: {tag_suffix: a}}\n",
			"", "", []string{"build.yaml: appimage.variant.tag_suffix: must look like"},
		},
		{"fraction", "tests: {post: {timeout: 1.5, steps: [a]}}\n", "", "",
			[]string{"build.yaml: tests.post.timeout: line 2: must be an integer"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"sources/x/build.yaml": good + tt.recipe}
			if tt.f != "" {
				files[fragment] = tt.f
			}
			if tt.g != "" {
				files[second] = tt.g
			}
			_, err := LoadAll(tree(t, files))
			for _, want := range tt.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("got %v, want %q", err, want)
				}
			}
		})
	}
	const want = "build.yaml: appimage: the recipe builds no AppImage"
	root := tree(t, map[string]string{"sources/x/build.yaml": good})
	if _, err := Load(root, "x", WithAppImage()); err == nil ||
		!strings.Contains(err.Error(), want) {
		t.Fatal(err)
	}
}
func TestLoadAllFragmentCycle(t *testing.T) {
	for _, tt := range []struct {
		name, fragment, recipe string
		want                   []string
	}{
		{
			"names", "depends: [y]\n", "include: [f]\n",
			[]string{"_shared/recipes/f.yaml: depends: cycle among x, y (in ",
				"sources/x/build.yaml)"},
		},
		{
			"reference of a fragment", "depends: ['${BASE}']\n",
			"include: [f]\nparams: {BASE: y}\n",
			[]string{"_shared/recipes/f.yaml: depends: cycle among x, y (in ",
				"sources/x/build.yaml)"},
		},
		{
			"reference of the recipe", "", "depends: ['${BASE}']\nparams: {BASE: y}\n",
			[]string{"sources/x/build.yaml: depends: cycle among x, y"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				"sources/x/build.yaml": good + tt.recipe,
				"sources/y/build.yaml": good + "depends: [x]\n",
			}
			if tt.fragment != "" {
				files["_shared/recipes/f.yaml"] = tt.fragment
			}
			_, err := LoadAll(tree(t, files))
			for _, want := range tt.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("got %v, want %q", err, want)
				}
			}
		})
	}
}
func TestLoadRegistry(t *testing.T) {
	root := tree(t, map[string]string{
		"sources/x/build.yaml": good + "build_args: {FROM: '${REGISTRY}/a'}\n" +
			"appimage: {image: '${REGISTRY}/i', script: s.sh}\n",
	})
	for _, tt := range []struct {
		name, env string
		unset     bool
		want      string
	}{
		{"set", "r.test/x", false, "r.test/x"},
		{"empty", "", false, images.DefaultRegistry},
		{"unset", "", true, images.DefaultRegistry},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GANTRY_REGISTRY", tt.env)
			if tt.unset {
				if err := os.Unsetenv("GANTRY_REGISTRY"); err != nil {
					t.Fatal(err)
				}
			}
			e, err := images.FromEnv()
			if err != nil || e.Registry != tt.want {
				t.Fatal(e, err)
			}
			for _, opts := range [][]Option{nil, {WithAppImage()}} {
				r, err := Load(root, "x", opts...)
				if err != nil || r.BuildArgs["FROM"] != e.Registry+"/a" ||
					r.AppImage.Image != e.Registry+"/i" {
					t.Fatal(r, err)
				}
			}
			all, err := LoadAll(root)
			if err != nil || all[0].BuildArgs["FROM"] != e.Registry+"/a" {
				t.Fatal(all, err)
			}
		})
	}
}
func TestLoadWhenParam(t *testing.T) {
	const app = "params: {C: container, A: appimage}\n" +
		"appimage: {image: i, script: s.sh}\n"
	root := tree(t, map[string]string{
		"_shared/recipes/f.yaml": "assets: [{asset: 'f:_shared/f', when: '${C}'}]\n" +
			"extra_images: [{name: fa, stage: s, when: '${A}'}]\n" +
			"downloads: [{url: 'https://example.test/f', dest: _shared/f, " +
			"sha256: " + downloadDigest + ", when: '${C}'}]\n",
		"sources/x/build.yaml": good + app + "include: [f]\n" +
			"assets: [{asset: 'r:_shared/r', when: '${A}'}]\n" +
			"extra_images: [{name: rc, stage: s, when: '${C}'}]\n" +
			"downloads: [{url: 'https://example.test/r', dest: _shared/r, " +
			"sha256: " + downloadDigest + ", when: '${A}'}]\n",
	})
	for _, tt := range []struct {
		name, asset, image string
		opts               []Option
	}{
		{"container", "f", "rc", nil},
		{"appimage", "r", "fa", []Option{WithAppImage()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Load(root, "x", tt.opts...)
			if err != nil {
				t.Fatal(err)
			}
			if sources(r.Assets) != tt.asset || len(r.ExtraImages) != 1 ||
				r.ExtraImages[0].Name != tt.image || len(r.Downloads) != 1 ||
				r.Downloads[0].Dest != "_shared/"+tt.asset || r.Downloads[0].When != tt.name {
				t.Fatalf("%+v", r)
			}
		})
	}
}
func TestLoadWhenErrors(t *testing.T) {
	const app = "appimage: {image: i, script: s.sh}\n"
	for _, tt := range []struct {
		name, recipe, f string
		opts            []Option
		want            string
	}{
		{
			"unknown reference", "assets: [{asset: 'a:_shared/a', when: '${NOPE}'}]\n",
			"", nil, "build.yaml: assets[0].when: line 2: unknown reference ${NOPE}",
		},
		{
			"unknown reference of a fragment", "include: [f]\n",
			"extra_images: [{name: a, stage: s, when: '${NOPE}'}]\n", nil,
			"f.yaml: extra_images[0].when: line 1: unknown reference ${NOPE} (in ",
		},
		{
			"item of the AppImage",
			app + "assets: [{asset: '${NOPE}:_shared/a', when: appimage}]\n", "", nil,
			"build.yaml: assets[0].asset: line 3: unknown reference ${NOPE}",
		},
		{
			"item of the container",
			app + "extra_images: [{name: '${NOPE}', stage: s, when: container}]\n", "",
			[]Option{WithAppImage()},
			"build.yaml: extra_images[0].name: line 3: unknown reference ${NOPE}",
		},
		{
			"download unknown when", app + "downloads: [{url: 'https://example.test/f', " +
				"dest: _shared/f, sha256: " + downloadDigest + ", when: '${NOPE}'}]\n", "",
			nil, "build.yaml: downloads[0].when: line 3: unknown reference ${NOPE}",
		},
		{
			"unused download still expands its url", app + "downloads: [{url: '${NOPE}', " +
				"dest: _shared/f, sha256: " + downloadDigest + ", when: appimage}]\n", "",
			nil, "build.yaml: downloads[0].url: line 3: unknown reference ${NOPE}",
		},
		{
			"value of a param",
			"params: {K: never}\nassets: [{asset: 'a:_shared/a', when: '${K}'}]\n", "",
			nil, "build.yaml: assets[0].when: line 3: must be container or appimage",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"sources/x/build.yaml": good + tt.recipe}
			if tt.f != "" {
				files["_shared/recipes/f.yaml"] = tt.f
			}
			_, err := Load(tree(t, files), "x", tt.opts...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}

// permutations lists every order of the names.
func permutations(names []string) [][]string {
	if len(names) < 2 {
		return [][]string{names}
	}
	var all [][]string
	for i, name := range names {
		rest := slices.Delete(slices.Clone(names), i, i+1)
		for _, tail := range permutations(rest) {
			all = append(all, append([]string{name}, tail...))
		}
	}
	return all
}
func TestLoadIncludeOrder(t *testing.T) {
	type fragment struct{ name, value, include string }
	overridden := []fragment{{"base", "base", ""}, {"one", "one", "base"},
		{"other", "one", ""}, {"top", "", "one, other"}}
	lost := []fragment{{"a", "x", ""}, {"b", "x", ""}, {"c", "y", "b"}}
	nested := []fragment{{"a", "x", ""}, {"b", "y", ""}, {"f", "f", "a, b"}}
	for _, tt := range []struct {
		name      string
		fragments []fragment
		include   []string
		want      string
		clash     []string
	}{
		{"overridden", overridden, []string{"base", "one", "other"}, "one", nil},
		{"overridden through a list", overridden, []string{"top", "base"}, "one", nil},
		{"conflict", lost, []string{"a", "b", "c"}, "", []string{"a.yaml", "c.yaml"}},
		{"nested list of an included one", nested, []string{"a", "f"}, "",
			[]string{"a.yaml", "b.yaml"}},
	} {
		for _, field := range []string{"stage: %s\n", "build_args: {K: %s}\n"} {
			for _, include := range permutations(tt.include) {
				t.Run(tt.name+" "+field[:5]+strings.Join(include, " "), func(t *testing.T) {
					files := map[string]string{"sources/x/build.yaml": good +
						"include: [" + strings.Join(include, ", ") + "]\n"}
					for _, f := range tt.fragments {
						content := "include: [" + f.include + "]\n"
						if f.value != "" {
							content += fmt.Sprintf(field, f.value)
						}
						files["_shared/recipes/"+f.name+".yaml"] = content
					}
					r, err := Load(tree(t, files), "x")
					if tt.want != "" {
						if err != nil || cmp.Or(r.Stage, r.BuildArgs["K"]) != tt.want {
							t.Fatal(r, err)
						}
						return
					}
					for _, want := range append(tt.clash, "differs from", "build.yaml)") {
						if err == nil || !strings.Contains(err.Error(), want) {
							t.Fatalf("got %v, want %q", err, want)
						}
					}
				})
			}
		}
	}
}
func TestLoadImageClashes(t *testing.T) {
	const script = "appimage: {image: i, script: s.sh"
	app := func(suffix string) string {
		return script + ", variant: {tag_suffix: " + suffix + "}}\n"
	}
	extra := func(name, when string) string {
		if when != "" {
			when = ", when: " + when
		}
		return "extra_images: [{name: " + name + ", stage: s" + when + "}]\n"
	}
	const unique = "extra_images[0].name: must be a unique image name"
	for _, tt := range []struct {
		name    string
		recipes map[string]string
		want    string
	}{
		{"suffixed", map[string]string{"x": app("-appimage") + extra("x-appimage", "")},
			"x/build.yaml: " + unique},
		{"suffixed in the container",
			map[string]string{"x": app("-appimage") + extra("x-appimage", "container")},
			"x/build.yaml: " + unique},
		{"suffixed in the AppImage",
			map[string]string{"x": app("-appimage") + extra("x-appimage", "appimage")},
			"x/build.yaml: " + unique},
		{"own name in the AppImage",
			map[string]string{"x": app("-appimage") + extra("x", "appimage")},
			"x/build.yaml: " + unique},
		{"source in the AppImage",
			map[string]string{"a": script + "}\n" + extra("b", "appimage"), "b": ""},
			"a/build.yaml: extra_images[0].name: is the name of source b"},
		{"suffix makes a source", map[string]string{"a": app("-b"), "a-b": ""},
			"a/build.yaml: appimage.variant.tag_suffix: makes the name of source a-b"},
		{"extra image of a suffix",
			map[string]string{"a": app("-appimage"), "b": extra("a-appimage", "")},
			"b/build.yaml: extra_images[0].name: is the AppImage image of a"},
		{"suffix of an earlier extra image",
			map[string]string{"a": extra("b-appimage", ""), "b": app("-appimage")},
			"a/build.yaml: extra_images[0].name: is the AppImage image of b"},
		{"two suffixes", map[string]string{"a": app("-b-c"), "a-b": app("-c")},
			"a-b/build.yaml: appimage.variant.tag_suffix: makes the same image name as a"},
		{"extra images of the AppImage", map[string]string{
			"a": script + "}\n" + extra("d", "appimage"),
			"b": script + "}\n" + extra("d", "appimage"),
		}, "b/build.yaml: extra_images[0].name: is also an extra image of a"},
		{"extra images of both variants", map[string]string{
			"a": script + "}\n" + extra("d", ""), "b": script + "}\n" + extra("d", ""),
		}, "b/build.yaml: extra_images[0].name: is also an extra image of a"},
		{"one name in both variants", map[string]string{
			"x": app("-appimage") + "extra_images: [{name: d, stage: s, when: container}, " +
				"{name: d, stage: t, when: appimage}]\n",
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{}
			for name, content := range tt.recipes {
				files["sources/"+name+"/build.yaml"] = good + content
			}
			_, err := LoadAll(tree(t, files))
			if tt.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) ||
				strings.Contains(err.Error(), "\n") {
				t.Fatalf("got %v, want only %q", err, tt.want)
			}
		})
	}
}
func TestLoadAllBinaryCycle(t *testing.T) {
	const binary = "depends: [!!binary eA==]\n"
	for _, tt := range []struct{ name, recipe, f, want string }{
		{"recipe", binary, "", "build.yaml: depends: cycle among x"},
		{"fragment", "include: [f]\n", binary, "f.yaml: depends: cycle among x (in "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"sources/x/build.yaml": good + tt.recipe}
			if tt.f != "" {
				files["_shared/recipes/f.yaml"] = tt.f
			}
			_, err := LoadAll(tree(t, files))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}
func TestLoadOverlapReason(t *testing.T) {
	const clone = "upstream: [{url: u, ref: r, dir: _shared/upstream}]\n"
	for _, tt := range []struct{ name, recipe, want string }{
		{"clones", clone,
			"upstream[0].dir: overlaps upstream[0].dir _shared/upstream"},
		{"asset", "assets: ['a:_shared/upstream/a']\n",
			"assets[0]: the destination is inside upstream[0].dir _shared/upstream, " +
				"which the checkout erases"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tree(t, map[string]string{
				"_shared/recipes/f.yaml": clone,
				"sources/x/build.yaml":   good + "include: [f]\n" + tt.recipe,
			}), "x")
			if err == nil || !strings.Contains(err.Error(), "build.yaml: "+tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}
