package release

// cspell:ignore appimage

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/megalomania428/container-images/golang/internal/manifest"
	ci "github.com/megalomania428/go-lib-ci"
)

const token = "fake-token-428"

type fakeAsset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	data string
}

type fakeRelease struct {
	ID     int64       `json:"id"`
	Tag    string      `json:"tag_name"`
	Name   string      `json:"name"`
	Body   string      `json:"body"`
	Draft  bool        `json:"draft"`
	Assets []fakeAsset `json:"assets"`
}

// fakeGitHub keeps the releases of one repository.
type fakeGitHub struct {
	t        *testing.T
	url      string
	mu       sync.Mutex
	releases []*fakeRelease
	next     int64
	requests []string
	// lose stores this many uploads and drops the reply to each.
	lose int
	// failure answers every request with this status and a body that echoes the token.
	failure int
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "Bearer "+token {
		f.t.Errorf("authorization of %s", r.URL.Path)
	}
	if f.failure != 0 {
		w.WriteHeader(f.failure)
		_, _ = io.WriteString(w, `{"message":"bad credentials `+token+`"}`)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/repos/o/n/releases")
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	switch {
	case path == "" && r.Method == http.MethodGet:
		f.reply(w, f.releases)
	case path == "" && r.Method == http.MethodPost:
		release := f.add(&fakeRelease{})
		if err := json.NewDecoder(r.Body).Decode(release); err != nil {
			f.t.Error(err)
		}
		f.reply(w, release)
	case parts[0] == "tags":
		tag := strings.Join(parts[1:], "/")
		i := slices.IndexFunc(f.releases, func(release *fakeRelease) bool {
			return release.Tag == tag && !release.Draft
		})
		if i < 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.reply(w, f.releases[i])
	case parts[0] == "assets":
		f.asset(w, r, parts[1])
	default:
		f.release(w, r, parts)
	}
}

func (f *fakeGitHub) release(w http.ResponseWriter, r *http.Request, parts []string) {
	id, _ := strconv.ParseInt(parts[0], 10, 64)
	i := slices.IndexFunc(f.releases, func(release *fakeRelease) bool {
		return release.ID == id
	})
	if i < 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	release := f.releases[i]
	switch {
	case len(parts) == 1 && r.Method == http.MethodPatch:
		if err := json.NewDecoder(r.Body).Decode(release); err != nil {
			f.t.Error(err)
		}
		f.reply(w, release)
	case len(parts) == 1:
		f.reply(w, release)
	case r.Method == http.MethodGet:
		f.reply(w, release.Assets)
	default:
		data, err := io.ReadAll(r.Body)
		if err != nil {
			f.t.Error(err)
		}
		asset := f.store(release, r.URL.Query().Get("name"), string(data))
		if f.lose > 0 {
			f.lose--
			panic(http.ErrAbortHandler)
		}
		f.reply(w, asset)
	}
}

func (f *fakeGitHub) asset(w http.ResponseWriter, r *http.Request, ref string) {
	id, _ := strconv.ParseInt(ref, 10, 64)
	for _, release := range f.releases {
		for i, asset := range release.Assets {
			if asset.ID != id {
				continue
			}
			if r.Method == http.MethodDelete {
				release.Assets = slices.Delete(release.Assets, i, i+1)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_, _ = io.WriteString(w, asset.data)
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
}

func (f *fakeGitHub) add(release *fakeRelease) *fakeRelease {
	f.next++
	release.ID = f.next
	f.releases = append(f.releases, release)
	return release
}

func (f *fakeGitHub) store(release *fakeRelease, name, data string) fakeAsset {
	f.next++
	asset := fakeAsset{ID: f.next, Name: name, data: data,
		URL: f.url + "/repos/o/n/releases/assets/" + strconv.FormatInt(f.next, 10)}
	release.Assets = append(release.Assets, asset)
	return asset
}

func (f *fakeGitHub) reply(w http.ResponseWriter, value any) {
	if err := json.NewEncoder(w).Encode(value); err != nil {
		f.t.Error(err)
	}
}

// files maps the names of the assets of a release to their content.
func (f *fakeGitHub) files(id int64) map[string][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	files := map[string][]string{}
	for _, release := range f.releases {
		if release.ID == id {
			for _, asset := range release.Assets {
				files[asset.Name] = append(files[asset.Name], asset.data)
			}
		}
	}
	return files
}

// serve points the clients of new publishers at a fake server with a short backoff.
func serve(t *testing.T) *fakeGitHub {
	t.Helper()
	fake := &fakeGitHub{t: t}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	fake.url = server.URL
	original := newGitHubClient
	t.Cleanup(func() { newGitHubClient = original })
	newGitHubClient = func(opts ...ci.GitHubOption) (*ci.GitHubClient, error) {
		return original(append(opts, ci.WithGitHubAPIBaseURL(server.URL),
			ci.WithGitHubUploadBaseURL(server.URL),
			ci.WithGitHubBackoff(ci.BackoffOptions{
				MaxRetriesTime: 200 * time.Millisecond, BackoffInitial: time.Millisecond,
				BackoffStep: time.Millisecond, BackoffStepAttempts: 1,
				BackoffCap: time.Millisecond,
			}))...)
	}
	t.Setenv("GH_TOKEN", token)
	return fake
}

func publisher(t *testing.T, log io.Writer) *Publisher {
	t.Helper()
	p, err := NewPublisher("o/n", false, log)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEventFromEnv(t *testing.T) {
	const draftName = "branch [topic] of AppImage binaries"
	const draftBody = draftName + " from recent commit by GitHub actions"
	draft := Event{Tag: "v999", Draft: true, Name: draftName, Body: draftBody}
	tests := []struct {
		name, event, ref, head, refName string
		want                            Event
		wantErr                         bool
	}{
		{name: "pull request takes the head ref", event: "pull_request",
			ref: "refs/pull/1/merge", head: "topic", refName: "1/merge", want: draft},
		{name: "schedule", event: "schedule", ref: "refs/heads/topic", refName: "topic",
			want: draft},
		{name: "push to master", event: "push", ref: "refs/heads/master", refName: "topic",
			want: draft},
		{name: "push of a tag with a slash", event: "push", ref: "refs/tags/a/1.0",
			want: Event{Tag: "a/1.0", Name: "AppImage [va/1.0] binaries",
				Body: "version [a/1.0] of AppImage binaries"}},
		{name: "push of another branch", event: "push", ref: "refs/heads/topic",
			refName: "topic", wantErr: true},
		{name: "push of an empty tag", event: "push", ref: "refs/tags/", wantErr: true},
		{name: "no context", wantErr: true},
		{name: "draft without a branch", event: "schedule", wantErr: true},
		{name: "another event", event: "workflow_dispatch", ref: "refs/heads/master",
			refName: "topic", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_EVENT_NAME", tt.event)
			t.Setenv("GITHUB_REF", tt.ref)
			t.Setenv("GITHUB_HEAD_REF", tt.head)
			t.Setenv("GITHUB_REF_NAME", tt.refName)
			got, err := EventFromEnv()
			if (err != nil) != tt.wantErr {
				t.Fatalf("EventFromEnv() error = %v, wantErr %v", err, tt.wantErr)
			}
			got.trigger = ""
			if got != tt.want {
				t.Errorf("EventFromEnv() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestPublisher_Ensure(t *testing.T) {
	fake := serve(t)
	p := publisher(t, io.Discard)
	draft := Event{Tag: "v999", Draft: true, Name: "branch [a]", Body: "from a"}
	first, err := p.Ensure(t.Context(), draft)
	if err != nil {
		t.Fatal(err)
	}
	draft.Name, draft.Body = "branch [b]", "from b"
	second, err := p.Ensure(t.Context(), draft)
	if err != nil || second != first || len(fake.releases) != 1 {
		t.Fatalf("the draft is not reused: %d %d %v", first, second, err)
	}
	got := *fake.releases[0]
	if !got.Draft || got.Tag != "v999" || got.Name != "branch [b]" || got.Body != "from b" {
		t.Errorf("draft = %+v", got)
	}
	tagged := Event{Tag: "1.0", Name: "AppImage [v1.0] binaries", Body: "version [1.0]"}
	released, err := p.Ensure(t.Context(), tagged)
	if err != nil || released == first || len(fake.releases) != 2 {
		t.Fatalf("release of a tag: %d %v", released, err)
	}
	again, err := p.Ensure(t.Context(), tagged)
	if err != nil || again != released || len(fake.releases) != 2 {
		t.Fatalf("the release is not reused: %d %v", again, err)
	}
	if got := *fake.releases[1]; got.Draft || got.Tag != "1.0" || got.Name != tagged.Name {
		t.Errorf("release = %+v", got)
	}
}

func TestPublisher_UploadFetch(t *testing.T) {
	fake := serve(t)
	release := fake.add(&fakeRelease{Tag: "v999", Draft: true})
	fake.store(release, "a.AppImage", "old")
	fake.store(release, "a.AppImage.sig", "kept")
	file := filepath.Join(t.TempDir(), "local.AppImage")
	if err := os.WriteFile(file, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := publisher(t, io.Discard)
	if err := p.Upload(t.Context(), release.ID, file, "a.AppImage"); err != nil {
		t.Fatal(err)
	}
	files := fake.files(release.ID)
	if len(files) != 2 || !slices.Equal(files["a.AppImage"], []string{"new"}) ||
		!slices.Equal(files["a.AppImage.sig"], []string{"kept"}) {
		t.Fatalf("assets = %v", files)
	}
	dir := filepath.Join(t.TempDir(), "out")
	path, err := p.Fetch(t.Context(), release.ID, "a.AppImage", dir)
	if err != nil || path != filepath.Join(dir, "a.AppImage") {
		t.Fatalf("Fetch() = %q, %v", path, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatalf("content %q, %v", data, err)
	}
	// An earlier file of the same name must not stand in for a missing asset.
	stale := filepath.Join(dir, "gone.AppImage")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Fetch(t.Context(), release.ID, "gone.AppImage", dir); err == nil {
		t.Fatal("a missing asset is fetched")
	}
}

// GitHub may store the asset and lose the reply; the repeat replaces that asset.
func TestPublisher_Upload_lostResponse(t *testing.T) {
	fake := serve(t)
	release := fake.add(&fakeRelease{Tag: "v999", Draft: true})
	fake.lose = 1
	file := filepath.Join(t.TempDir(), "a.AppImage")
	if err := os.WriteFile(file, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := publisher(t, io.Discard).Upload(t.Context(), release.ID, file, "a.AppImage")
	if err != nil {
		t.Fatal(err)
	}
	files := fake.files(release.ID)
	if len(files) != 1 || !slices.Equal(files["a.AppImage"], []string{"new"}) {
		t.Fatalf("assets = %v", files)
	}
	uploads := 0
	for _, request := range fake.requests {
		if strings.HasPrefix(request, http.MethodPost) {
			uploads++
		}
	}
	if uploads != 2 {
		t.Errorf("uploads = %d, requests = %v", uploads, fake.requests)
	}
}

func TestPublisher_errorsHideToken(t *testing.T) {
	for _, status := range []int{http.StatusUnprocessableEntity,
		http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			fake := serve(t)
			fake.failure = status
			// The SDK would print the reply to the stderr of its creation time.
			stderr, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
			if err != nil {
				t.Fatal(err)
			}
			original := os.Stderr
			t.Cleanup(func() { os.Stderr = original })
			os.Stderr = stderr
			var log strings.Builder
			p := publisher(t, &log)
			file := filepath.Join(t.TempDir(), "a.AppImage")
			if err := os.WriteFile(file, []byte("new"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, ensureErr := p.Ensure(t.Context(), Event{Tag: "v999", Draft: true})
			uploadErr := p.Upload(t.Context(), 1, file, "a.AppImage")
			_, fetchErr := p.Fetch(t.Context(), 1, "a.AppImage", t.TempDir())
			printed, err := os.ReadFile(stderr.Name())
			if err != nil {
				t.Fatal(err)
			}
			texts := []string{string(printed), log.String()}
			for _, err := range []error{ensureErr, uploadErr, fetchErr} {
				if err == nil || !strings.Contains(err.Error(), "o/n") {
					t.Fatalf("error without its operation: %v", err)
				}
				texts = append(texts, err.Error())
			}
			for _, text := range texts {
				if strings.Contains(text, token) {
					t.Errorf("the token is printed: %s", text)
				}
			}
		})
	}
}

func TestPublisher_dryRun(t *testing.T) {
	original := newGitHubClient
	t.Cleanup(func() { newGitHubClient = original })
	newGitHubClient = func(...ci.GitHubOption) (*ci.GitHubClient, error) {
		t.Error("a dry run made a client")
		return nil, nil
	}
	t.Setenv("GH_TOKEN", "")
	var log strings.Builder
	p, err := NewPublisher("o/n", true, &log)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "out")
	id, err := p.Ensure(t.Context(), Event{Tag: "v999", Draft: true})
	if err != nil || id != 0 {
		t.Fatalf("Ensure() = %d, %v", id, err)
	}
	if err := p.Upload(t.Context(), 0, "/none", "a.AppImage"); err != nil {
		t.Fatal(err)
	}
	path, err := p.Fetch(t.Context(), 0, "", dir)
	if err != nil || path != filepath.Join(dir, "<appimage-asset>") {
		t.Fatalf("Fetch() = %q, %v", path, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("a dry run made the directory")
	}
	for _, want := range []string{"ensure release", "tag=v999", "repo=o/n",
		"release=<release-id>", "path=/none", "name=<appimage-asset>"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log without %q: %s", want, log.String())
		}
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

// A plan that cannot be written must not pass for a successful dry run.
func TestPublisher_dryRun_logError(t *testing.T) {
	failure := errors.New("no space left")
	p, err := NewPublisher("o/n", true, failingWriter{failure})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "out")
	tests := []struct {
		name, action, zero string
		run                func() (string, error)
	}{
		{name: "ensure", action: "ensure release v999", zero: "0",
			run: func() (string, error) {
				id, err := p.Ensure(t.Context(), Event{Tag: "v999", Draft: true})
				return strconv.FormatInt(id, 10), err
			}},
		{name: "upload", action: "upload of a.AppImage",
			run: func() (string, error) {
				return "", p.Upload(t.Context(), 0, "/none", "a.AppImage")
			}},
		{name: "fetch", action: "fetch of a.AppImage",
			run: func() (string, error) {
				return p.Fetch(t.Context(), 0, "a.AppImage", dir)
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.run()
			if !errors.Is(err, failure) || !strings.Contains(err.Error(), tt.action) {
				t.Errorf("error = %v, want %q wrapping %v", err, tt.action, failure)
			}
			if got != tt.zero {
				t.Errorf("result = %q, want %q", got, tt.zero)
			}
		})
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("a dry run made the directory")
	}
}

func TestNewPublisher(t *testing.T) {
	for _, repo := range []string{"", "o", "o/", "/n", "o/n/x", "o/..", "o n/x"} {
		if _, err := NewPublisher(repo, true, io.Discard); err == nil {
			t.Errorf("repository %q is taken", repo)
		}
	}
	t.Setenv("GH_TOKEN", "")
	if _, err := NewPublisher("o/n", false, io.Discard); err == nil {
		t.Error("a publisher without a token")
	}
}

func TestIDFromEnv(t *testing.T) {
	tests := []struct {
		name, repo, id string
		dry            bool
		want           int64
		wantErr        bool
	}{
		{name: "both", repo: "o/n", id: "7", want: 7},
		{name: "no ID", repo: "o/n", wantErr: true},
		{name: "no repo", id: "7", wantErr: true},
		{name: "foreign repo", repo: "o/other", id: "7", wantErr: true},
		{name: "zero", repo: "o/n", id: "0", wantErr: true},
		{name: "negative", repo: "o/n", id: "-1", wantErr: true},
		{name: "sign", repo: "o/n", id: "+1", wantErr: true},
		{name: "text", repo: "o/n", id: "7a", wantErr: true},
		{name: "overflow", repo: "o/n", id: "9223372036854775808", wantErr: true},
		{name: "dry without both", dry: true},
		{name: "dry without repo", id: "7", dry: true, want: 7},
		{name: "dry without ID", repo: "o/n", dry: true},
		{name: "dry with a bad ID only", id: "0", dry: true, wantErr: true},
		{name: "dry with a foreign repo only", repo: "o/other", dry: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GANTRY_RELEASE_REPO", tt.repo)
			t.Setenv("GANTRY_RELEASE_ID", tt.id)
			got, err := IDFromEnv("o/n", tt.dry)
			if (err != nil) != tt.wantErr {
				t.Fatalf("IDFromEnv() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("IDFromEnv() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRelease_AssetName(t *testing.T) {
	recipe := &manifest.Recipe{Name: "app.x", Version: "1.0"}
	tests := []struct {
		name, run, attempt string
		draft              bool
		want               string
		wantErr            bool
	}{
		{name: "release", want: "app.x-1.0.AppImage"},
		{name: "draft", run: "42", attempt: "1", draft: true,
			want: "app.x-1_0_dev_42_1.AppImage"},
		{name: "no run", attempt: "1", draft: true, wantErr: true},
		{name: "no attempt", run: "42", draft: true, wantErr: true},
		{name: "leading zero", run: "042", attempt: "1", draft: true, wantErr: true},
		{name: "zero", run: "42", attempt: "0", draft: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_RUN_NUMBER", tt.run)
			t.Setenv("GITHUB_RUN_ATTEMPT", tt.attempt)
			got, err := AssetName(recipe, tt.draft)
			if (err != nil) != tt.wantErr {
				t.Fatalf("AssetName() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("AssetName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTestAssetName(t *testing.T) {
	recipe := &manifest.Recipe{Name: "app.x", Version: "1.0"}
	tests := []struct {
		name, asset string
		dry         bool
		want        string
		wantErr     bool
	}{
		{name: "earlier attempt", asset: "app.x-1_0_dev_42_1.AppImage",
			want: "app.x-1_0_dev_42_1.AppImage"},
		{name: "another source", asset: "app-1_0_dev_42_1.AppImage", wantErr: true},
		{name: "longer source", asset: "app.x-2-1_0_dev_42_1.AppImage", wantErr: true},
		{name: "another run", asset: "app.x-1_0_dev_421_1.AppImage", wantErr: true},
		{name: "release name", asset: "app.x-1.0.AppImage", wantErr: true},
		{name: "no attempt", asset: "app.x-1_0_dev_42_.AppImage", wantErr: true},
		{name: "path", asset: "x/app.x-1_0_dev_42_1.AppImage", wantErr: true},
		{name: "missing", wantErr: true},
		{name: "missing in a dry run", dry: true},
		{name: "wrong in a dry run", asset: "other.AppImage", dry: true, wantErr: true},
	}
	t.Setenv("GITHUB_RUN_NUMBER", "42")
	t.Setenv("GITHUB_RUN_ATTEMPT", "2")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GANTRY_APPIMAGE_ASSET", tt.asset)
			got, err := TestAssetName(recipe, tt.dry)
			if (err != nil) != tt.wantErr {
				t.Fatalf("TestAssetName() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("TestAssetName() = %q, want %q", got, tt.want)
			}
		})
	}
}
