package run

// cspell:ignore pipefail

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	ci "github.com/megalomania428/go-lib-ci"
)

// A printed command pasted into bash gives the program the same arguments, variables
// and directory.
func TestRunner_dryRun(t *testing.T) {
	// bash prints the physical directory in PWD, TMPDIR may be a symlink.
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(temp, "it's a dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	words := []string{"plain", "", "a b", "it's", `back\slash "$HOME" $(id) !x`, "~", "*",
		"two\nlines\n", "tab\t", "привет", "A=b;c"}
	c := Command{
		Name: "bash",
		Args: append([]string{"-c", `printf '%s\0' "$PWD" "$GANTRY_X" "$@"`, "x"},
			words...),
		Dir: dir,
		Env: []string{"GANTRY_X=1 '2'"},
	}
	var out strings.Builder
	if err := (&Runner{DryRun: true, Out: &out}).Run(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	got, err := ci.CommandOutput(t.Context(), ci.WithCommand("bash", "-c", out.String()))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join(append([]string{dir, "1 '2'"}, words...), "\x00") + "\x00"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	got, err = (&Runner{}).Output(t.Context(), c)
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}
func TestRunner_Steps(t *testing.T) {
	root := t.TempDir()
	steps := []string{`echo "$GANTRY_X" >a`, "false | true", "touch b"}
	env := []string{"GANTRY_X=1"}
	err := (&Runner{}).Steps(t.Context(), root, env, steps)
	if err == nil || !strings.Contains(err.Error(), "step 2: ") {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "a")); err != nil ||
		string(data) != "1\n" {
		t.Fatal(string(data), err)
	}
	if _, err := os.Stat(filepath.Join(root, "b")); err == nil {
		t.Fatal("a step ran after the failed one")
	}
	var out strings.Builder
	r := &Runner{DryRun: true, Out: &out}
	err = r.Steps(t.Context(), "/repo", env, []string{"make 'x'"})
	if err != nil {
		t.Fatal(err)
	}
	want := `(cd /repo && env GANTRY_X=1 bash -euo pipefail -c 'make '\''x'\''')` + "\n"
	if out.String() != want {
		t.Fatalf("got %s", out.String())
	}
}
