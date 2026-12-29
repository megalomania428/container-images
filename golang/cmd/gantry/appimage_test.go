package main

// cspell:ignore appimage gantry pipefail

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const testRecipe = "version: '1.0'\ncontainer: false\nparams: {FLAVOR: plain}\n" +
	"appimage: {image: 'localhost/${TAG}:local', script: pack.sh}\n" +
	"tests: {post: {appimage: true, steps: ['" + testStep + "']}}\n"

// The step records what it gets; it has no single quote, so YAML takes it verbatim.
const testStep = `printf "%s\n" "$(cat "$GANTRY_APPIMAGE_FILE")" ` +
	`"$GANTRY_APPIMAGE_FILE" ` +
	`"$GANTRY_SOURCE $GANTRY_VERSION $GANTRY_PARAM_FLAVOR" ` +
	`"$GANTRY_REGISTRY $GANTRY_TARGET [$GH_TOKEN]" ` +
	`"[${APPIMAGE_FILE-}][${TAG-}][${IMAGE_VER-}][${TARGET_REGISTRY-}]" >seen`

// The packer prints progress to stdout and writes the AppImage into /output.
const fakePodman = "#!/usr/bin/env bash\nset -ueo pipefail\n" +
	"printf '%s\\n' \"$*\" >>\"${PODMAN_LOG}\"\necho 'progress of the packer'\n" +
	"for arg in \"$@\"; do\n" +
	"[[ \"${arg}\" != *:/output:z ]] ||\n" +
	"printf 'packed' >\"${arg%:/output:z}/app.x-1.0.AppImage\"\ndone\n"

type testRepo struct {
	root, log string
	mu        sync.Mutex
	requests  []string
	uploads   map[string]string
}

// newTestRepo makes a repository with one recipe, a fake podman and a fake GitHub that
// the real SDK client reaches: it clones the default transport.
func newTestRepo(t *testing.T, assets map[string]string) *testRepo {
	t.Helper()
	repo := &testRepo{root: t.TempDir(), uploads: map[string]string{}}
	bin := t.TempDir()
	repo.log = filepath.Join(bin, "podman.log")
	recipe := filepath.Join(repo.root, "sources", "app.x", "build.yaml")
	if err := os.MkdirAll(filepath.Dir(recipe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recipe, []byte(testRecipe), 0o644); err != nil {
		t.Fatal(err)
	}
	err := os.WriteFile(filepath.Join(bin, "podman"), []byte(fakePodman), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(repo.github(t, assets))
	t.Cleanup(server.Close)
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	transport := original.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialTLSContext = func(ctx context.Context, network, _ string) (
		net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	http.DefaultTransport = transport
	for name, value := range map[string]string{
		"PATH":       bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"PODMAN_LOG": repo.log, "GH_TOKEN": "fake-token-428",
		"GITHUB_EVENT_NAME": "pull_request", "GITHUB_REF": "refs/pull/1/merge",
		"GITHUB_HEAD_REF": "topic", "GITHUB_REF_NAME": "1/merge",
		"GITHUB_REPOSITORY": "o/n", "GITHUB_RUN_NUMBER": "42",
		"GITHUB_RUN_ATTEMPT": "1", "GITHUB_OUTPUT": "", "GANTRY_SOURCE": "app.x",
		"GANTRY_TARGET": "post", "GANTRY_MODE": "", "GANTRY_VERSION_SUFFIX": "",
		"GANTRY_DRY_RUN": "", "GANTRY_APPIMAGE": "", "GANTRY_DATE": "",
		"GANTRY_REGISTRY": "localhost/test", "GANTRY_RELEASE_ID": "7",
		"GANTRY_RELEASE_REPO": "o/n", "GANTRY_APPIMAGE_ASSET": "",
	} {
		t.Setenv(name, value)
	}
	return repo
}

// github has the release 7 with the assets given as name to content.
func (repo *testRepo) github(t *testing.T, assets map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repo.mu.Lock()
		defer repo.mu.Unlock()
		repo.requests = append(repo.requests, r.Method+" "+r.URL.Path)
		path := strings.TrimPrefix(r.URL.Path, "/repos/o/n/releases")
		name, isAsset := strings.CutPrefix(path, "/assets/")
		switch {
		case isAsset:
			_, _ = io.WriteString(w, assets[name])
		case path == "/7":
			var list []string
			for name := range assets {
				list = append(list, `{"name":"`+name+`","url":`+
					`"https://api.github.com/repos/o/n/releases/assets/`+name+`"}`)
			}
			_, _ = io.WriteString(w, `{"id":7,"assets":[`+strings.Join(list, ",")+`]}`)
		case path == "/7/assets" && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `[]`)
		case path == "/7/assets":
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			repo.uploads[r.URL.Query().Get("name")] = string(data)
			_, _ = io.WriteString(w, `{"id":1}`)
		case path == "" && r.Method == http.MethodPost:
			_, _ = io.WriteString(w, `{"id":7}`)
		default:
			_, _ = io.WriteString(w, `[]`)
		}
	})
}

// capture runs a command and returns what it has written to stdout and stderr.
func capture(t *testing.T, command func(context.Context, string) error, root string) (
	string, string, error) {
	t.Helper()
	dir := t.TempDir()
	var files [2]*os.File
	for i, name := range []string{"stdout", "stderr"} {
		file, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[i] = file
	}
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = files[0], files[1]
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	err := command(t.Context(), root)
	var texts [2]string
	for i, file := range files {
		data, readErr := os.ReadFile(file.Name())
		if readErr != nil {
			t.Fatal(readErr)
		}
		texts[i] = string(data)
	}
	return texts[0], texts[1], err
}

func Test_runAppImage(t *testing.T) {
	repo := newTestRepo(t, nil)
	t.Setenv("GITHUB_ACTIONS", "true")
	stdout, stderr, err := capture(t, runAppImage, repo.root)
	if err != nil {
		t.Fatal(err, stderr)
	}
	const name = "app.x-1_0_dev_42_1.AppImage"
	if stdout != "appimage_asset="+name+"\n" {
		t.Errorf("stdout = %q", stdout)
	}
	if len(repo.uploads) != 1 || repo.uploads[name] != "packed" {
		t.Errorf("uploads = %v", repo.uploads)
	}
	if !strings.Contains(stderr, "progress of the packer") {
		t.Errorf("stderr = %q", stderr)
	}
	args, err := os.ReadFile(repo.log)
	wantArgs := "--pull=never --device /dev/fuse"
	wantEnv := "-e GANTRY_SOURCE=app.x -e GANTRY_VERSION=1.0 -e GANTRY_PYENV_VERSION="
	if err != nil || !strings.Contains(string(args), wantArgs) ||
		!strings.Contains(string(args), wantEnv) {
		t.Errorf("packer args = %q, err = %v", args, err)
	}
}

func Test_runEnsureRelease(t *testing.T) {
	repo := newTestRepo(t, nil)
	file := filepath.Join(t.TempDir(), "output")
	if err := os.WriteFile(file, []byte("before=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_OUTPUT", file)
	stdout, stderr, err := capture(t, runEnsureRelease, repo.root)
	if err != nil || stdout != "" {
		t.Fatal(err, stdout, stderr)
	}
	want := "before=1\nrelease_id=7\nrelease_repo=o/n\n"
	if data, err := os.ReadFile(file); err != nil || string(data) != want {
		t.Errorf("outputs = %q, %v", data, err)
	}
	repo.requests = nil
	t.Setenv("GITHUB_OUTPUT", "")
	t.Setenv("GANTRY_MODE", "skip")
	t.Setenv("GANTRY_VERSION_SUFFIX", "1")
	stdout, _, err = capture(t, runEnsureRelease, repo.root)
	if err != nil || stdout != "" || len(repo.requests) != 0 {
		t.Errorf("skip: %q %v %v", stdout, repo.requests, err)
	}
}

// A rerun of the test alone takes the asset of the first attempt of the build.
func Test_runTestAppImage(t *testing.T) {
	repo := newTestRepo(t, map[string]string{
		"app.x-1_0_dev_42_1.AppImage": "of the build",
		"app.x-1_0_dev_42_2.AppImage": "of another attempt",
		"other-1_0_dev_42_1.AppImage": "of another source",
	})
	oldNames := []string{"APPIMAGE_FILE", "TAG", "IMAGE_VER", "TARGET_REGISTRY"}
	for _, name := range oldNames {
		t.Setenv(name, "")
	}
	t.Setenv("GITHUB_RUN_ATTEMPT", "2")
	t.Setenv("GANTRY_APPIMAGE_ASSET", "app.x-1_0_dev_42_1.AppImage")
	stdout, stderr, err := capture(t, runTestAppImage, repo.root)
	if err != nil || stdout != "" {
		t.Fatal(err, stdout, stderr)
	}
	path := filepath.Join(repo.root, "appimage-output", "app.x-1_0_dev_42_1.AppImage")
	want := "of the build\n" + path + "\napp.x 1.0 plain\n" +
		"localhost/test post []\n[][][][]\n"
	data, err := os.ReadFile(filepath.Join(repo.root, "seen"))
	if err != nil || string(data) != want {
		t.Errorf("seen = %q, want %q, %v", data, want, err)
	}
}

func Test_commandsWithoutResults(t *testing.T) {
	commands := map[string]func(context.Context, string) error{
		"ensure-release": runEnsureRelease,
		"appimage":       runAppImage,
		"test-appimage":  runTestAppImage,
	}
	tests := []struct {
		name, dry, repo, id string
		commands            []string
		wantErr             bool
	}{
		{name: "dry run without results", dry: "1",
			commands: []string{"ensure-release", "appimage", "test-appimage"}},
		{name: "dry run with a bad ID and no repository", dry: "1", id: "0",
			commands: []string{"appimage", "test-appimage"}, wantErr: true},
		{name: "dry run with a foreign repository and no ID", dry: "1", repo: "o/other",
			commands: []string{"appimage", "test-appimage"}, wantErr: true},
		{name: "bad ID", repo: "o/n", id: "0",
			commands: []string{"appimage", "test-appimage"}, wantErr: true},
		{name: "foreign repository", repo: "o/other", id: "7",
			commands: []string{"appimage", "test-appimage"}, wantErr: true},
	}
	for _, tt := range tests {
		for _, name := range tt.commands {
			t.Run(tt.name+" "+name, func(t *testing.T) {
				repo := newTestRepo(t, nil)
				output := filepath.Join(t.TempDir(), "output")
				t.Setenv("GITHUB_OUTPUT", output)
				t.Setenv("GANTRY_DRY_RUN", tt.dry)
				t.Setenv("GANTRY_RELEASE_REPO", tt.repo)
				t.Setenv("GANTRY_RELEASE_ID", tt.id)
				if tt.dry != "" {
					t.Setenv("GH_TOKEN", "")
				}
				stdout, stderr, err := capture(t, commands[name], repo.root)
				if (err != nil) != tt.wantErr {
					t.Fatalf("error = %v, wantErr %v, stderr %s", err, tt.wantErr, stderr)
				}
				if !tt.wantErr && !strings.Contains(stderr, "dry-run: ") {
					t.Errorf("no action is printed: %s", stderr)
				}
				if stdout != "" || len(repo.requests) != 0 {
					t.Errorf("stdout = %q, requests = %v", stdout, repo.requests)
				}
				for _, path := range []string{output, repo.log,
					filepath.Join(repo.root, "appimage-output"),
					filepath.Join(repo.root, "seen")} {
					if _, err := os.Stat(path); !os.IsNotExist(err) {
						t.Errorf("%s is made", path)
					}
				}
			})
		}
	}
}
