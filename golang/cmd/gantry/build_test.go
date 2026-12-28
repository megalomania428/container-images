package main

// cspell:ignore esac gantry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	ci "github.com/megalomania428/go-lib-ci"
)

func TestBuildExitCountsSources(t *testing.T) {
	t.Chdir(t.TempDir())
	err := ci.RunCommand(t.Context(), ci.WithCommand("git", "init", "-q"))
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	podman := filepath.Join(bin, "podman")
	script := "#!/bin/sh\nfor arg; do\n case $arg in\n  TAG=good) exit 0;;\n" +
		" esac\ndone\nexit 9\n"
	if err := os.WriteFile(podman, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GANTRY_SOURCES", "bad-first bad-last good")
	for _, key := range []string{"APPIMAGE", "DATE", "DRY_RUN", "MODE", "REGISTRY", "TARGET",
		"VERSION_SUFFIX"} {
		t.Setenv("GANTRY_"+key, "")
	}
	for _, name := range []string{"bad-first", "bad-last", "good"} {
		dir := filepath.Join("sources", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		err := os.WriteFile(filepath.Join(dir, "build.yaml"),
			[]byte("---\nversion: '1.2.3'\n"), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}
	if rc := run(t.Context(), []string{"build"}); rc != 2 {
		t.Fatalf("exit code = %d, want 2", rc)
	}
}

func TestBuildRefusesGitEnvBeforeGit(t *testing.T) {
	t.Setenv("GIT_DIR", "")
	t.Setenv("PATH", t.TempDir())
	log, err := os.CreateTemp(t.TempDir(), "stderr-")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = log
	t.Cleanup(func() {
		os.Stderr = old
		_ = log.Close()
	})
	if rc := run(t.Context(), []string{"build"}); rc != 1 {
		t.Fatalf("exit code = %d, want 1", rc)
	}
	text, err := os.ReadFile(log.Name())
	if err != nil || !strings.Contains(string(text), "GIT_DIR is set") {
		t.Fatalf("stderr = %q, read error = %v", text, err)
	}
}
