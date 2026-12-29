package selector

// cspell:ignore appimage NOSYSTEM

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/megalomania428/container-images/golang/internal/images"
	ci "github.com/megalomania428/go-lib-ci"
)

const (
	allContainers = "alpha beta delta epsilon gamma"
	allAppImages  = "beta zeta"
)

// fixture has a plain source, sources with an AppImage and with nothing else, shared
// assets, globs and fragments; omega is the leftover of a removed source.
func fixture() map[string]string {
	return map[string]string{
		"sources/alpha/build.yaml": "version: '001'\n",
		"sources/beta/build.yaml": "version: '1'\n" +
			"assets: [{asset: '_shared/install/app.sh:_shared/app.sh', when: appimage}]\n" +
			"appimage: {image: i, script: beta/pack.sh}\n" +
			"upstream: [{url: 'https://example.test/fixture', ref: master}]\n" +
			"tests:\n  pre:\n    stage: test\n    jobs:\n" +
			"      - {name: lint, stage: lint, timeout: 5}\n" +
			"      - {name: steps, image: i, steps: ['bash _shared/test/lint.sh']}\n" +
			"  post:\n    steps: ['true']\n    jobs:\n" +
			"      - name: app\n        appimage: true\n        runner: ubuntu-26.04\n" +
			"        steps: ['bash _shared/test/app.sh']\n",
		"sources/zeta/build.yaml": "version: '1'\ncontainer: false\n" +
			"appimage: {image: i, script: zeta.sh}\n" +
			"tests:\n  pre: {stage: test}\n" +
			"  post: {appimage: true, steps: ['bash _shared/test/zeta.sh']}\n",
		"sources/gamma/build.yaml": "version: '1'\ninclude: [outer]\n" +
			"profile: {git_config: _shared/profile/config}\n",
		"_shared/recipes/outer.yaml": "include: [inner]\n",
		"_shared/recipes/inner.yaml": "python: 3.14.8\n" +
			"tests: {post: {steps: ['bash _shared/test/check.sh']}}\n",
		"sources/delta/build.yaml": "version: '1'\nassets:\n" +
			"  - _shared/install/delta/:_shared/files\n" +
			"  - _shared/install/tools.sh:_shared/tools.sh\n",
		"sources/epsilon/build.yaml": "version: '1'\nassets:\n" +
			"  - _shared/install/glob/**/*.conf:_shared/conf\n" +
			"  - _shared/install/parts/*/:_shared/parts\n",
		"sources/omega/_shared/file": "",
		"_shared/install/tools.sh":   "",
	}
}

// tree writes the files below a new repository root and drops the variables of the
// caller, which may be a CI job.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		write(t, root, name, content)
	}
	for _, name := range inputs {
		t.Setenv(name, "")
	}
	// A git hook exports them, and git would follow them to the caller's repository.
	for _, variable := range os.Environ() {
		if name, value, _ := strings.Cut(variable, "="); strings.HasPrefix(name, "GIT_") {
			// Setenv restores the value after the test, git rejects an empty GIT_DIR.
			t.Setenv(name, value)
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	return root
}
func write(t *testing.T, root, name, content string) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// result is the choice in its order, the sources of both matrices and the log.
type result struct {
	picked, containers, appImages, log string
}

func sel(t *testing.T, root string, env map[string]string) (result, error) {
	t.Helper()
	for name, value := range env {
		t.Setenv(name, value)
	}
	e, err := images.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	recipes, err := (&Selector{Root: root, Env: e, Log: &log}).Select(t.Context())
	var picked []string
	for _, r := range recipes {
		picked = append(picked, r.Name)
	}
	m := NewMatrices(recipes, false)
	names := func(m Matrix) string {
		var sources []string
		for _, p := range m.Include {
			sources = append(sources, p.Source)
		}
		return strings.Join(sources, " ")
	}
	return result{strings.Join(picked, " "), names(m.Containers), names(m.AppImages),
		log.String()}, err
}

type vars = map[string]string

// with adds variables to a copy of the event.
func with(event vars, more vars) vars {
	all := vars{}
	for _, part := range []vars{event, more} {
		for name, value := range part {
			all[name] = value
		}
	}
	return all
}

var (
	pull   = vars{"GITHUB_EVENT_NAME": "pull_request", "GITHUB_REF": "refs/pull/1/merge"}
	master = vars{"GITHUB_EVENT_NAME": "push", "GITHUB_REF": "refs/heads/master"}
)

func TestSelector_Select(t *testing.T) {
	diff := func(event vars, files string) vars {
		return with(event, vars{"GANTRY_DIFF": files})
	}
	schedule := vars{"GITHUB_EVENT_NAME": "schedule", "GITHUB_REF": "refs/heads/master"}
	tag := vars{"GITHUB_EVENT_NAME": "push", "GITHUB_REF": "refs/tags/v1"}
	for _, tt := range []struct {
		name                  string
		env                   vars
		containers, appImages string
	}{
		{"manual single source", vars{"GANTRY_SOURCES": "alpha/"}, "alpha", ""},
		{"manual image and AppImage", vars{"GANTRY_SOURCES": "beta"}, "beta", "beta"},
		{"manual AppImage only", vars{"GANTRY_SOURCES": "zeta"}, "", "zeta"},
		{"manual wins over schedule and diff",
			with(schedule, vars{"GANTRY_SOURCES": "gamma", "GANTRY_DIFF": "sources/alpha/x"}),
			"gamma", ""},
		{"schedule", schedule, allContainers, allAppImages},
		{"schedule ignores the diff", diff(schedule, "sources/alpha/x"), allContainers,
			allAppImages},
		{"tag without sources in the diff", diff(tag, "README.md"), allContainers,
			allAppImages},
		{"tag despite a narrow diff", diff(tag, "sources/alpha/Dockerfile"),
			allContainers, allAppImages},

		{"direct hit", diff(pull, "sources/alpha/Dockerfile"), "alpha", ""},
		{"repeated and mixed hits",
			diff(pull, "sources/beta/build.yaml\r\nsources/beta/x\n\nsources/gamma/y"),
			"beta gamma", "beta"},
		{"direct hit of an AppImage only", diff(pull, "sources/zeta/x"), "", "zeta"},
		{"removed source", diff(pull, "sources/omega/build.yaml"), "", ""},
		{"removed source beside a live hit",
			diff(pull, "sources/omega/build.yaml\nsources/alpha/x"), "alpha", ""},
		{"unknown source", diff(pull, "sources/ghost/build.yaml"), "", ""},
		{"source name as a prefix", diff(pull, "sources/alpha2/x"), "", ""},

		{"framework", diff(pull, "golang/internal/run/run.go"), allContainers,
			allAppImages},
		{"look-alike of the framework", diff(pull, "golang.md"), "", ""},
		{"framework of the shell builder",
			diff(pull, "_shared/_all/lib.sh\n_shared/vars.sh"), "", ""},
		{"fragment", diff(pull, "_shared/recipes/outer.yaml"), "gamma", ""},
		{"nested fragment", diff(pull, "_shared/recipes/inner.yaml"), "gamma", ""},
		{"unused fragment", diff(pull, "_shared/recipes/other.yaml"), "", ""},
		{"step in named pre job", diff(pull, "_shared/test/lint.sh"), "beta", "beta"},
		{"step in AppImage post job", diff(pull, "_shared/test/app.sh"), "beta", "beta"},
		{"step in AppImage-only source", diff(pull, "_shared/test/zeta.sh"), "", "zeta"},
		{"step in nested fragment", diff(pull, "_shared/test/check.sh"), "gamma", ""},
		{"unmentioned test script", diff(pull, "_shared/test/check.sh.bak"), "", ""},
		{"profile config", diff(pull, "_shared/profile/config"), "gamma", ""},
		{"AppImage script", diff(pull, "_shared/install/zeta.sh"), "", "zeta"},
		{"asset of the AppImage variant", diff(pull, "_shared/install/app.sh"), "beta",
			"beta"},

		{"asset directory", diff(pull, "_shared/install/delta/file.sh"), "delta", ""},
		{"asset file", diff(pull, "_shared/install/tools.sh"), "delta", ""},
		{"sibling of an asset directory", diff(pull, "_shared/install/delta2/file.sh"),
			"", ""},
		{"glob in a subdirectory", diff(pull, "_shared/install/glob/sub/b.conf"),
			"epsilon", ""},
		{"glob in zero directories", diff(pull, "_shared/install/glob/a.conf"),
			"epsilon", ""},
		{"glob of a deep hidden file", diff(pull, "_shared/install/glob/a/b/.c.conf"),
			"epsilon", ""},
		{"glob ignores other extensions", diff(pull, "_shared/install/glob/a.txt"), "",
			""},
		{"directory glob", diff(pull, "_shared/install/parts/removed/file.sh"),
			"epsilon", ""},
		{"sibling of a directory glob", diff(pull, "_shared/install/parts.txt"), "", ""},
		{"file beside the directories", diff(pull, "_shared/install/parts/README.md"),
			"", ""},

		{"pull request with an empty diff", diff(pull, "\n"), "", ""},
		{"pull request without sources", diff(pull, ".github/workflows/x.yaml"), "", ""},
		{"push to another branch", diff(vars{"GITHUB_EVENT_NAME": "push",
			"GITHUB_REF": "refs/heads/feature"}, ".github/x"), "", ""},
		{"push of master when main is default",
			with(master, vars{"GANTRY_DEFAULT_BRANCH": "main", "GANTRY_DIFF": ".github/x"}),
			"", ""},
		{"local run without sources", vars{"GANTRY_DIFF": ".github/x"}, "", ""},
		{"default branch with an empty diff", diff(master, "\n"), allContainers,
			allAppImages},
		{"default branch without sources", diff(master, ".github/x"), allContainers,
			allAppImages},
		{"default branch removing a source", diff(master, "sources/omega/build.yaml"),
			allContainers, allAppImages},
		{"default branch with a hit", diff(master, "sources/alpha/x"), "alpha", ""},
		{"custom default branch", vars{"GITHUB_EVENT_NAME": "push",
			"GITHUB_REF": "refs/heads/main", "GANTRY_DEFAULT_BRANCH": "main",
			"GANTRY_DIFF": ".github/x"}, allContainers, allAppImages},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sel(t, tree(t, fixture()), tt.env)
			if err != nil {
				t.Fatal(err)
			}
			if got.containers != tt.containers || got.appImages != tt.appImages {
				t.Fatalf("got [%s] and [%s], want [%s] and [%s]\n%s", got.containers,
					got.appImages, tt.containers, tt.appImages, got.log)
			}
		})
	}
}
func TestSelector_Select_order(t *testing.T) {
	got, err := sel(t, tree(t, fixture()),
		vars{"GANTRY_SOURCES": "sources/beta/ beta\nalpha// beta"})
	if err != nil || got.picked != "beta alpha" || got.containers != "alpha beta" {
		t.Fatalf("%+v, %v", got, err)
	}
}
func TestSelector_Select_noSources(t *testing.T) {
	got, err := sel(t, tree(t, nil), vars{"GITHUB_EVENT_NAME": "schedule"})
	if err != nil || got.picked != "" {
		t.Fatalf("%+v, %v", got, err)
	}
}
func TestSelector_Select_log(t *testing.T) {
	got, err := sel(t, tree(t, fixture()), with(pull, vars{
		"GANTRY_DIFF": "sources/alpha/x", "GH_TOKEN": "secret-token"}))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"GITHUB_REF=refs/pull/1/merge\n", "GITHUB_SHA=\n",
		"⟩———\nsources/alpha/x\n", "image [sources/alpha] to rebuild\n"} {
		if !strings.Contains(got.log, line) {
			t.Errorf("no %q in\n%s", line, got.log)
		}
	}
	if strings.Contains(got.log, "secret-token") {
		t.Errorf("a secret in\n%s", got.log)
	}
}
func TestSelector_Select_errors(t *testing.T) {
	broken := fixture()
	broken["sources/kappa/build.yaml"] = "bogus: 1\n"
	for _, tt := range []struct {
		name  string
		files vars
		env   vars
		want  string
	}{
		{"source without a recipe", fixture(), vars{"GANTRY_SOURCES": "omega"},
			"no recipe sources/omega/build.yaml"},
		{"push without a repository", fixture(), with(master, vars{
			"GITHUB_EVENT_BEFORE": "0000000", "GITHUB_SHA": "HEAD"}), "changed files: "},
		{"pull request without a repository", fixture(), pull, "changed files: "},
		{"local run without a repository", fixture(), nil, "changed files: "},
		{"broken recipe on schedule", broken, vars{"GITHUB_EVENT_NAME": "schedule"},
			"sources/kappa/build.yaml"},
		{"broken recipe beside a hit", broken, with(pull, vars{
			"GANTRY_DIFF": "sources/alpha/x"}), "sources/kappa/build.yaml"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sel(t, tree(t, tt.files), tt.env)
			if err == nil || !strings.Contains(err.Error(), tt.want) || got.picked != "" {
				t.Fatalf("%+v, %v", got, err)
			}
		})
	}
}

// The history is init, c1 (alpha), then c2 (beta) on the checked out feature and m1
// (gamma) on master.
func TestSelector_Select_git(t *testing.T) {
	root := tree(t, fixture())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, name := range []string{"GIT_AUTHOR", "GIT_COMMITTER"} {
		t.Setenv(name+"_NAME", "tests")
		t.Setenv(name+"_EMAIL", "tests@example.invalid")
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := ci.CommandOutput(t.Context(), ci.WithCommandDir(root),
			ci.WithCommand("git", args...))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	commit := func(name, file string) string {
		t.Helper()
		write(t, root, file, name+"\n")
		git("add", "-A")
		git("commit", "-qm", name)
		return git("rev-parse", "HEAD")
	}
	git("init", "-q", "-b", "master")
	first := commit("init", "README.md")
	c1 := commit("c1", "sources/alpha/x")
	git("checkout", "-qb", "feature")
	commit("c2", "sources/beta/x")
	git("checkout", "-q", "master")
	commit("m1", "sources/gamma/x")
	git("update-ref", "refs/remotes/origin/master", "master")
	git("update-ref", "refs/remotes/origin/release", first)
	git("checkout", "-q", "feature")
	write(t, root, "_shared/install/tools.sh", "local\n")
	write(t, root, "sources/alpha/untracked", "")
	zero := strings.Repeat("0", 40)
	check := func(name, want string, env vars) {
		t.Run(name, func(t *testing.T) {
			got, err := sel(t, root, env)
			if want == "" && err == nil || want != "" && err != nil || got.picked != want {
				t.Fatalf("%+v, %v", got, err)
			}
		})
	}
	check("push", "alpha", with(master, vars{
		"GITHUB_EVENT_BEFORE": first, "GITHUB_SHA": c1}))
	check("push with a null before", "beta", with(master, vars{
		"GITHUB_EVENT_BEFORE": zero}))
	check("push with an unknown before", "", with(master, vars{
		"GITHUB_EVENT_BEFORE": strings.Repeat("1", 40)}))
	check("pull request", "beta", with(pull, vars{"GITHUB_BASE_REF": "master"}))
	// release forks before c1, so only its own merge base adds alpha.
	check("pull request into another branch", "alpha beta",
		with(pull, vars{"GITHUB_BASE_REF": "release"}))
	check("local run", "delta", nil)
	git("mv", "sources/alpha/x", "sources/epsilon/x")
	check("rename", "alpha delta epsilon", nil)
}
func TestNewMatrices(t *testing.T) {
	root := tree(t, fixture())
	t.Setenv("GANTRY_SOURCES", "zeta beta alpha")
	env, err := images.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	s := &Selector{Root: root, Env: env, Log: &strings.Builder{}}
	recipes, err := s.Select(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	job := func(source, target, name, runner, timeout string, stage bool) string {
		payload := `{"source":"` + source + `","target":"` + target + `","name":"` + name +
			`","runner":"` + runner + `","timeout":` + timeout
		if stage {
			payload += `,"stage":true`
		}
		return payload + `}`
	}
	build := func(source, name string) string {
		return job(source, "build", name, "ubuntu-24.04", "22", false)
	}
	test := func(source, target string, stage bool) string {
		return job(source, target, target, "ubuntu-24.04", "22", stage)
	}
	chain := func(source, pre, build, post string) string {
		list := func(kind, jobs string) string {
			if jobs == "" {
				return `"has_` + kind + `":false,"` + kind + `":null`
			}
			return `"has_` + kind + `":true,"` + kind + `":{"include":[` + jobs + `]}`
		}
		return `{"source":"` + source + `",` + list("pre", pre) + `,"build":` + build +
			`,` + list("post", post) + `}`
	}
	for _, tt := range []struct {
		name                  string
		tests                 bool
		containers, appImages []string
	}{
		{"tests", true, []string{
			chain("alpha", "", build("alpha", "build"), ""),
			chain("beta", test("beta", "pre", true)+","+
				job("beta", "pre-lint", "pre-lint", "ubuntu-24.04", "5", true)+","+
				test("beta", "pre-steps", false),
				build("beta", "build"), test("beta", "post", false)),
		}, []string{
			chain("beta", "", build("beta", "appimage"),
				job("beta", "post-app", "post-app", "ubuntu-26.04", "22", false)),
			chain("zeta", test("zeta", "pre", true), build("zeta", "appimage"),
				test("zeta", "post", false)),
		}},
		{"no tests", false, []string{
			chain("alpha", "", build("alpha", "build"), ""),
			chain("beta", "", build("beta", "build"), ""),
		}, []string{
			chain("beta", "", build("beta", "appimage"), ""),
			chain("zeta", "", build("zeta", "appimage"), ""),
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := NewMatrices(recipes, tt.tests)
			for _, side := range []struct {
				got  Matrix
				want []string
			}{{m.Containers, tt.containers}, {m.AppImages, tt.appImages}} {
				got, err := json.Marshal(side.got)
				if err != nil {
					t.Fatal(err)
				}
				want := `{"include":[` + strings.Join(side.want, ",") + `]}`
				if string(got) != want {
					t.Errorf("got  %s\nwant %s", got, want)
				}
			}
		})
	}
	empty, err := json.Marshal(NewMatrices(nil, true).Containers)
	if err != nil || string(empty) != `{"include":[]}` {
		t.Fatal(string(empty), err)
	}
}
