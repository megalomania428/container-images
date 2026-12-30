package tests

// cspell:ignore pipefail esac

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/run"
	ci "github.com/megalomania428/go-lib-ci"
)

func TestPreStepsOverridesImageEntrypoint(t *testing.T) {
	root := t.TempDir()
	podman := filepath.Join(root, "podman")
	// The fixture models an image whose entrypoint would not run a shell script.
	const fake = `#!/usr/bin/env bash
set -euo pipefail
[[ $1 == run && $2 == --name && $4 == --entrypoint && $5 == bash && $6 == -- ]]
[[ $7 == python:stable ]]
shift 7
exec bash "$@"
`
	if err := os.WriteFile(podman, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	job := &manifest.TestJob{
		Image: "python:stable",
		Steps: []string{`printf '%s' "step's result" > marker`},
	}
	if err := preSteps(t.Context(), &run.Runner{}, root, job, []string{"run"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "marker"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "step's result" {
		t.Errorf("marker: got %q; want %q", got, "step's result")
	}
}

// fakePodman puts a podman on PATH that keeps its containers as files in dir and logs
// every call there.
func fakePodman(t *testing.T, onRun string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	fake := `#!/usr/bin/env bash
set -euo pipefail
exec >/dev/null 2>&1
dir=$(dirname -- "$0")
name=${!#}
[[ $1 != run ]] || name=$3
printf '%s %s\n' "$1" "$name" >>"$dir/calls"
[[ $1 != rm ]] || exec rm -f -- "$dir/container-$name"
` + onRun
	if err := os.WriteFile(filepath.Join(dir, "podman"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func calls(t *testing.T, dir string) (runs, removals []string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		verb, name, _ := strings.Cut(strings.TrimSpace(line), " ")
		if verb == "run" {
			runs = append(runs, name)
		} else {
			removals = append(removals, name)
		}
	}
	return runs, removals
}

func TestPreSteps_cancel(t *testing.T) {
	// The container lives until it is removed, whatever happens to the client.
	const stays = `touch "$dir/container-$name"
touch "$dir/ready"
while [[ -e "$dir/container-$name" ]]; do sleep 0.05; done
exit 137
`
	for name, onRun := range map[string]string{
		"running container": stays,
		"cancelled before the container exists": `touch "$dir/ready"
sleep 1
touch "$dir/container-$name"
while [[ -e "$dir/container-$name" ]]; do sleep 0.05; done
exit 137
`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := fakePodman(t, onRun)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go func() {
				for ctx.Err() == nil {
					if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
						cancel()
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
			job := &manifest.TestJob{Image: "image", Steps: []string{"first", "second"}}
			err := preSteps(ctx, &run.Runner{}, dir, job, []string{"run"})
			if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "step 1:") {
				t.Errorf("error: %v", err)
			}
			runs, removals := calls(t, dir)
			if len(runs) != 1 {
				t.Fatalf("runs: %q", runs)
			}
			if len(removals) == 0 || slices.ContainsFunc(removals,
				func(removed string) bool { return removed != runs[0] }) {
				t.Errorf("removals: %q; run: %q", removals, runs[0])
			}
			if _, err := os.Stat(filepath.Join(dir, "container-"+runs[0])); err == nil {
				t.Error("the container is left")
			}
		})
	}
}

func TestPreSteps_removal(t *testing.T) {
	tests := []struct {
		name    string
		onRun   string
		removed bool
	}{
		{"success", "exit 0\n", false},
		{"creation error", "exit 125\n", false},
		{"killed client", "touch \"$dir/container-$name\"\nkill -KILL $$\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakePodman(t, tt.onRun)
			job := &manifest.TestJob{Image: "image", Steps: []string{"first", "second"}}
			err := preSteps(t.Context(), &run.Runner{}, dir, job, []string{"run"})
			if (err == nil) != (tt.name == "success") {
				t.Errorf("error: %v", err)
			}
			runs, removals := calls(t, dir)
			if (len(removals) > 0) != tt.removed {
				t.Errorf("removals: %q", removals)
			}
			if len(runs) == 2 && runs[0] == runs[1] {
				t.Errorf("steps share the name %q", runs[0])
			}
		})
	}
}

func TestPreSteps_dryRunName(t *testing.T) {
	var out strings.Builder
	job := &manifest.TestJob{Image: "image", Steps: []string{"first", "second"}}
	err := preSteps(t.Context(), &run.Runner{DryRun: true, Out: &out}, "/repo", job,
		[]string{"run"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gantry-pre-dry-run-1", "gantry-pre-dry-run-2"} {
		if !strings.Contains(out.String(), "--name "+name+" ") {
			t.Errorf("no %s in %s", name, out.String())
		}
	}
}

func TestRun_preHost(t *testing.T) {
	root := t.TempDir()
	podman := fakePodman(t, "exit 125\n")
	t.Setenv("GANTRY_UPSTREAM_DIR", filepath.Join(root, "stale"))
	t.Setenv("GANTRY_IMAGE", "stale-image")
	t.Setenv("HOST_TEST_SENTINEL", "kept")
	const target = "pre-fixtures"
	recipe := &manifest.Recipe{
		Name: "x",
		Upstream: []manifest.Checkout{{
			URL: filepath.Join(root, "missing"), Ref: "v1", Dir: "upstream",
		}},
		Jobs: []manifest.TestJob{{Name: target, Host: true, Steps: []string{
			`[[ ! -v GANTRY_UPSTREAM_DIR && ! -v GANTRY_IMAGE ]]
[[ $HOST_TEST_SENTINEL == kept ]]
printf '%s' "$GANTRY_SOURCE:$GANTRY_TARGET" > ran`,
			`[[ -f ran ]] && exit 42`,
			`touch should-not-run`,
		}}},
	}
	err := Run(t.Context(), root, &images.Env{Target: target}, recipe)
	if err == nil || !strings.Contains(err.Error(), "step 2:") ||
		!strings.Contains(err.Error(), "exit status 42") {
		t.Fatalf("got %v, want the second step's exit status", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "ran"))
	if err != nil || string(data) != "x:"+target {
		t.Fatalf("runner step: got %q, err %v", data, err)
	}
	for _, path := range []string{
		filepath.Join(root, "should-not-run"), filepath.Join(podman, "calls"),
	} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected access to %q: %v", path, err)
		}
	}
}

// mountingPodman puts a podman on PATH that runs the step in fs, a container file
// system holding nothing but copies of the volumes.
func mountingPodman(t *testing.T) (fs string) {
	t.Helper()
	dir := t.TempDir()
	const fake = `#!/usr/bin/env bash
set -euo pipefail
fs=$(dirname -- "$0")/fs
[[ $1 == run ]]
shift
volumes=()
while [[ $1 != -- ]]; do
case $1 in
--rm) shift && continue ;;
-v) volumes+=("$2") ;;
-w) workdir=$2 ;;
--entrypoint) [[ $2 == bash ]] ;;
--name | --network | --unsetenv | -e) ;;
*) exit 125 ;;
esac
shift 2
done
[[ $2 == image ]]
shift 2
for volume in "${volumes[@]}"; do
target=${volume#*:}
target=$fs${target%:ro}
mkdir -p -- "$target"
cp -a -- "${volume%%:*}/." "$target"
# An absolute link must lead inside the container, not to the host.
while IFS= read -r -d '' link; do
to=$(readlink -- "$link")
[[ $to != /* || $to == "$fs"/* ]] || ln -sfn -- "$fs$to" "$link"
done < <(find "$fs" -type l -print0)
done
cd -- "$fs$workdir"
exec bash "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "podman"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return filepath.Join(dir, "fs")
}

func gitRepository(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	err := os.WriteFile(filepath.Join(dir, "file"), []byte("upstream\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"add", "file"},
		{"-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "--quiet",
			"-m", "first"},
		{"tag", "v1"},
	} {
		err := ci.RunCommand(t.Context(), ci.WithCommand("git", args...),
			ci.WithCommandDir(dir))
		if err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// The volumes of a pre job cover the checkouts that are outside the repository, and its
// step reads the patched files through them.
func TestRun_preExternalMounts(t *testing.T) {
	url := gitRepository(t)
	physical := func() string {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	symlink := func(target, link string) {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		dirs []string
		// link makes _shared and returns the directory the container looks in.
		link func(shared, outside string) string
	}{
		{"ordinary", []string{"one", "two"}, nil},
		{"ordinary, one upstream", []string{"one"}, nil},
		{"absolute link, profile", []string{"one", "profile"},
			func(shared, outside string) string {
				symlink(outside, shared)
				return outside
			}},
		{"relative link, two upstreams", []string{"two", "one"},
			func(shared, outside string) string {
				target, err := filepath.Rel(filepath.Dir(shared), outside)
				if err != nil {
					t.Fatal(err)
				}
				symlink(target, shared)
				return outside
			}},
		{"links outside", []string{"one"}, func(shared, outside string) string {
			alias := filepath.Join(physical(), "alias")
			symlink(outside, alias)
			symlink(alias, shared)
			return alias
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, outside := physical(), physical()
			sourceDir := filepath.Join(root, "sources", "x")
			if err := os.MkdirAll(sourceDir, 0o755); err != nil {
				t.Fatal(err)
			}
			shared := filepath.Join(sourceDir, "_shared")
			want := []string{root + ":" + root + ":ro"}
			var target string
			if tt.link != nil {
				target = tt.link(shared, outside)
			}
			// The patch is applied to every checkout, and each one gets its own line.
			var patch, content strings.Builder
			read := "cat"
			for _, dir := range tt.dirs {
				fmt.Fprintf(&patch, "--- a/%[1]s/file\n+++ b/%[1]s/file\n"+
					"@@ -1 +1 @@\n-upstream\n+patched %[1]s\n", dir)
				fmt.Fprintf(&content, "patched %s\n", dir)
				read += " sources/x/_shared/" + dir + "/file"
			}
			patches := filepath.Join(sourceDir, "patches")
			if err := os.Mkdir(patches, 0o755); err != nil {
				t.Fatal(err)
			}
			err := os.WriteFile(filepath.Join(patches, "0001-file.patch"),
				[]byte(patch.String()), 0o600)
			if err != nil {
				t.Fatal(err)
			}
			recipe := &manifest.Recipe{Name: "x",
				Patches: &manifest.Patches{Dir: "patches", Target: "_shared", Strict: true},
				Jobs: []manifest.TestJob{
					{Name: "pre", Image: "image", Steps: []string{read + " >result"}},
				}}
			for _, dir := range tt.dirs {
				checkout := manifest.Checkout{URL: url, Ref: "v1", Dir: "_shared/" + dir}
				if dir == "profile" {
					recipe.Profile = &checkout
				} else {
					recipe.Upstream = append(recipe.Upstream, checkout)
				}
			}
			if tt.link != nil {
				for _, dir := range slices.Sorted(slices.Values(tt.dirs)) {
					want = append(want,
						filepath.Join(outside, dir)+":"+filepath.Join(target, dir)+":ro")
				}
			}
			out := filepath.Join(t.TempDir(), "out")
			file, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			stdout := os.Stdout
			os.Stdout = file
			err = Run(t.Context(), root,
				&images.Env{Target: "pre", DryRun: true}, recipe)
			os.Stdout = stdout
			if err := errors.Join(err, file.Close()); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			words := strings.Fields(string(data))
			var got []string
			for i, word := range words {
				if word == "-v" {
					got = append(got, words[i+1])
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("volumes: got %q; want %q", got, want)
			}

			fs := mountingPodman(t)
			if err := Run(t.Context(), root, &images.Env{Target: "pre"}, recipe); err != nil {
				t.Fatal(err)
			}
			result, err := os.ReadFile(filepath.Join(fs, root, "result"))
			if err != nil {
				t.Fatal(err)
			}
			if string(result) != content.String() {
				t.Errorf("result: got %q; want %q", result, content.String())
			}
		})
	}
}
