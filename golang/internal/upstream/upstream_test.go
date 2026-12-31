package upstream

// cspell:ignore commondir dmisu esac gantry gitdir
// cspell:ignore NOSYSTEM reflog reflogs toplevel unborn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/megalomania428/container-images/golang/internal/manifest"
	ci "github.com/megalomania428/go-lib-ci"
)

// fixture is an origin with the tags v1 and v2 on consecutive commits of master and a
// project that ignores sources/*/_shared, with an uncommitted change and an untracked
// file. The current directory is the project.
type fixture struct {
	t                   *testing.T
	temp, origin, url   string
	root, up            string
	tag1, tag2, project string
	checkout            manifest.Checkout
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	// A git hook sets variables like GIT_INDEX_FILE, which lead git out of the fixture.
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "GIT_") {
			// Setenv restores the value after the test.
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	backoff := retryBackoff
	t.Cleanup(func() { retryBackoff = backoff })
	retryBackoff.MaxRetries = 3
	retryBackoff.BackoffInitial, retryBackoff.BackoffCap = time.Millisecond, time.Millisecond
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"HOME": temp, "LC_ALL": "C", "GIT_CONFIG_GLOBAL": os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CEILING_DIRECTORIES": temp,
		"GIT_AUTHOR_NAME": "test", "GIT_AUTHOR_EMAIL": "test@example.invalid",
		"GIT_COMMITTER_NAME": "test", "GIT_COMMITTER_EMAIL": "test@example.invalid",
		"GIT_CONFIG_COUNT": "2", "GIT_CONFIG_KEY_0": "init.defaultBranch",
		"GIT_CONFIG_VALUE_0": "master", "GIT_CONFIG_KEY_1": "protocol.file.allow",
		"GIT_CONFIG_VALUE_1": "always",
	} {
		t.Setenv(name, value)
	}
	f := &fixture{t: t, temp: temp, origin: filepath.Join(temp, "origin"),
		root: filepath.Join(temp, "project")}
	f.url = "file://" + f.origin
	f.up = filepath.Join(f.root, "sources", "app", "_shared", "upstream")
	f.checkout = manifest.Checkout{URL: f.url, Ref: "v1", Dir: "_shared/upstream"}
	f.git(temp, "init", "-q", f.origin)
	f.tag1, f.tag2 = f.commit("v1"), f.commit("v2")
	f.git(temp, "init", "-q", f.root)
	f.write(filepath.Join(f.root, ".gitignore"), "/sources/*/_shared\n")
	f.write(filepath.Join(f.root, "tracked"), "committed")
	f.git(f.root, "add", "-A")
	f.git(f.root, "commit", "-qm", "init")
	f.project = f.git(f.root, "rev-parse", "HEAD")
	f.write(filepath.Join(f.root, "tracked"), "uncommitted")
	f.write(filepath.Join(f.root, "untracked"), "untracked")
	t.Chdir(f.root)
	return f
}

// commit adds a commit with the tag to the origin.
func (f *fixture) commit(tag string) string {
	f.t.Helper()
	f.write(filepath.Join(f.origin, "file"), tag)
	f.git(f.origin, "add", "-A")
	f.git(f.origin, "commit", "-qm", tag)
	f.git(f.origin, "tag", tag)
	return f.git(f.origin, "rev-parse", "HEAD")
}

// module makes a repository to add as a submodule.
func (f *fixture) module() string {
	f.t.Helper()
	module := filepath.Join(f.temp, "module")
	f.git(f.temp, "init", "-q", module)
	f.write(filepath.Join(module, "file"), "module")
	f.git(module, "add", "-A")
	f.git(module, "commit", "-qm", "module")
	return module
}

func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()
	out, err := ci.CommandOutput(f.t.Context(), ci.WithCommand("git", args...),
		ci.WithCommandDir(dir))
	if err != nil {
		f.t.Fatalf("git %q: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func (f *fixture) write(file, content string) {
	f.t.Helper()
	f.must(os.MkdirAll(filepath.Dir(file), 0o755))
	f.must(os.WriteFile(file, []byte(content), 0o644))
}

func (f *fixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(file string) string {
	f.t.Helper()
	data, err := os.ReadFile(file)
	f.must(err)
	return string(data)
}

func (f *fixture) link(target, name string) {
	f.t.Helper()
	f.must(os.MkdirAll(filepath.Dir(name), 0o755))
	f.must(os.Symlink(target, name))
}

// clone makes the clone of an earlier run at v1 with a marker that a new clone loses.
func (f *fixture) clone(args ...string) {
	f.t.Helper()
	f.git(f.temp, append(append([]string{"clone", "-q"}, args...), f.url, f.up)...)
	f.git(f.up, "checkout", "-q", "v1")
	f.mark()
}

func (f *fixture) mark() {
	f.t.Helper()
	f.git(f.up, "config", "test.marker", "reused")
}

func (f *fixture) run() error {
	return Checkout(f.t.Context(), f.root,
		&manifest.Recipe{Name: "app", Upstream: []manifest.Checkout{f.checkout}})
}

// check expects a clean clone at the commit, reused or cloned again, and the project
// left alone.
func (f *fixture) check(commit string, reused bool) {
	f.t.Helper()
	f.must(f.run())
	if head := f.git(f.up, "rev-parse", "HEAD"); head != commit {
		f.t.Errorf("HEAD is %s, want %s", head, commit)
	}
	physical, err := filepath.EvalSymlinks(f.up)
	f.must(err)
	if top := f.git(f.up, "rev-parse", "--show-toplevel"); top != physical {
		f.t.Errorf("the top level is %s", top)
	}
	if status := f.git(f.up, "status", "--porcelain", "--ignored"); status != "" {
		f.t.Errorf("the clone is dirty: %s", status)
	}
	marker := f.git(f.up, "config", "--default", "", "--get", "test.marker")
	if (marker != "") != reused {
		f.t.Errorf("reused is %v, want %v", marker != "", reused)
	}
	f.checkProject()
}

func (f *fixture) checkProject() {
	f.t.Helper()
	if f.read(filepath.Join(f.root, "tracked")) != "uncommitted" ||
		f.read(filepath.Join(f.root, "untracked")) != "untracked" {
		f.t.Error("the project files changed")
	}
}

// checkShallow expects the wanted number of commits in all refs and reflogs, the tag as
// the only ref and no object of the commit gone.
func (f *fixture) checkShallow(commits, tag, gone string) {
	f.t.Helper()
	if f.git(f.up, "rev-parse", "--is-shallow-repository") != "true" {
		f.t.Error("the clone is not shallow")
	}
	if n := f.git(f.up, "rev-list", "--count", "--all", "--reflog"); n != commits {
		f.t.Errorf("%s commits, want %s", n, commits)
	}
	refs := f.git(f.up, "for-each-ref", "--format=%(refname)")
	if refs != "refs/tags/"+tag {
		f.t.Errorf("refs %q, want the tag %s alone", refs, tag)
	}
	if gone == "" {
		return
	}
	if err := ci.RunCommand(f.t.Context(), ci.WithCommand("git", "cat-file", "-e", gone),
		ci.WithCommandDir(f.up)); err == nil {
		f.t.Errorf("%s is still in the clone", gone)
	}
}

func (f *fixture) refused(part string) {
	f.t.Helper()
	if err := f.run(); err == nil || !strings.Contains(err.Error(), part) {
		f.t.Errorf("got %v, want %q", err, part)
	}
	f.checkProject()
}

func TestCheckout_again(t *testing.T) {
	head := func(content string) func(f *fixture) {
		return func(f *fixture) {
			f.clone()
			if strings.HasPrefix(content, "v1") {
				content = f.git(f.up, "rev-parse", content)
			}
			f.write(filepath.Join(f.up, ".git", "HEAD"), content+"\n")
		}
	}
	lock := func(name string, dangling bool, args ...string) func(f *fixture) {
		return func(f *fixture) {
			for i, arg := range args {
				args[i] = strings.ReplaceAll(arg, "TEMP", f.temp)
			}
			f.clone(args...)
			name := filepath.Join(f.git(f.up, "rev-parse", "--absolute-git-dir"), name)
			if dangling {
				f.link("missing", name)
				return
			}
			f.write(name, "")
		}
	}
	separate := "--separate-git-dir=TEMP/gitdir"
	tests := []struct {
		name    string
		prepare func(f *fixture)
	}{
		{"missing directory", func(*fixture) {}},
		{"empty directory", func(f *fixture) { f.must(os.MkdirAll(f.up, 0o755)) }},
		{"no .git", func(f *fixture) { f.write(filepath.Join(f.up, "partial"), "") }},
		{"incomplete .git", func(f *fixture) {
			f.write(filepath.Join(f.up, "partial"), "")
			f.must(os.MkdirAll(filepath.Join(f.up, ".git", "objects"), 0o755))
		}},
		{"HEAD on a missing branch", head("ref: refs/heads/.invalid")},
		{"HEAD at a blob", head("v1:file")},
		{"HEAD at a tree", head("v1^{tree}")},
		{"HEAD at a missing object", head(strings.Repeat("1", 40))},
		{"index.lock", lock("index.lock", false)},
		{"index.lock and a .git file", lock("index.lock", false, separate)},
		{"dangling index.lock", lock("index.lock", true)},
		{"dangling index.lock and a .git file", lock("index.lock", true, separate)},
		{"HEAD.lock", lock("HEAD.lock", false)},
		{"dangling HEAD.lock", lock("HEAD.lock", true)},
		{"ref lock", lock("refs/remotes/origin/master.lock", false)},
		{"dangling ref lock", lock("refs/remotes/origin/master.lock", true)},
		{"dangling branch lock", lock("refs/heads/master.lock", true)},
		{"linked worktree with a lock in the common directory", func(f *fixture) {
			main := filepath.Join(f.temp, "main")
			f.git(f.temp, "clone", "-q", f.url, main)
			f.git(main, "worktree", "add", "-q", "--detach", f.up, "v1")
			f.mark()
			f.write(filepath.Join(main, ".git/refs/remotes/origin/master.lock"), "")
		}},
		{"linked worktree", func(f *fixture) {
			main := filepath.Join(f.temp, "main")
			f.git(f.temp, "clone", "-q", f.url, main)
			f.git(main, "worktree", "add", "-q", "--detach", f.up, "v1")
			f.mark()
		}},
		{"another origin", func(f *fixture) {
			f.clone()
			f.git(f.up, "remote", "set-url", "origin", "git@example.invalid:up.git")
		}},
		{"shallow clone without a depth", func(f *fixture) {
			f.clone("--depth=1", "--branch=v1")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			tt.prepare(f)
			f.check(f.tag1, false)
			if f.git(f.up, "rev-parse", "--is-shallow-repository") != "false" ||
				f.git(f.up, "tag") != "v1\nv2" {
				t.Error("the clone is not full")
			}
		})
	}
}

func TestCheckout_reuse(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"own clone", nil},
		{"own clone with a .git file", []string{"--separate-git-dir"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.args != nil {
				tt.args = append(tt.args, filepath.Join(f.temp, "gitdir"))
			}
			f.clone(tt.args...)
			f.write(filepath.Join(f.up, "file"), "local")
			f.write(filepath.Join(f.up, "junk"), "")
			f.write(filepath.Join(f.up, "ignored"), "")
			f.git(f.up, "config", "core.excludesFile", filepath.Join(f.temp, "ignore"))
			f.write(filepath.Join(f.temp, "ignore"), "ignored\n")
			f.git(f.up, "init", "-q", "nested")
			f.write(filepath.Join(f.up, "nested", "file"), "")
			f.checkout.Ref = "v2"
			f.check(f.tag2, true)
			f.checkout.Ref = f.tag1[:7]
			f.check(f.tag1, true)
		})
	}
}

func TestCheckout_symlink(t *testing.T) {
	f := newFixture(t)
	target := filepath.Join(f.temp, "target")
	f.write(filepath.Join(target, "partial"), "kept")
	f.link(target, f.up)
	f.check(f.tag1, false)
	if f.read(filepath.Join(target, "partial")) != "kept" {
		t.Error("the target of the symlink changed")
	}
}

func TestCheckout_holder(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(f *fixture)
	}{
		{"project root", func(f *fixture) { f.link(f.root, f.up) }},
		{"unborn project root", func(f *fixture) {
			f.link(f.root, f.up)
			f.write(filepath.Join(f.root, ".git", "HEAD"), "ref: refs/heads/.invalid\n")
		}},
		{"directory above the project root", func(f *fixture) { f.link(f.temp, f.up) }},
		{"project root from the outside", func(f *fixture) {
			f.link(f.root, f.up)
			f.t.Chdir(f.temp)
		}},
		{"directory of gantry", func(f *fixture) {
			program, err := os.Executable()
			f.must(err)
			f.link(filepath.Dir(program), f.up)
		}},
		{"current directory reached through a symlink", func(f *fixture) {
			other := filepath.Join(f.temp, "other")
			f.must(os.MkdirAll(filepath.Join(f.temp, "outside"), 0o755))
			f.link(filepath.Join(f.temp, "outside"), filepath.Join(other, "link"))
			f.link(other, f.up)
			f.t.Chdir(filepath.Join(other, "link"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			tt.prepare(f)
			f.refused("refusing")
			if _, err := os.Lstat(f.up); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestCheckout_environment(t *testing.T) {
	for _, name := range foreignEnv {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.clone()
			f.write(filepath.Join(f.up, "file"), "local")
			t.Setenv(name, filepath.Join(f.root, ".git"))
			f.refused(name + " is set")
			if f.read(filepath.Join(f.up, "file")) != "local" {
				t.Error("the clone changed")
			}
		})
	}
}

func TestCheckout_depth(t *testing.T) {
	shallow := func(depth, tag string) func(f *fixture) {
		return func(f *fixture) {
			f.git(f.temp, "clone", "-q", "--depth", depth, "--branch", tag, f.url, f.up)
			f.mark()
			f.write(filepath.Join(f.up, "file"), "local")
			f.write(filepath.Join(f.up, "junk"), "")
		}
	}
	// A project worktree must survive the new clone.
	inProject := func(prepare func(f *fixture)) func(f *fixture) {
		return func(f *fixture) {
			f.git(f.root, "worktree", "add", "-q", "--detach", filepath.Join(f.temp, "tree"))
			prepare(f)
		}
	}
	tests := []struct {
		name    string
		prepare func(f *fixture)
		ref     string
		reused  bool
		// project tells that prepare adds a worktree of the project.
		project bool
	}{
		{"new clone below the origin HEAD", func(*fixture) {}, "v1", false, false},
		{"same tag", shallow("1", "v1"), "v1", true, false},
		{"another tag", shallow("1", "v1"), "v2", true, false},
		{"deeper clone", shallow("2", "v2"), "v2", true, false},
		{"full clone", func(f *fixture) { f.clone() }, "v1", false, false},
		{"no .git beside a project worktree", inProject(func(f *fixture) {
			f.write(filepath.Join(f.up, "partial"), "")
		}), "v1", false, true},
		{"incomplete .git beside a project worktree", inProject(func(f *fixture) {
			f.must(os.MkdirAll(filepath.Join(f.up, ".git", "objects"), 0o755))
		}), "v1", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			tt.prepare(f)
			f.checkout.Ref, f.checkout.Depth = tt.ref, 1
			want, gone := f.tag1, f.tag2
			if tt.ref == "v2" {
				want, gone = f.tag2, f.tag1
			}
			f.check(want, tt.reused)
			f.checkShallow("1", tt.ref, gone)
			if tt.project &&
				f.git(filepath.Join(f.temp, "tree"), "rev-parse", "HEAD") != f.project {
				t.Error("the project worktree changed")
			}
		})
	}
	t.Run("linked worktree of a shallow clone", func(t *testing.T) {
		f := newFixture(t)
		main := filepath.Join(f.temp, "main")
		f.git(f.temp, "clone", "-q", "--depth=1", "--branch=v1", f.url, main)
		f.git(main, "checkout", "-q", "-b", "keep")
		f.git(main, "worktree", "add", "-q", "--detach", f.up)
		f.mark()
		refs := f.git(main, "for-each-ref")
		f.checkout.Ref, f.checkout.Depth = "v2", 1
		f.check(f.tag2, false)
		f.checkShallow("1", "v2", f.tag1)
		if f.git(main, "for-each-ref") != refs ||
			f.git(main, "symbolic-ref", "HEAD") != "refs/heads/keep" ||
			f.git(main, "rev-parse", "HEAD^{commit}") != f.tag1 {
			t.Error("the repository of the worktree changed")
		}
	})
	t.Run("tag of an earlier commit within the depth", func(t *testing.T) {
		f := newFixture(t)
		want := f.commit("v3")
		f.checkout.Ref, f.checkout.Depth = "v3", 2
		f.check(want, false)
		f.checkShallow("2", "v3", f.tag1)
		f.mark()
		f.check(want, true)
		f.checkShallow("2", "v3", f.tag1)
	})
	t.Run("branch", func(t *testing.T) {
		f := newFixture(t)
		f.checkout.Ref, f.checkout.Depth = "master", 1
		f.refused("master must be a tag")
		f.checkout.Ref = f.tag1
		f.refused(f.tag1 + " must be a tag")
	})
}

func TestCheckout_worktrees(t *testing.T) {
	records := func(f *fixture) string { return filepath.Join(f.up, ".git", "worktrees") }
	sibling := func(f *fixture, args ...string) {
		f.clone(args...)
		f.git(f.up, "worktree", "add", "-q", "--detach", filepath.Join(f.temp, "other"))
	}
	shallow := []string{"--depth=1", "--branch=v1"}
	tests := []struct {
		name    string
		prepare func(f *fixture)
		ref     string
		// working tells that the other worktree must still work.
		working bool
	}{
		{"shallow clone, same tag", func(f *fixture) { sibling(f, shallow...) }, "v1", true},
		{"shallow clone, another tag", func(f *fixture) { sibling(f, shallow...) }, "v2",
			true},
		{"full clone, same tag", func(f *fixture) { sibling(f) }, "v1", true},
		{"full clone, another tag", func(f *fixture) { sibling(f) }, "v2", true},
		{"HEAD on a missing branch", func(f *fixture) {
			sibling(f, shallow...)
			f.write(filepath.Join(f.up, ".git", "HEAD"), "ref: refs/heads/missing\n")
		}, "v1", true},
		{"file", func(f *fixture) {
			f.clone(shallow...)
			f.write(records(f), "")
		}, "v1", false},
		{"stale record", func(f *fixture) {
			sibling(f, shallow...)
			f.must(os.RemoveAll(filepath.Join(f.temp, "other")))
		}, "v1", false},
		{"symlink to the records", func(f *fixture) {
			sibling(f, shallow...)
			moved := filepath.Join(f.temp, "records")
			f.must(os.Rename(records(f), moved))
			f.write(filepath.Join(moved, "other", "commondir"),
				filepath.Join(f.up, ".git")+"\n")
			f.link(moved, records(f))
		}, "v1", true},
		{"symlink to the clone", func(f *fixture) {
			sibling(f, shallow...)
			main := filepath.Join(f.temp, "main")
			f.must(os.Rename(f.up, main))
			f.git(main, "worktree", "repair", filepath.Join(f.temp, "other"))
			f.link(main, f.up)
		}, "v1", true},
		{"hidden record", func(f *fixture) {
			sibling(f, shallow...)
			f.must(os.Rename(filepath.Join(records(f), "other"),
				filepath.Join(records(f), ".hidden")))
		}, "v1", false},
		{"empty hidden record", func(f *fixture) {
			f.clone(shallow...)
			f.must(os.MkdirAll(filepath.Join(records(f), ".empty"), 0o755))
		}, "v1", false},
		{"unreadable records", func(f *fixture) {
			if os.Geteuid() == 0 {
				f.t.Skip("root reads everything")
			}
			sibling(f, shallow...)
			f.must(os.Chmod(records(f), 0))
			f.t.Cleanup(func() { _ = os.Chmod(records(f), 0o755) })
		}, "v1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			tt.prepare(f)
			f.write(filepath.Join(f.up, "file"), "local")
			head := f.read(filepath.Join(f.up, ".git", "HEAD"))
			f.checkout.Ref, f.checkout.Depth = tt.ref, 1
			f.refused("other worktrees")
			if f.read(filepath.Join(f.up, "file")) != "local" ||
				f.read(filepath.Join(f.up, ".git", "HEAD")) != head {
				t.Error("the clone changed")
			}
			if !tt.working {
				return
			}
			f.must(os.Chmod(records(f), 0o755))
			other := filepath.Join(f.temp, "other")
			if f.git(other, "rev-parse", "HEAD") != f.tag1 {
				t.Error("the other worktree changed")
			}
			f.git(other, "status")
		})
	}
	separate := "--separate-git-dir=gitdir"
	for _, tt := range []struct {
		name  string
		depth int
		args  []string
		url   string
	}{
		{"separate git directory", 0, []string{separate}, ""},
		{"separate git directory of a shallow clone", 1, append(shallow, separate), ""},
		{"no depth", 0, nil, ""},
		{"no depth and another origin", 0, nil, "git@example.invalid:up.git"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.clone(tt.args...)
			other := filepath.Join(f.temp, "other")
			f.git(f.up, "worktree", "add", "-q", "-b", "keep", other)
			if tt.url != "" {
				f.git(f.up, "remote", "set-url", "origin", tt.url)
			}
			f.checkout.Depth = tt.depth
			f.refused("other worktrees")
			if f.git(other, "rev-parse", "HEAD") != f.tag1 {
				t.Error("the other worktree changed")
			}
		})
	}
	t.Run("missing separate git directory", func(t *testing.T) {
		f := newFixture(t)
		f.clone(separate)
		f.write(filepath.Join(f.up, "file"), "local")
		f.must(os.Rename(filepath.Join(f.temp, "gitdir"), filepath.Join(f.temp, "moved")))
		f.refused("no readable git directory")
		if f.read(filepath.Join(f.up, "file")) != "local" {
			t.Error("the clone changed")
		}
	})
	t.Run("git directory that cannot be examined", func(t *testing.T) {
		f := newFixture(t)
		f.clone()
		f.write(filepath.Join(f.up, "file"), "local")
		git := filepath.Join(f.up, ".git")
		f.must(os.Rename(git, filepath.Join(f.temp, "moved")))
		f.link(".git", git)
		f.refused("too many levels of symbolic links")
		if f.read(filepath.Join(f.up, "file")) != "local" {
			t.Error("the clone changed")
		}
	})
}

func TestCheckout_moved(t *testing.T) {
	for _, depth := range []int{0, 1} {
		f := newFixture(t)
		f.checkout.Depth = depth
		f.check(f.tag1, false)
		f.mark()
		f.git(f.origin, "tag", "-f", "v1", "v2")
		f.check(f.tag2, true)
		f.checkout.Commit = f.tag1
		f.refused("v1 is \"" + f.tag2 + "\", expected " + f.tag1)
	}
	t.Run("tag removed beside a branch of its name", func(t *testing.T) {
		f := newFixture(t)
		f.git(f.origin, "branch", "release", "v2")
		f.git(f.origin, "tag", "release", "v1")
		f.checkout.Ref = "release"
		f.check(f.tag1, false)
		f.mark()
		f.git(f.origin, "tag", "-d", "release")
		f.check(f.tag2, true)
	})
	t.Run("commit of a removed branch", func(t *testing.T) {
		f := newFixture(t)
		f.git(f.origin, "checkout", "-q", "-b", "side")
		want := f.commit("v3")
		f.git(f.origin, "tag", "-d", "v3")
		f.git(f.origin, "checkout", "-q", "master")
		f.checkout.Ref = want[:12]
		f.check(want, false)
		f.mark()
		f.check(want, true)
		f.git(f.origin, "branch", "-q", "-D", "side")
		f.refused("is not a tag, a branch or a commit")
	})
	t.Run("local branch named like a commit", func(t *testing.T) {
		f := newFixture(t)
		f.clone()
		f.checkout.Ref = f.tag1[:12]
		f.git(f.up, "branch", f.checkout.Ref, "v2")
		f.check(f.tag1, true)
	})
	t.Run("removed branch named like another commit", func(t *testing.T) {
		f := newFixture(t)
		f.checkout.Ref = f.tag1[:12]
		f.git(f.origin, "branch", f.checkout.Ref, "v2")
		f.check(f.tag2, false)
		f.mark()
		f.git(f.origin, "branch", "-q", "-D", f.checkout.Ref)
		f.check(f.tag1, true)
	})
	t.Run("removed branch named like a commit", func(t *testing.T) {
		f := newFixture(t)
		f.git(f.origin, "branch", "20242024", "v1")
		f.checkout.Ref = "20242024"
		f.check(f.tag1, false)
		f.git(f.origin, "branch", "-q", "-D", "20242024")
		f.refused("is not a tag, a branch or a commit")
	})
	t.Run("branch", func(t *testing.T) {
		f := newFixture(t)
		f.checkout.Ref = "master"
		f.check(f.tag2, false)
		f.mark()
		f.check(f.commit("v3"), true)
		f.git(f.origin, "checkout", "-q", "-b", "next")
		f.git(f.origin, "branch", "-q", "-D", "master")
		f.refused("master is not a tag, a branch or a commit")
	})
}

func TestCheckout_trees(t *testing.T) {
	f := newFixture(t)
	module := f.module()
	f.git(f.origin, "submodule", "--quiet", "add", "file://"+module, "lib/used")
	f.git(f.origin, "submodule", "--quiet", "add", "file://"+module, "lib/unused")
	want := f.commit("v3")
	f.checkout.Ref, f.checkout.Submodules = "v3", []string{"lib/used"}
	f.checkout.Dir = "_shared/upstream/one"
	two := manifest.Checkout{URL: f.url, Ref: "v1", Dir: "_shared/upstream/two"}
	profile := manifest.Checkout{URL: f.url, Ref: "master", Dir: "_shared/profile-dmisu"}
	r := &manifest.Recipe{Name: "app", Upstream: []manifest.Checkout{f.checkout, two},
		Profile: &profile}
	one := filepath.Join(f.up, "one")
	used := filepath.Join(one, "lib", "used")
	for range 2 {
		f.must(Checkout(t.Context(), f.root, r))
		if f.git(one, "rev-parse", "HEAD") != want ||
			f.git(filepath.Join(f.up, "two"), "rev-parse", "HEAD") != f.tag1 ||
			f.git(filepath.Join(f.up, "..", "profile-dmisu"), "rev-parse", "HEAD") != want {
			t.Fatal("a clone is at another commit")
		}
		if f.read(filepath.Join(used, "file")) != "module" ||
			f.git(one, "status", "--porcelain") != "" || f.git(used, "clean", "-ndx") != "" {
			t.Fatal("the submodule is dirty")
		}
		if entries, err := os.ReadDir(filepath.Join(one, "lib", "unused")); err != nil ||
			len(entries) != 0 {
			t.Fatal("the unused submodule is not empty", err)
		}
		f.write(filepath.Join(used, "file"), "local")
		f.write(filepath.Join(used, "junk"), "")
		// The second run takes the submodule from the clone.
		f.must(os.RemoveAll(module))
	}
}

func TestCheckout_nested(t *testing.T) {
	other := func(f *fixture) string { return filepath.Join(f.temp, "other") }
	layout := func(f *fixture) {
		f.checkout.Dir = "_shared/upstream/one"
		f.must(f.run())
		f.checkout.Dir = "_shared/upstream"
	}
	module := func(f *fixture, gitDir string) {
		repository := filepath.Join(gitDir, "modules", "mod")
		f.git(f.temp, "clone", "-q", "--bare", f.url, repository)
		f.git(repository, "worktree", "add", "-q", "--detach", other(f), "v1")
	}
	// .git/modules of the clone links to a cache outside of it.
	cached := func(f *fixture, gitDir string) {
		cache := filepath.Join(f.temp, "cache")
		module(f, cache)
		f.link(filepath.Join(cache, "modules"), filepath.Join(gitDir, "modules"))
	}
	earlier := func(f *fixture) {
		layout(f)
		f.git(filepath.Join(f.up, "one"), "worktree", "add", "-q", "--detach", other(f))
	}
	damaged := func(name string) func(f *fixture) {
		return func(f *fixture) {
			earlier(f)
			f.must(os.RemoveAll(filepath.Join(f.up, "one", ".git", name)))
		}
	}
	tests := []struct {
		name    string
		prepare func(f *fixture)
		// lost is what the nested repository misses, so git fails in the other worktree.
		lost string
	}{
		{"clone of an earlier layout", earlier, ""},
		{"nested clone without objects", damaged("objects"), "objects"},
		{"nested clone without HEAD", damaged("HEAD"), "HEAD"},
		{"clone inside a reused clone", func(f *fixture) {
			f.clone()
			f.git(f.up, "clone", "-q", f.url, "nested")
			f.git(filepath.Join(f.up, "nested"), "worktree", "add", "-q", "--detach", other(f),
				"v1")
		}, ""},
		{"submodule repository", func(f *fixture) {
			f.clone()
			module(f, filepath.Join(f.up, ".git"))
		}, ""},
		{"submodule repository of a separate git directory", func(f *fixture) {
			gitDir := filepath.Join(f.temp, "gitdir")
			f.clone("--separate-git-dir", gitDir)
			module(f, gitDir)
		}, ""},
		{"symlinked modules", func(f *fixture) {
			f.clone()
			cached(f, filepath.Join(f.up, ".git"))
		}, ""},
		{"symlinked modules of a separate git directory", func(f *fixture) {
			gitDir := filepath.Join(f.temp, "gitdir")
			f.clone("--separate-git-dir", gitDir)
			cached(f, gitDir)
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			tt.prepare(f)
			f.write(filepath.Join(f.up, "junk"), "")
			index := filepath.Join(f.up, "one", ".git", "worktrees", "other", "index")
			var staged string
			if tt.lost != "" {
				staged = f.read(index)
			}
			f.refused("other worktrees")
			f.read(filepath.Join(f.up, "junk"))
			if tt.lost != "" {
				if f.read(index) != staged || f.read(filepath.Join(other(f), "file")) != "v1" {
					t.Error("the other worktree changed")
				}
				return
			}
			if f.git(other(f), "rev-parse", "HEAD") != f.tag1 {
				t.Error("the other worktree changed")
			}
			f.git(other(f), "status")
		})
	}
	t.Run("unreadable directory", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads everything")
		}
		f := newFixture(t)
		f.clone()
		closed := filepath.Join(f.up, "closed")
		f.must(os.Mkdir(closed, 0))
		t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
		f.write(filepath.Join(f.up, "junk"), "")
		f.refused("permission denied")
		f.read(filepath.Join(f.up, "junk"))
	})
	t.Run("layout without worktrees", func(t *testing.T) {
		f := newFixture(t)
		layout(f)
		f.write(filepath.Join(f.up, "one", "src", "worktrees", "file"), "")
		f.check(f.tag1, false)
	})
	t.Run("source directory named worktrees", func(t *testing.T) {
		f := newFixture(t)
		f.clone()
		f.write(filepath.Join(f.up, "worktrees", "file"), "")
		f.write(filepath.Join(f.up, "worktrees", "dir", "file"), "")
		f.check(f.tag1, true)
	})
	t.Run("second clone of the recipe", func(t *testing.T) {
		f := newFixture(t)
		f.clone()
		f.write(filepath.Join(f.up, "file"), "local")
		second := f.checkout
		second.Dir = "_shared/second"
		dir := filepath.Join(f.up, "..", "second")
		f.git(f.temp, "clone", "-q", f.url, dir)
		f.git(dir, "worktree", "add", "-q", "--detach", other(f))
		err := Checkout(t.Context(), f.root, &manifest.Recipe{Name: "app",
			Upstream: []manifest.Checkout{f.checkout, second}})
		if err == nil || !strings.Contains(err.Error(), "other worktrees") {
			t.Fatalf("got %v", err)
		}
		if f.read(filepath.Join(f.up, "file")) != "local" {
			t.Error("the first clone changed")
		}
	})
}

func TestCheckout_renamed(t *testing.T) {
	for _, names := range [][2]string{{"release/1", "release"}, {"release", "release/1"}} {
		for depth, kind := range []string{"branch", "tag"} {
			t.Run(kind+" "+names[0]+" to "+names[1], func(t *testing.T) {
				f := newFixture(t)
				f.git(f.origin, kind, names[0], "v1")
				f.checkout.Ref, f.checkout.Depth = names[0], depth
				f.check(f.tag1, false)
				f.mark()
				remove := "-d"
				if kind == "branch" {
					remove = "-D"
				}
				f.git(f.origin, kind, remove, names[0])
				f.git(f.origin, kind, names[1], "v2")
				f.checkout.Ref = names[1]
				f.check(f.tag2, true)
				if depth > 0 {
					f.checkShallow("1", names[1], f.tag1)
				}
			})
		}
	}
	t.Run("failed fetch", func(t *testing.T) {
		f := newFixture(t)
		f.clone()
		moved := f.origin + "-moved"
		f.must(os.Rename(f.origin, moved))
		f.refused("git ls-remote: ")
		f.must(os.Rename(moved, f.origin))
		f.check(f.tag1, true)
	})
}

func TestCheckout_branchOfTag(t *testing.T) {
	f := newFixture(t)
	f.git(f.origin, "branch", "v2", "v1")
	// git ignores --depth when it clones a path.
	f.checkout.URL, f.checkout.Ref, f.checkout.Depth = f.origin, "v2", 1
	f.check(f.tag2, false)
	f.checkShallow("1", "v2", f.tag1)
	f.mark()
	f.check(f.tag2, true)
	f.checkShallow("1", "v2", f.tag1)
}

func TestCheckout_gitFailure(t *testing.T) {
	tests := []struct {
		name   string
		fail   string
		ref    string
		depth  int
		cloned bool
	}{
		{"refs of a new shallow clone", "for-each-ref", "v1", 1, false},
		{"refs of a reused clone", "for-each-ref", "v1", 0, true},
		{"commits", "rev-list --tags", "", 0, false},
		{"HEAD at the end", "rev-parse HEAD^{commit}", "v1", 0, false},
		{"tag beside a branch", "rev-parse -q --verify refs/tags/", "release", 0, false},
		{"tag of a shallow clone", "rev-parse -q --verify refs/tags/", "release", 1,
			false},
		{"branch", "rev-parse -q --verify refs/remotes/", "master", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			// The tag and the branch release are at different commits.
			f.git(f.origin, "tag", "release", "v1")
			f.git(f.origin, "branch", "release", "v2")
			if tt.cloned {
				f.clone()
			}
			if tt.ref == "" {
				tt.ref = f.tag1[:12]
			}
			f.checkout.Ref, f.checkout.Depth = tt.ref, tt.depth
			git, err := exec.LookPath("git")
			f.must(err)
			fake := filepath.Join(f.temp, "bin", "git")
			f.write(fake, "#!/bin/sh\ncase \"$*\" in '"+tt.fail+"'*) exit 128 ;; esac\n"+
				"exec '"+git+"' \"$@\"\n")
			f.must(os.Chmod(fake, 0o755))
			t.Setenv("PATH", filepath.Dir(fake)+string(os.PathListSeparator)+os.Getenv("PATH"))
			command, _, _ := strings.Cut(tt.fail, " ")
			f.refused("git " + command + ": ")
		})
	}
}

func TestCheckout_movedSubmodule(t *testing.T) {
	f := newFixture(t)
	module := f.module()
	// The name of the submodule differs from its path.
	f.git(f.origin, "submodule", "--quiet", "add", "--name", "other", "file://"+module,
		"lib/used")
	f.checkout.Ref, f.checkout.Submodules = "v3", []string{"lib/used"}
	used := filepath.Join(f.up, "lib", "used")
	f.commit("v3")
	f.must(f.run())
	fork := filepath.Join(f.temp, "fork")
	f.git(f.temp, "clone", "-q", module, fork)
	f.write(filepath.Join(fork, "file"), "fork")
	f.git(fork, "commit", "-qam", "fork")
	f.git(f.origin, "submodule", "--quiet", "set-url", "lib/used", "../fork")
	f.git(filepath.Join(f.origin, "lib", "used"), "fetch", "-q", fork, "HEAD")
	f.git(filepath.Join(f.origin, "lib", "used"), "checkout", "-q", "FETCH_HEAD")
	f.commit("v4")
	f.checkout.Ref = "v4"
	f.mark()
	for range 2 {
		f.must(f.run())
		if f.read(filepath.Join(used, "file")) != "fork" {
			t.Fatal("the submodule is at another commit")
		}
		// The second run takes the submodule from the clone, as the url is the same.
		f.must(os.RemoveAll(fork))
	}
}

func TestCheckout_stdout(t *testing.T) {
	f := newFixture(t)
	f.git(f.origin, "submodule", "--quiet", "add", "file://"+f.module(), "lib/used")
	f.commit("v3")
	f.checkout.Ref, f.checkout.Submodules = "v3", []string{"lib/used"}
	shallow := manifest.Checkout{URL: f.url, Ref: "v2", Dir: "_shared/shallow", Depth: 1}
	f.write(filepath.Join(f.root, "sources", "app", "patches", "001.patch"),
		"--- a/file\n+++ b/file\n@@ -1 +1 @@\n-v3\n\\ No newline at end of file\n"+
			"+patched\n\\ No newline at end of file\n")
	r := &manifest.Recipe{Name: "app", Upstream: []manifest.Checkout{f.checkout, shallow},
		Patches: &manifest.Patches{Dir: "patches", Target: "_shared/upstream"}}
	out, err := os.Create(filepath.Join(f.temp, "stdout"))
	f.must(err)
	stdout := os.Stdout
	t.Cleanup(func() { os.Stdout = stdout })
	os.Stdout = out
	for range 2 {
		f.must(Checkout(t.Context(), f.root, r))
		f.must(Patch(t.Context(), f.root, r))
	}
	os.Stdout = stdout
	f.must(out.Close())
	if got := f.read(out.Name()); got != "" {
		t.Errorf("stdout: %q", got)
	}
}
