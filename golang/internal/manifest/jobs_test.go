package manifest

// cspell:ignore appimage

import (
	"reflect"
	"strings"
	"testing"
)

func TestJobs(t *testing.T) {
	root := tree(t, map[string]string{"sources/app/build.yaml": good +
		"upstream: [{url: u, ref: r}]\n" +
		"extra_images: [{name: docker-app, stage: docker}]\n" +
		"appimage: {image: i, script: s.sh}\n" +
		"tests:\n" +
		"  pre:\n" +
		"    stage: test\n" +
		"    timeout: 60\n" +
		"    jobs:\n" +
		"    - {name: lint, stage: lint, runner: big, timeout: 5}\n" +
		"    - {name: unit, image: 'node:26', steps: [make test]}\n" +
		"  post:\n" +
		"    image: docker-app\n" +
		"    steps: [a, b]\n" +
		"    jobs:\n" +
		"    - {name: same, steps: [c]}\n" +
		"    - {name: main, image: app, steps: [d]}\n" +
		"    - {name: pack, appimage: true, steps: [e]}\n"})
	r, err := Load(root, "app")
	if err != nil {
		t.Fatal(err)
	}
	const runner = "ubuntu-24.04"
	want := []TestJob{
		{Name: "pre", Runner: runner, Timeout: 60, Stage: "test"},
		{Name: "pre-lint", Runner: "big", Timeout: 5, Stage: "lint"},
		{
			Name: "pre-unit", Runner: runner, Timeout: 60, Image: "node:26",
			Steps: []string{"make test"},
		},
		{
			Name: "post", Runner: runner, Timeout: 22, Image: "docker-app",
			Steps: []string{"a", "b"},
		},
		{
			Name: "post-same", Runner: runner, Timeout: 22, Image: "docker-app",
			Steps: []string{"c"},
		},
		{
			Name: "post-main", Runner: runner, Timeout: 22, Image: "app",
			Steps: []string{"d"},
		},
		{
			Name: "post-pack", Runner: runner, Timeout: 22, AppImage: true,
			Steps: []string{"e"},
		},
	}
	if !reflect.DeepEqual(r.Jobs, want) {
		t.Fatalf("%+v", r.Jobs)
	}
	if job, err := r.Job("post-pack"); err != nil || !job.AppImage {
		t.Fatal(job, err)
	}
	if _, err := r.Job("pack"); err == nil {
		t.Fatal("found a job without its prefix")
	}
}
func TestPreJobsHost(t *testing.T) {
	for _, tt := range []struct {
		name, recipe string
		want         []TestJob
	}{
		{
			name: "explicit runner and inherited image",
			recipe: "upstream: [{url: u, ref: r}]\ntests:\n  pre:\n" +
				"    image: 'node:26'\n    steps: [a]\n    jobs:\n" +
				"    - {name: same, host: false, steps: [b]}\n" +
				"    - {name: fixtures, host: true, steps: [c]}\n",
			want: []TestJob{
				{Name: "pre", Image: "node:26", Steps: []string{"a"}},
				{Name: "pre-same", Image: "node:26", Steps: []string{"b"}},
				{Name: "pre-fixtures", Host: true, Steps: []string{"c"}},
			},
		},
		{
			name:   "runner without upstream",
			recipe: "tests: {pre: {host: true, steps: [a]}}\n",
			want:   []TestJob{{Name: "pre", Host: true, Steps: []string{"a"}}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Load(tree(t, map[string]string{
				"sources/x/build.yaml": good + tt.recipe,
			}), "x")
			if err != nil {
				t.Fatal(err)
			}
			for i := range tt.want {
				tt.want[i].Runner = "ubuntu-24.04"
				tt.want[i].Timeout = 22
			}
			if !reflect.DeepEqual(r.Jobs, tt.want) {
				t.Fatalf("jobs: got %+v; want %+v", r.Jobs, tt.want)
			}
		})
	}
}

func TestJobErrors(t *testing.T) {
	for _, tt := range []struct{ name, tests, want string }{
		{"unknown key", "post: {steps: [a], secrets: [b]}", "tests.post.secrets: line 2"},
		{"name of a section", "post: {name: a, steps: [a]}", "tests.post.name: line 2"},
		{"no main job", "post: {jobs: [{name: a, steps: [a]}]}", "tests.post.steps: "},
		{"job without steps", "post: {steps: [a], jobs: [{name: a}]}",
			"tests.post.jobs[0].steps: at least one"},
		{"job name", "post: {steps: [a], jobs: [{name: A, steps: [a]}]}",
			"tests.post.jobs[0].name: must look like"},
		{"repeated job", "post: {steps: [a], jobs: [{name: a, steps: [a]}, " +
			"{name: a, steps: [a]}]}", "tests.post.jobs[1].name: duplicate"},
		{"empty step", "post: {steps: [a, ' ']}", "tests.post.steps[1]: empty step"},
		{"timeout", "post: {steps: [a], timeout: 361}", "tests.post.timeout: must be"},
		{"stage after the build", "post: {stage: a, steps: [a]}", "tests.post.stage: "},
		{"unknown image", "post: {image: b, steps: [a]}", "tests.post.image: must be"},
		{"no appimage", "post: {appimage: true, steps: [a]}", "tests.post.appimage: "},
		{"stage and steps", "pre: {stage: a, steps: [a]}", "tests.pre.steps: needs either"},
		{"neither", "pre: {timeout: 5}", "tests.pre: needs either"},
		{"stage in an image", "pre: {stage: a, image: b}", "tests.pre.image: only"},
		{"steps without an image", "pre: {steps: [a]}", "tests.pre.image: steps need"},
		{"steps without an upstream", "pre: {image: b, steps: [a]}", "tests.pre.steps: "},
		{"appimage before the build", "pre: {appimage: true}", "tests.pre.appimage: "},
		{"host image", "pre: {host: true, image: b, steps: [a]}", "tests.pre.host: "},
		{"host stage", "pre: {host: true, stage: a}", "tests.pre.host: "},
		{"host appimage", "pre: {host: true, appimage: true}", "tests.pre.host: "},
		{"host post", "post: {host: true, steps: [a]}", "tests.post.host: "},
		{"host without steps", "pre: {host: true}", "tests.pre: needs either"},
		{"host is not inherited", "pre: {host: true, steps: [a], " +
			"jobs: [{name: b, steps: [b]}]}", "tests.pre.jobs[0].image: steps need"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tree(t, map[string]string{
				"sources/x/build.yaml": good + "tests: {" + tt.tests + "}\n",
			}), "x")
			if err == nil || !strings.Contains(err.Error(), "build.yaml: "+tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
	const unpublished = "tests.post: the images are not published because of " +
		"container: false"
	for _, tt := range []struct{ tests, want string }{
		{"{image: x, appimage: true, steps: [a]}",
			"tests.post.image: a job tests either an image or the AppImage"},
		{"{steps: [a]}", unpublished},
		{"{image: d, steps: [a]}", unpublished},
	} {
		_, err := Load(tree(t, map[string]string{"sources/x/build.yaml": good +
			"container: false\nappimage: {image: i, script: s}\n" +
			"extra_images: [{name: d, stage: s}]\n" +
			"tests: {post: " + tt.tests + "}\n"}), "x")
		if err == nil || !strings.HasSuffix(err.Error(), "build.yaml: "+tt.want) {
			t.Fatalf("%s: %v", tt.tests, err)
		}
	}
}
func TestLoadStageAndStepsOfFragments(t *testing.T) {
	_, err := Load(tree(t, map[string]string{
		"_shared/recipes/one.yaml": "tests: {pre: {timeout: 5}}\n",
		"_shared/recipes/two.yaml": "tests: {pre: {stage: a, steps: [b]}}\n",
		"sources/x/build.yaml":     good + "include: [one, two]\n",
	}), "x")
	const want = "_shared/recipes/two.yaml: tests.pre.steps: needs either stage or steps"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got %v, want %q", err, want)
	}
}
func TestLoadPostImageOfAppImage(t *testing.T) {
	for _, tt := range []struct{ name, image, want string }{
		{"container only", "d", ""},
		{"typo", "typo", "build.yaml: tests.post.image: must be an image of the recipe"},
		{"AppImage only", "e", "build.yaml: tests.post.image: must be an image of"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := tree(t, map[string]string{"sources/x/build.yaml": good +
				"appimage: {image: i, script: s.sh}\n" +
				"extra_images: [{name: d, stage: s, when: container}, " +
				"{name: e, stage: s, when: appimage}]\n" +
				"tests: {post: {image: " + tt.image + ", steps: [a]}}\n"})
			for _, opts := range [][]Option{nil, {WithAppImage()}} {
				_, err := Load(root, "x", opts...)
				if tt.want == "" && err != nil || tt.want != "" &&
					(err == nil || !strings.Contains(err.Error(), tt.want)) {
					t.Fatalf("got %v, want %q", err, tt.want)
				}
			}
		})
	}
}
