package upstream

// cspell:ignore cacheinfo esac

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/megalomania428/container-images/golang/internal/manifest"
)

// failGit is fakeGit that fails, with leftovers in the directory of a clone.
func (f *fixture) failGit(command string, failures int) func() int {
	f.t.Helper()
	return f.fakeGit(command, failures, `if [ "$1" = clone ]; then
			for dir; do :; done
			mkdir -p "$dir"
			echo partial >"$dir/partial"
		fi
		exit 128`)
}

// hangGit is fakeGit that does not answer. exec leaves no process behind the kill.
func (f *fixture) hangGit(command string, hangs int) func() int {
	f.t.Helper()
	return f.fakeGit(command, hangs, "exec sleep 30")
}

// fakeGit puts a git first in PATH that runs the script instead of the first runs of the
// command. It returns the count of all runs.
func (f *fixture) fakeGit(command string, first int, script string) func() int {
	f.t.Helper()
	git, err := exec.LookPath("git")
	f.must(err)
	log := filepath.Join(f.temp, "runs")
	f.write(log, "")
	fake := filepath.Join(f.temp, "bin", "git")
	f.write(fake, fmt.Sprintf(`#!/bin/sh
case "$*" in '%[1]s '*)
	echo run >>'%[2]s'
	if [ "$(wc -l <'%[2]s')" -le %[3]d ]; then
		%[5]s
	fi
	;;
esac
exec '%[4]s' "$@"
`, command, log, first, git, script))
	f.must(os.Chmod(fake, 0o755))
	f.t.Setenv("PATH", filepath.Dir(fake)+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() int { return strings.Count(f.read(log), "\n") }
}

func TestCheckout_retry(t *testing.T) {
	tests := []struct {
		name      string
		command   string
		depth     int
		cloned    bool
		submodule bool
	}{
		{name: "clone", command: "clone"},
		{name: "shallow clone", command: "clone", depth: 1},
		{name: "fetch", command: "fetch", cloned: true},
		{name: "fetch of a tag", command: "fetch", depth: 1},
		{name: "check of a tag", command: "ls-remote --exit-code --tags", depth: 1},
		{name: "submodule", command: "submodule update", submodule: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			want := f.tag1
			if tt.submodule {
				f.git(f.origin, "submodule", "--quiet", "add", "file://"+f.module(), "lib/used")
				want = f.commit("v3")
				f.checkout.Ref, f.checkout.Submodules = "v3", []string{"lib/used"}
			}
			if tt.cloned {
				f.clone()
			}
			f.checkout.Depth = tt.depth
			runs := f.failGit(tt.command, 2)
			f.check(want, tt.cloned)
			if n := runs(); n != 3 {
				t.Errorf("%d runs, want 3", n)
			}
		})
	}
}

func TestCheckout_noRetry(t *testing.T) {
	t.Run("tag of a new clone", func(t *testing.T) {
		f := newFixture(t)
		f.checkout.Ref, f.checkout.Depth = "missing", 1
		runs := f.failGit("ls-remote", 0)
		f.refused("missing must be a tag for a shallow clone: no branch or tag")
		if n := runs(); n != 1 {
			t.Errorf("%d runs, want 1", n)
		}
	})
	t.Run("tag of a reused clone", func(t *testing.T) {
		f := newFixture(t)
		f.checkout.Depth = 1
		f.must(f.run())
		f.checkout.Ref = "missing"
		runs := f.failGit("ls-remote", 0)
		f.refused("missing must be a tag for a shallow clone: git ls-remote: ")
		if n := runs(); n != 1 {
			t.Errorf("%d runs, want 1", n)
		}
	})
	submodules := []struct {
		name       string
		fullStderr bool
		fake       bool
	}{
		{name: "commit of a submodule"},
		// git reports its progress first, so the marker follows the failed write.
		{name: "commit of a submodule after a failed write to stderr", fullStderr: true},
		{name: "commit of a submodule in a failed write to stderr", fullStderr: true,
			fake: true},
	}
	for _, tt := range submodules {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.git(f.origin, "submodule", "--quiet", "add", "file://"+f.module(), "lib/used")
			f.commit("v3")
			// The module has no such commit.
			f.git(f.origin, "update-index", "--cacheinfo", "160000,"+f.tag1+",lib/used")
			f.git(f.origin, "commit", "-qm", "v4")
			f.git(f.origin, "tag", "v4")
			f.checkout.Ref, f.checkout.Submodules = "v4", []string{"lib/used"}
			if tt.fullStderr {
				full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
				f.must(err)
				stderr := os.Stderr
				t.Cleanup(func() {
					os.Stderr = stderr
					f.must(full.Close())
				})
				os.Stderr = full
			}
			faked := 0
			if tt.fake {
				// The marker has to be in the very chunk whose write to stderr fails.
				faked = 100
			}
			runs := f.fakeGit("submodule update", faked,
				"echo 'fatal: remote error: upload-pack: not our ref' >&2\n\t\texit 128")
			f.refused("git submodule: ")
			if n := runs(); n != 1 {
				t.Errorf("%d runs, want 1", n)
			}
		})
	}
}

// A command killed from outside is not a silent host.
func TestCheckout_killed(t *testing.T) {
	tests := []struct {
		name    string
		command string
		depth   int
		cloned  bool
	}{
		{name: "check before a clone", command: "ls-remote"},
		{name: "check of a tag", command: "ls-remote --exit-code --tags", depth: 1},
		{name: "clone", command: "clone"},
		{name: "fetch", command: "fetch", cloned: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.cloned {
				f.clone()
			}
			f.checkout.Depth = tt.depth
			runs := f.fakeGit(tt.command, 100, "kill -9 $$")
			f.refused("signal: killed")
			if n := runs(); n != 1 {
				t.Errorf("%d runs, want 1", n)
			}
		})
	}
}

// shorten sets a limit of the package for one test.
func shorten(t *testing.T, limit *time.Duration, value time.Duration) {
	old := *limit
	t.Cleanup(func() { *limit = old })
	*limit = value
}

func TestCheckout_silent(t *testing.T) {
	tests := []struct {
		name    string
		command string
		depth   int
		cloned  bool
		hangs   int
		limit   time.Duration
		refused string
	}{
		// The real check that follows the silent one has to fit into the limit too.
		{name: "clone", command: "ls-remote", hangs: 1, limit: 10 * time.Second},
		{name: "fetch", command: "ls-remote", cloned: true, hangs: 1,
			limit: 10 * time.Second},
		{name: "fetch of a tag", command: "ls-remote --exit-code --tags", depth: 1,
			hangs: 1, limit: 10 * time.Second},
		{name: "never an answer", command: "ls-remote", hangs: 100,
			limit: 3 * time.Second, refused: "git ls-remote: no answer in 3s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			shorten(t, &lsRemoteTimeout, tt.limit)
			if tt.cloned {
				f.clone()
			}
			f.checkout.Depth = tt.depth
			runs := f.hangGit(tt.command, tt.hangs)
			if tt.refused != "" {
				f.refused(tt.refused)
			} else {
				f.check(f.tag1, tt.cloned)
			}
			// A loaded host may kill an attempt before the fake git records it, so the
			// exact count is unknown.
			if n := runs(); n < 2 || n > 4 {
				t.Errorf("%d runs, want from 2 to 4", n)
			}
		})
	}
}

func TestCheckout_canceled(t *testing.T) {
	f := newFixture(t)
	runs := f.hangGit("ls-remote", 100)
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for ctx.Err() == nil && runs() == 0 {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	start := time.Now()
	err := Checkout(ctx, f.root,
		&manifest.Recipe{Name: "app", Upstream: []manifest.Checkout{f.checkout}})
	elapsed := time.Since(start)
	cancel()
	<-stopped
	if err == nil {
		t.Error("no error")
	}
	// Far below the limit of the check and the sleep of the fake git.
	if elapsed > 15*time.Second {
		t.Errorf("returned after %s", elapsed)
	}
	if n := runs(); n != 1 {
		t.Errorf("%d runs, want 1", n)
	}
}

func TestCheckout_heldStderr(t *testing.T) {
	f := newFixture(t)
	f.git(f.origin, "submodule", "--quiet", "add", "file://"+f.module(), "lib/used")
	f.commit("v3")
	f.checkout.Ref, f.checkout.Submodules = "v3", []string{"lib/used"}
	shorten(t, &pipeWaitDelay, 100*time.Millisecond)
	done := filepath.Join(f.temp, "done")
	// The child of the killed git holds stderr alone and ends by itself.
	runs := f.fakeGit("submodule update", 100,
		"(exec >/dev/null; sleep 3; : >'"+done+"') &\n\t\tkill -9 $$")
	f.refused("git submodule: run git: signal: killed")
	if _, err := os.Stat(done); err == nil {
		t.Error("returned only after the child of git")
	}
	if n := runs(); n != 1 {
		t.Errorf("%d runs, want 1", n)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(done); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the child of git is still running")
		}
	}
}

func TestCheckout_noListing(t *testing.T) {
	tests := []struct {
		name  string
		depth int
	}{
		{name: "full clone"},
		{name: "shallow clone", depth: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.checkout.Depth = tt.depth
			out, err := os.Create(filepath.Join(f.temp, "stderr"))
			f.must(err)
			stderr := os.Stderr
			t.Cleanup(func() { os.Stderr = stderr })
			os.Stderr = out
			// A new clone and then the same one again.
			for range 2 {
				f.must(f.run())
			}
			os.Stderr = stderr
			f.must(out.Close())
			got := f.read(out.Name())
			// A line of ls-remote is an object name, a tab and a ref.
			if regexp.MustCompile(`(?m)^[0-9a-f]{40}\t`).MatchString(got) {
				t.Errorf("the refs are listed: %q", got)
			}
		})
	}
}
