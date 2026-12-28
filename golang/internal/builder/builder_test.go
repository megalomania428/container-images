package builder

// cspell:ignore appimage gantry gitdir pyenv

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/run"
)

func TestBuildArguments(t *testing.T) {
	t.Setenv("SDK_MIRROR", "path with spaces")
	t.Setenv("OPTIONAL", "")
	r := &manifest.Recipe{BuildArgs: map[string]string{"SECOND": "2", "FIRST": "1"},
		BuildArgsEnv: []string{"SDK_MIRROR", "OPTIONAL"}, Platform: "linux/amd64",
		Name: "sample", TagSuffix: "-appimage"}
	base, extra := buildArgs(r, "3.11.17", "sources/sample/Dockerfile")
	got := buildCommand(base, []string{"localhost/extra:local"}, "test", extra,
		"sources/sample")
	want := []string{"build", "--network", "host", "--build-arg", "TAG=sample-appimage",
		"--build-arg", "PYENV_VERSION_PYTHON=3.11.17", "--build-arg", "PYENV_ROOT=/pye",
		"--cap-add=MAC_ADMIN,SYS_ADMIN", "--security-opt", "apparmor=unconfined",
		"-t", "localhost/extra:local", "--target", "test",
		"--file", "sources/sample/Dockerfile", "--platform", "linux/amd64",
		"--build-arg", "FIRST=1", "--build-arg", "SECOND=2",
		"--build-arg", "SDK_MIRROR=path with spaces", "sources/sample"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}

func TestBuildPreDependencies(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "sources/parent/build.yaml", "---\n"+
		"version: '1.2.3'\n"+
		"python: '3.14.8'\n"+
		"appimage: {image: localhost/parent-appimage:local, script: build.sh,"+
		" variant: {tag_suffix: -appimage}}\n"+
		"depends: [middle]\n"+
		"stage: final\n"+
		"tests: {pre: {stage: smoke, jobs: [{name: unit, stage: tests}]}}\n")
	writeFixture(t, root, "sources/middle/build.yaml", "---\n"+
		"version: '1.2.3'\n"+
		"depends: [base]\n"+
		"appimage: {image: localhost/middle-appimage:local, script: build.sh,"+
		" variant: {tag_suffix: -appimage}}\n")
	writeFixture(t, root, "sources/base/build.yaml", `---
version: '1.2.3'
python: '3.12.0'
prepare: [prepare.sh]
`)
	script := "sources/base/prepare.sh"
	writeFixture(t, root, script, `#!/bin/sh
printf '%s\n' "$GANTRY_PYENV_VERSION" > "sources/$GANTRY_SOURCE/python"
`)
	if err := os.Chmod(filepath.Join(root, script), 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := manifest.Load(root, "parent")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	b := Builder{Root: root, Env: &images.Env{AppImage: true, Target: "pre-unit",
		PyenvVersion: "3.11.17", Registry: "localhost/registry"},
		Runner: &run.Runner{DryRun: true, Out: &out}}
	failed, err := b.Build(t.Context(), []*manifest.Recipe{r})
	if failed != 0 || err != nil {
		t.Fatalf("build: %d failures: %v", failed, err)
	}
	version, err := os.ReadFile(filepath.Join(root, "sources/base/python"))
	if err != nil || string(version) != "3.12.0\n" {
		t.Fatalf("prepare Python = %q, read error = %v", version, err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("commands: %s", out.String())
	}
	for i, want := range []string{"TAG=base", "TAG=middle", "TAG=parent-appimage"} {
		if !strings.Contains(lines[i], want) ||
			strings.Contains(lines[i], "localhost/registry") {
			t.Fatalf("command %d: %s", i, lines[i])
		}
	}
	if !strings.Contains(lines[0], "PYENV_VERSION_PYTHON=3.12.0") ||
		!strings.Contains(lines[0], "-t localhost/base:local") ||
		!strings.Contains(lines[1], "PYENV_VERSION_PYTHON=3.14.8") ||
		!strings.Contains(lines[1], "-t localhost/middle:local") ||
		!strings.Contains(lines[2], " --target tests ") ||
		strings.Contains(lines[2], " -t ") {
		t.Fatalf("commands: %s", out.String())
	}
}

func TestBuildLeavesProtectedContextAndContinues(t *testing.T) {
	root := t.TempDir()
	marker := "sources/protected/_shared/old/.git/worktrees/child/gitdir"
	writeFixture(t, root, marker, "/other/worktree/.git\n")
	writeFixture(t, root, "sources/normal/Dockerfile", "FROM scratch\n")
	var out bytes.Buffer
	b := Builder{Root: root, Env: &images.Env{Date: "20261228", Registry: "localhost/test"},
		Runner: &run.Runner{DryRun: true, Out: &out}}
	failed, err := b.Build(t.Context(), []*manifest.Recipe{
		{Name: "protected", Context: ".", Assets: []manifest.Asset{{Source: "missing"}}},
		{Name: "normal", Context: "."},
	})
	if failed != 1 || err == nil || !strings.Contains(err.Error(), "worktrees") {
		t.Fatalf("build: %d failures: %v", failed, err)
	}
	if _, err := os.Stat(filepath.Join(root, marker)); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "TAG=normal") ||
		strings.Contains(got, "TAG=protected") {
		t.Fatalf("commands: %s", got)
	}
}

func TestBuildDryRunPreparesWithoutPollutingOutput(t *testing.T) {
	root := t.TempDir()
	script := "sources/sample/prepare.sh"
	writeFixture(t, root, script,
		"#!/bin/sh\necho preparing-$GANTRY_SOURCE\ntouch sources/sample/prepared\n")
	if err := os.Chmod(filepath.Join(root, script), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := os.CreateTemp(t.TempDir(), "stdout-")
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = out
	t.Cleanup(func() {
		os.Stdout = saved
		_ = out.Close()
	})
	b := Builder{Root: root, Env: &images.Env{Date: "20261228", Registry: "localhost/test"},
		Runner: &run.Runner{DryRun: true}}
	failed, err := b.Build(t.Context(), []*manifest.Recipe{
		{Name: "sample", Context: ".", Prepare: []string{"prepare.sh"}},
	})
	if failed != 0 || err != nil {
		t.Fatalf("build: %d failures: %v", failed, err)
	}
	if _, err := os.Stat(filepath.Join(root, "sources/sample/prepared")); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(out.Name())
	s := string(text)
	if err != nil || !strings.Contains(s, "podman build") ||
		strings.Contains(s, "preparing-") {
		t.Fatalf("stdout = %q, read error = %v", s, err)
	}
}

func writeFixture(t *testing.T, root, path, body string) {
	t.Helper()
	name := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
