package assets

// cspell:ignore gantry gitdir pipefail

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/megalomania428/container-images/golang/internal/manifest"
)

// write creates files below root; content "-> x" makes a symlink to x.
func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		if target, ok := strings.CutPrefix(content, "-> "); ok {
			err = os.Symlink(target, file)
		} else {
			err = os.WriteFile(file, []byte(content), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// read returns the files below dir in the form of write, a directory without entries
// as "dir".
func read(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(file string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		switch {
		case e.IsDir():
			entries, err := os.ReadDir(file)
			if err == nil && len(entries) == 0 {
				files[name] = "dir"
			}
			return err
		case e.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(file)
			files[name] = "-> " + target
			return err
		}
		data, err := os.ReadFile(file)
		files[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
func same(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	if got := read(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
func asset(kind manifest.AssetKind, source, dest string) manifest.Asset {
	return manifest.Asset{Kind: kind, Source: source, Dest: dest}
}
func TestContext_Stage(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"lib/a.sh":            "a",
		"lib/.hidden":         "h",
		"lib/sub/b.sh":        "b",
		"lib/sub/.dot/c.sh":   "c",
		"parts/one/f":         "1",
		"parts/two words/f":   "2",
		"parts/file":          "3",
		"sources/x/_shared/s": "stale",
		"sources/x/prepare.sh": "#!/usr/bin/env bash\nset -ueo pipefail\n" +
			"printf '%s' \"${GANTRY_SOURCE}\" " +
			">\"sources/${GANTRY_SOURCE}/_shared/lib/name\"\n",
		"names/a/f":   "a",
		"names/b/f":   "b",
		"names/a/d/x": "x",
		"names/b/d/y": "y",
		"own/f":       "o",
	})
	for name, mode := range map[string]os.FileMode{
		"lib/a.sh": 0o755, "sources/x/prepare.sh": 0o755,
		"parts/one": 0o700, "own": 0o700,
	} {
		if err := os.Chmod(filepath.Join(root, name), mode); err != nil {
			t.Fatal(err)
		}
	}
	c := New(root, &manifest.Recipe{
		Name: "x",
		Assets: []manifest.Asset{
			asset(manifest.AssetDir, "lib", "_shared/lib"),
			asset(manifest.AssetFile, "parts/file", "_shared/new/name"),
			asset(manifest.AssetFile, "parts/file", "_shared/lib"),
			asset(manifest.AssetGlob, "lib/**/*.sh", "_shared/flat"),
			asset(manifest.AssetGlobDirs, "parts/*", "_shared/parts"),
			asset(manifest.AssetGlob, "names/*/*", "_shared/names"),
			asset(manifest.AssetDir, "own", "_shared/own"),
		},
		Prepare: []string{"prepare.sh"},
	})
	want := map[string]string{
		"lib/a.sh":          "a",
		"lib/.hidden":       "h",
		"lib/sub/b.sh":      "b",
		"lib/sub/.dot/c.sh": "c",
		"lib/file":          "3",
		"lib/name":          "x",
		"new/name":          "3",
		"flat/a.sh":         "a",
		"flat/b.sh":         "b",
		"parts/one/f":       "1",
		"parts/two words/f": "2",
		"names/f":           "b",
		"names/d/x":         "x",
		"names/d/y":         "y",
		"own/f":             "o",
	}
	shared := filepath.Join(root, "sources/x/_shared")
	for range 2 {
		if err := c.Stage(t.Context()); err != nil {
			t.Fatal(err)
		}
		same(t, shared, want)
	}
	// The destination of a directory asset takes no mode of the source.
	for name, mode := range map[string]os.FileMode{
		"flat/a.sh": 0o755, "parts/one": 0o700, "own": 0o755,
	} {
		info, err := os.Stat(filepath.Join(shared, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Error(name, info.Mode())
		}
	}
	c.recipe.Assets, c.recipe.Prepare = nil, nil
	if err := c.Stage(t.Context()); err != nil {
		t.Fatal(err)
	}
	same(t, shared, want)
}
func TestContext_Stage_errors(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"dir/file":             "1",
		"linked/deep/link":     "-> ../../dir/file",
		"alias":                "-> dir",
		"sources/x/build.yaml": "",
		"clash/a/n":            "file",
		"clash/b/n/x":          "dir",
		"crash/a/n/x":          "dir",
		"crash/b/n":            "file",
	})
	for name, tt := range map[string]struct {
		asset manifest.Asset
		want  string
	}{
		"missing": {asset(manifest.AssetFile, "no", "_shared/no"), "no such file"},
		"empty glob": {asset(manifest.AssetGlob, "dir/*.no", "_shared/a"),
			"the glob matches nothing"},
		"directory as file": {asset(manifest.AssetFile, "dir", "_shared/a"),
			"needs a trailing slash"},
		"file as directory": {asset(manifest.AssetDir, "dir/file", "_shared/a"),
			"drop the trailing slash"},
		"nested link": {asset(manifest.AssetDir, "linked", "_shared/a"),
			"linked/deep/link is a symlink"},
		"parent link": {asset(manifest.AssetFile, "alias/file", "_shared/a"),
			"alias is a symlink"},
		"glob link": {asset(manifest.AssetGlobDirs, "al*", "_shared/a"),
			"alias is a symlink"},
		"into itself": {asset(manifest.AssetDir, "sources/x", "_shared/a"),
			"sources/x/_shared/a is inside sources/x"},
		"directory over file": {asset(manifest.AssetGlob, "clash/*/*", "_shared/a"),
			"file exists"},
		"file over directory": {asset(manifest.AssetGlob, "crash/*/*", "_shared/a"),
			"is a directory"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &manifest.Recipe{Name: "x", Assets: []manifest.Asset{tt.asset}}
			err := New(root, r).Stage(t.Context())
			if err == nil || !strings.Contains(err.Error(), tt.want) ||
				!strings.HasPrefix(err.Error(), "sources/x: asset ") {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
			_, err = os.Lstat(filepath.Join(root, "sources/x/_shared/a"))
			if name == "into itself" && err == nil {
				t.Error("created the destination inside the source")
			}
		})
	}
	r := &manifest.Recipe{Name: "none",
		Assets: []manifest.Asset{asset(manifest.AssetDir, "dir", "_shared")}}
	if err := New(root, r).Stage(t.Context()); err == nil {
		t.Fatal("staged into a missing source")
	}
	r.Assets = nil
	err := New(root, r).Stage(t.Context())
	if err == nil || !strings.HasPrefix(err.Error(), "sources/none: ") {
		t.Fatalf("got %v for a missing source without assets", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "sources/none")); err == nil {
		t.Fatal("created the missing source")
	}
}

// archive makes a tar with the files below the directory top.
func archive(t *testing.T, files map[string]string) string {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for name, content := range files {
		err := w.WriteHeader(&tar.Header{Name: "top/" + name, Mode: 0o644,
			Size: int64(len(content))})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}
func digest(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}
func TestContext_Fill(t *testing.T) {
	first := archive(t, map[string]string{"a": "1", "b": "1"})
	second := archive(t, map[string]string{"b": "2"})
	served, requests := first, 0
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			requests++
			_, _ = w.Write([]byte(served))
		}))
	defer server.Close()
	root := t.TempDir()
	write(t, root, map[string]string{
		"sources/x/files/f":             "f",
		"sources/x/_shared/up/old/left": "left",
	})
	r := &manifest.Recipe{
		Name: "x",
		Downloads: []manifest.Download{{URL: server.URL + "/a.tar",
			SHA256: digest(first), Dest: "_shared/downloads/a.tar"}},
		Extract: []manifest.Extract{
			{Archive: "_shared/downloads/a.tar", Dest: "_shared/up/old", Strip: 1,
				Clean: "_shared/up/old"},
			{Archive: "_shared/downloads/a.tar", Dest: "_shared/up/old"},
		},
		Files: []manifest.File{{Path: "_shared/up/versions.env", Content: "A=1\n"}},
		Copy: []manifest.Copy{
			{Src: "files", Dst: "_shared/up/files"},
			{Src: "files/f", Dst: "_shared/up/renamed"},
			{Src: "absent", Dst: "_shared/up/late", AfterPatches: true},
		},
	}
	fill := func(wantRequests int) {
		t.Helper()
		if err := New(root, r).Fill(t.Context()); err != nil {
			t.Fatal(err)
		}
		if requests != wantRequests {
			t.Fatalf("%d requests, want %d", requests, wantRequests)
		}
	}
	fill(1)
	fill(1)
	want := map[string]string{
		"downloads/a.tar": first,
		"up/old/a":        "1",
		"up/old/b":        "1",
		"up/old/top/a":    "1",
		"up/old/top/b":    "1",
		"up/versions.env": "A=1\n",
		"up/files/f":      "f",
		"up/renamed":      "f",
	}
	shared := filepath.Join(root, "sources/x/_shared")
	same(t, shared, want)
	// The recipe moved to another archive under the same name.
	served, r.Downloads[0].SHA256 = second, digest(second)
	fill(2)
	want["downloads/a.tar"], want["up/old/b"], want["up/old/top/b"] = second, "2", "2"
	delete(want, "up/old/a")
	delete(want, "up/old/top/a")
	same(t, shared, want)
	// A download with a wrong digest keeps the previous file and stops the build.
	served, r.Downloads[0].SHA256 = "broken", digest("other")
	if err := New(root, r).Fill(t.Context()); err == nil {
		t.Fatal("accepted a wrong digest")
	}
	same(t, shared, want)
}
func TestContext_Finish(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"profile/config":                             "new",
		"sources/x/_shared/profile/.git/config":      "previous",
		"sources/x/_shared/up/src/.git/HEAD":         "h",
		"sources/x/_shared/up/src/a":                 "a",
		"sources/x/_shared/up/src/link":              "-> missing/target",
		"sources/x/_shared/up/src/deep/.git":         "gitdir: x",
		"sources/x/_shared/up/src/deep/dir/b":        "b",
		"sources/x/_shared/up/container/src/stale":   "s",
		"sources/x/_shared/up/container/Dockerfile":  "FROM scratch",
		"sources/x/_shared/up/container/merged/a":    "old",
		"sources/x/_shared/up/container/merged/keep": "k",
	})
	r := &manifest.Recipe{
		Name:    "x",
		Profile: &manifest.Checkout{Dir: "_shared/profile", GitConfig: "profile/config"},
		Copy: []manifest.Copy{
			{Src: "_shared/up/src", Dst: "_shared/up/container/src", Replace: true,
				AfterPatches: true},
			{Src: "_shared/up/src", Dst: "_shared/up/container/merged",
				AfterPatches: true},
		},
		Context: "_shared/up/container",
		File:    "_shared/up/container/Dockerfile",
	}
	c := New(root, r)
	if err := c.GitConfig(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := c.Finish(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	same(t, filepath.Join(root, "sources/x/_shared/profile"),
		map[string]string{".git/config": "new"})
	same(t, filepath.Join(root, c.Dir()), map[string]string{
		"Dockerfile":        "FROM scratch",
		"src/a":             "a",
		"src/link":          "-> missing/target",
		"src/deep/dir/b":    "b",
		"merged/a":          "a",
		"merged/keep":       "k",
		"merged/link":       "-> missing/target",
		"merged/deep/dir/b": "b",
	})
	if c.Dir() != "sources/x/_shared/up/container" ||
		c.File() != "sources/x/_shared/up/container/Dockerfile" {
		t.Fatal(c.Dir(), c.File())
	}
	for _, file := range []string{"_shared/up/none", "_shared/up/container"} {
		r.File = file
		if err := c.Finish(t.Context()); err == nil {
			t.Fatalf("accepted %s as a Dockerfile", file)
		}
	}
}
func TestContext_Fill_copy(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"sources/x/files/read-only":   "r",
		"sources/x/files/to-dir":      "-> tree",
		"sources/x/files/dangling":    "-> missing",
		"sources/x/files/tree/f":      "f",
		"sources/x/_shared/up/sub/f":  "sub",
		"sources/x/_shared/up/dir/f":  "f",
		"sources/x/_shared/up/link":   "previous",
		"sources/x/_shared/up/f":      "f",
		"sources/x/_shared/up/f.link": "-> f",
		"sources/x/_shared/up/kept/f": "k",
	})
	kept := filepath.Join(root, "sources/x/_shared/up/kept")
	if err := os.Chmod(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	readOnly := filepath.Join(root, "sources/x/files/read-only")
	if err := os.Chmod(readOnly, 0o444); err != nil {
		t.Fatal(err)
	}
	write(t, root, map[string]string{"sources/x/files/private/p": "p"})
	private := filepath.Join(root, "sources/x/files/private")
	if err := os.Chmod(private, 0o700); err != nil {
		t.Fatal(err)
	}
	r := &manifest.Recipe{Name: "x", Copy: []manifest.Copy{
		{Src: "files/read-only", Dst: "_shared/up/read-only"},
		{Src: "files/to-dir", Dst: "_shared/up/link"},
		{Src: "files/dangling", Dst: "_shared/up/new/dangling"},
		{Src: "files/dangling", Dst: "_shared/up/dir"},
		{Src: "files/private", Dst: "_shared/up/private"},
		{Src: "files/private", Dst: "_shared/up/kept"},
	}}
	want := map[string]string{
		"read-only":    "r",
		"link":         "-> tree",
		"new/dangling": "-> missing",
		"dir/dangling": "-> missing",
		"dir/f":        "f",
		"sub/f":        "sub",
		"f":            "f",
		"f.link":       "-> f",
		"private/p":    "p",
		"kept/f":       "k",
		"kept/p":       "p",
	}
	for _, content := range []string{"r", "changed"} {
		if err := os.Chmod(readOnly, 0o644); err != nil {
			t.Fatal(err)
		}
		write(t, root, map[string]string{"sources/x/files/read-only": content})
		if err := os.Chmod(readOnly, 0o444); err != nil {
			t.Fatal(err)
		}
		want["read-only"] = content
		if err := New(root, r).Fill(t.Context()); err != nil {
			t.Fatal(err)
		}
		same(t, filepath.Join(root, "sources/x/_shared/up"), want)
	}
	// A new directory takes the mode of the source, an existing one keeps its own.
	for name, mode := range map[string]os.FileMode{"private": 0o700, "kept": 0o755} {
		info, err := os.Stat(filepath.Join(root, "sources/x/_shared/up", name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Error(name, info.Mode())
		}
	}
	for _, dst := range []string{"_shared/up/sub", "_shared/up", "_shared"} {
		r.Copy = []manifest.Copy{{Src: "_shared/up", Dst: dst, Replace: true}}
		if err := New(root, r).Fill(t.Context()); err == nil {
			t.Fatalf("replaced %s with a tree around or inside it", dst)
		}
		same(t, filepath.Join(root, "sources/x/_shared/up"), want)
	}
}

func TestContext_Fill_overlap(t *testing.T) {
	files := map[string]string{
		"v1/etc/f":  "f",
		"current":   "-> v1",
		"dl/a.tar":  "tar",
		"dl-link":   "-> dl",
		"a.link":    "-> dl/a.tar",
		"other/dir": "-> ../v1",
		"up/v1/f":   "f",
		"up/v1/a":   "tar",
		"up/now":    "-> v1",
		"u":         "-> up",
		"via":       "-> u/now",
		"loop":      "-> pool",
		"pool":      "-> loop",
	}
	replace := func(src, dst string) *manifest.Recipe {
		return &manifest.Recipe{
			Copy: []manifest.Copy{{Src: src, Dst: dst, Replace: true}}}
	}
	merge := func(src, dst string) *manifest.Recipe {
		return &manifest.Recipe{Copy: []manifest.Copy{{Src: src, Dst: dst}}}
	}
	clean := func(archive, dir string) *manifest.Recipe {
		return &manifest.Recipe{Extract: []manifest.Extract{
			{Archive: archive, Dest: "_shared/out", Clean: dir}}}
	}
	for name, tt := range map[string]struct {
		recipe *manifest.Recipe
		want   string
		// files of the case before the build and those that a passing build adds
		files, added map[string]string
	}{
		"link above src": {recipe: replace("_shared/current/etc", "_shared/v1/etc"),
			want: "would remove files of sources/x/_shared/current/etc"},
		"link above dst": {recipe: replace("_shared/v1/etc", "_shared/current/etc"),
			want: "would remove files of sources/x/_shared/v1/etc"},
		"link chain above src": {recipe: replace("_shared/up/now/f", "_shared/u/now"),
			want: "would remove files of sources/x/_shared/up/now/f"},
		"link in a link target": {recipe: replace("_shared/via/f", "_shared/u"),
			want: "would remove files of sources/x/_shared/via/f"},
		"cycle of links": {recipe: replace("_shared/dl", "_shared/loop/new"),
			want: "too many"},
		"into itself": {recipe: merge("_shared/v1", "_shared/current/new"),
			want: "sources/x/_shared/current/new is inside sources/x/_shared/v1"},
		"clean around": {recipe: clean("_shared/dl/a.tar", "_shared/dl"),
			want: "would remove sources/x/_shared/dl/a.tar"},
		"clean of archive": {recipe: clean("_shared/dl/a.tar", "_shared/dl/a.tar"),
			want: "would remove sources/x/_shared/dl/a.tar"},
		"clean behind link": {recipe: clean("_shared/dl-link/a.tar", "_shared/dl"),
			want: "would remove sources/x/_shared/dl-link/a.tar"},
		"clean of link target": {recipe: clean("_shared/a.link", "_shared/dl"),
			want: "would remove sources/x/_shared/a.link"},
		"clean of link chain": {recipe: clean("_shared/up/now/a", "_shared/u/now"),
			want: "would remove sources/x/_shared/up/now/a"},
		"directory link into src": {recipe: merge("_shared/src", "_shared/out"),
			want: "sources/x/_shared/out/d would write into sources/x/_shared/src",
			files: map[string]string{"src/d/f": "d", "src/f": "f",
				"out/d": "-> ../src"}},
		"file link into src": {recipe: merge("_shared/src", "_shared/out"),
			want: "sources/x/_shared/out/f would write into sources/x/_shared/src",
			files: map[string]string{"src/f": "new", "src/g": "g",
				"out/f": "-> ../src/g"}},
		"links out of src": {recipe: merge("_shared/src", "_shared/out"),
			files: map[string]string{"src/d/f": "d", "src/f": "f", "src/l": "-> f",
				"out/d": "-> ../dl", "out/l": "-> ../src/f"},
			added: map[string]string{"dl/f": "d", "out/f": "f", "out/l": "-> f"}},
		"apart": {recipe: replace("_shared/dl", "_shared/other/dir/new"),
			added: map[string]string{"v1/new/a.tar": "tar"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			shared := filepath.Join(root, "sources/x/_shared")
			want := maps.Clone(files)
			maps.Copy(want, tt.files)
			write(t, shared, want)
			tt.recipe.Name = "x"
			err := New(root, tt.recipe).Fill(t.Context())
			if tt.want == "" {
				maps.Copy(want, tt.added)
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
			same(t, shared, want)
		})
	}
}

// A symlink of an upstream tree does not lead a write out of _shared.
func TestContext_outside(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"sources/x/keep/f":         "kept",
		"sources/x/files/f":        "changed",
		"sources/x/_shared/up/out": "-> ../../keep",
		"sources/x/_shared/up/f":   "-> ../../keep/f",
	})
	for name, r := range map[string]*manifest.Recipe{
		"directory": {Copy: []manifest.Copy{
			{Src: "files", Dst: "_shared/up/out"}}},
		"file": {Copy: []manifest.Copy{
			{Src: "files/f", Dst: "_shared/up/f"}}},
		"written": {Files: []manifest.File{
			{Path: "_shared/up/out/f", Content: "changed"}}},
		"extracted": {Extract: []manifest.Extract{
			{Archive: "files/f", Dest: "_shared/up/out/new"}}},
	} {
		t.Run(name, func(t *testing.T) {
			r.Name = "x"
			if err := New(root, r).Fill(t.Context()); err == nil {
				t.Fatal("wrote through the symlink")
			}
			same(t, filepath.Join(root, "sources/x/keep"),
				map[string]string{"f": "kept"})
		})
	}
}
