// Package upstream prepares the upstream and profile clones of a recipe and patches
// them. It also works for real in a dry run, since the build context depends on it.
package upstream

// cspell:ignore deinit ffdx gantry gitdir reflog toplevel

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/megalomania428/container-images/golang/internal/manifest"
)

// foreignEnv are the variables that win over the directory git is started in, so a
// reset or a clean would hit another repository.
var foreignEnv = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
	"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE",
	"GIT_SHALLOW_FILE"}
var commitRef = regexp.MustCompile(`^[0-9a-fA-F]{4,40}$`)

// CheckEnv refuses git environment overrides before any git command runs.
func CheckEnv() error {
	for _, name := range foreignEnv {
		if _, ok := os.LookupEnv(name); ok {
			return fmt.Errorf("%s is set and points git at another repository, unset it", name)
		}
	}
	return nil
}

// CheckBeforeStage protects checkouts before asset staging can erase _shared.
func CheckBeforeStage(ctx context.Context, root string, r *manifest.Recipe) error {
	if _, err := checkedClones(ctx, root, r); err != nil {
		return err
	}
	if len(r.Assets) == 0 {
		return nil
	}
	dir, err := sourcePath(root, r, "_shared")
	if err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if missing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	if err := (&clone{path: dir}).refuse(ctx, root); err != nil {
		return fmt.Errorf("stage %s: %w", dir, err)
	}
	return nil
}

// Checkout clones the upstream trees of the recipe and then its profile below
// sources/<name>/, or resets the clones left there by an earlier run. Nothing is
// touched when any of them is refused.
func Checkout(ctx context.Context, root string, r *manifest.Recipe) error {
	clones, err := checkedClones(ctx, root, r)
	if err != nil {
		return err
	}
	for _, c := range clones {
		if err := c.checkout(ctx); err != nil {
			return fmt.Errorf("checkout %s: %w", c.path, err)
		}
	}
	return nil
}

func checkedClones(ctx context.Context, root string,
	r *manifest.Recipe) ([]*clone, error) {
	if err := CheckEnv(); err != nil {
		return nil, err
	}
	checkouts := r.Upstream
	if r.Profile != nil {
		checkouts = append(checkouts[:len(checkouts):len(checkouts)], *r.Profile)
	}
	var clones []*clone
	for _, c := range checkouts {
		dir, err := sourcePath(root, r, c.Dir)
		if err != nil {
			return nil, err
		}
		item := &clone{Checkout: c, path: dir}
		if err := item.refuse(ctx, root); err != nil {
			return nil, fmt.Errorf("checkout %s: %w", item.path, err)
		}
		clones = append(clones, item)
	}
	return clones, nil
}

// sourcePath makes a path of the recipe absolute.
func sourcePath(root string, r *manifest.Recipe, path string) (string, error) {
	return filepath.Abs(filepath.Join(root, "sources", r.Name, path))
}

// clone is one checkout with the absolute path of its directory.
type clone struct {
	manifest.Checkout
	path string
}

func (c *clone) checkout(ctx context.Context) error {
	reuse, err := c.reusable(ctx)
	if err != nil {
		return err
	}
	if reuse {
		err = c.update(ctx)
	} else {
		err = c.create(ctx)
	}
	if err != nil {
		return err
	}
	if err := c.switchRef(ctx); err != nil {
		return err
	}
	if c.Depth > 0 {
		if err := c.dropHistory(ctx); err != nil {
			return err
		}
	}
	head, err := c.query(ctx, "rev-parse", "HEAD^{commit}")
	if err != nil {
		return err
	}
	if c.Commit != "" && head != c.Commit {
		return fmt.Errorf("%s is %q, expected %s", c.Ref, head, c.Commit)
	}
	if len(c.Submodules) == 0 {
		return nil
	}
	if err := c.dropMovedSubmodules(ctx); err != nil {
		return err
	}
	return c.updateSubmodules(ctx)
}

// refuse protects what a removal or a reset of the clone would break.
func (c *clone) refuse(ctx context.Context, root string) error {
	if err := c.refuseHolder(root); err != nil {
		return err
	}
	// The clone is removed or cleaned together with any repository inside it.
	trees := []string{c.path}
	dir := filepath.Join(c.path, ".git")
	info, err := os.Stat(dir)
	switch {
	case missing(err):
	case err != nil:
		return err
	default:
		if !info.IsDir() {
			// The file leads to a separate git directory with worktrees and submodules
			// of its own.
			dir, err = c.probe(ctx, "rev-parse", "--resolve-git-dir", dir)
			if err != nil {
				return err
			}
			if dir == "" {
				return errors.New("its .git file leads to no readable git directory, " +
					"which may have other worktrees; remove the clone manually")
			}
			trees = append(trees, dir)
		}
		if err := refuseRecords(dir); err != nil {
			return err
		}
		// The walk of a tree does not enter a symlink, and modules may link to a cache.
		trees = append(trees, filepath.Join(dir, "modules"))
	}
	for _, tree := range trees {
		if err := refuseNested(tree); err != nil {
			return err
		}
	}
	return nil
}

// refuseRecords refuses a git directory with other worktrees or records of them.
func refuseRecords(dir string) error {
	records := filepath.Join(dir, "worktrees")
	if _, err := os.Lstat(records); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if entries, err := os.ReadDir(records); err == nil && len(entries) == 0 {
		return nil
	}
	return fmt.Errorf("it has other worktrees or records of them, or %s is unreadable; "+
		"remove them manually, for example with git worktree remove or git worktree prune",
		records)
}

// refuseNested applies refuseRecords to every directory in the physical tree that holds
// records of worktrees.
func refuseNested(tree string) error {
	physical, err := filepath.EvalSymlinks(tree)
	if missing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	walk := func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !entry.IsDir() {
			return err
		}
		records, err := hasRecords(path)
		if err != nil || !records {
			return err
		}
		return refuseRecords(path)
	}
	return filepath.WalkDir(physical, walk)
}

// hasRecords tells whether the worktrees in dir are records of git. A damaged repository
// may have lost HEAD or objects, while a source directory of that name has neither HEAD
// beside it nor a gitdir file in an entry.
func hasRecords(dir string) (bool, error) {
	records := filepath.Join(dir, "worktrees")
	if _, err := os.Lstat(records); err != nil {
		if missing(err) {
			return false, nil
		}
		return false, err
	}
	if _, err := os.Lstat(filepath.Join(dir, "HEAD")); !missing(err) {
		return err == nil, err
	}
	entries, err := os.ReadDir(records)
	if missing(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		_, err := os.Lstat(filepath.Join(records, entry.Name(), "gitdir"))
		if !missing(err) {
			return err == nil, err
		}
	}
	return false, nil
}

// missing tells that there is nothing at a path, also when a file is on the way to it.
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// refuseHolder refuses a clone that holds the project, the current directory or gantry
// itself, or any directory on the way to them through symlinks.
func (c *clone) refuseHolder(root string) error {
	physical, err := filepath.EvalSymlinks(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// Getwd keeps the symlinks of the shell in the path.
	current, err := os.Getwd()
	if err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return err
	}
	for _, dir := range []string{root, current, filepath.Dir(program)} {
		for ; ; dir = filepath.Dir(dir) {
			held, err := filepath.EvalSymlinks(dir)
			if err != nil {
				return err
			}
			if rel, err := filepath.Rel(physical, held); err == nil && filepath.IsLocal(rel) {
				return fmt.Errorf("it holds %s, refusing", dir)
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	return nil
}

// reusable tells whether the directory is the top level of its own intact clone of URL
// with the wanted kind of history. Anything else, like an interrupted clone, has to be
// cloned again: git would find the enclosing project there and reset it instead. A
// linked worktree is not reused either, since its refs belong to another clone.
func (c *clone) reusable(ctx context.Context) (bool, error) {
	physical, err := filepath.EvalSymlinks(c.path)
	if err != nil {
		return false, nil
	}
	if _, err := os.Stat(filepath.Join(c.path, ".git")); err != nil {
		return false, nil
	}
	head, err := c.probe(ctx, "rev-parse", "-q", "--verify", "HEAD^{commit}")
	if err != nil || head == "" {
		return false, err
	}
	out, err := c.probe(ctx, "rev-parse", "--path-format=absolute", "--show-toplevel",
		"--git-dir", "--git-common-dir", "--is-shallow-repository")
	if err != nil {
		return false, err
	}
	// The top level, the git directory, the common one and the shallow state.
	state := strings.Split(out, "\n")
	if len(state) != 4 || state[0] != physical || state[1] != state[2] ||
		(state[3] == "true") != (c.Depth > 0) {
		return false, nil
	}
	// The profile gets another origin with its ready .git/config.
	url, err := c.probe(ctx, "config", "--local", "--get", "remote.origin.url")
	if err != nil || url != c.URL {
		return false, err
	}
	return !locked(state[1]), nil
}

// locked finds a lock left by a killed git; an unreadable directory counts as locked.
func locked(dir string) bool {
	return filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".lock") {
			err = fs.ErrExist
		}
		return err
	}) != nil
}

func (c *clone) create(ctx context.Context) error {
	if c.Depth > 0 {
		if err := os.RemoveAll(c.path); err != nil {
			return err
		}
		return c.cloneShallow(ctx)
	}
	// GitClone always passes --branch, which does not take a commit.
	return c.retry(ctx, "clone", func(ctx context.Context) (bool, error) {
		// git refuses a directory with leftovers of a failed attempt.
		if err := os.RemoveAll(c.path); err != nil {
			return true, err
		}
		// Unlike git clone, ls-remote reads the configuration of a repository around the
		// working directory, unless GIT_DIR names none.
		err := lsRemote(ctx, "", []string{"GIT_DIR=" + os.DevNull}, "--", c.URL, "HEAD")
		if err != nil {
			return false, err
		}
		return false, runGit(ctx, "", []string{"clone", "--", c.URL, c.path})
	})
}

// update resets the clone to what a new one would hold.
func (c *clone) update(ctx context.Context) error {
	for _, args := range [][]string{
		{"reset", "--hard", "HEAD"},
		// Empties the submodules; their repositories stay in .git/modules.
		{"submodule", "deinit", "--force", "--all"},
		{"clean", "-ffdx"},
		// Frees the branch HEAD may be on for dropRefs.
		{"update-ref", "--no-deref", "HEAD", "HEAD"},
	} {
		if err := c.git(ctx, args...); err != nil {
			return err
		}
	}
	// A ref of an earlier run that fetch does not manage may be in the way of a new one,
	// as release is of release/1.
	err := c.dropRefs(ctx, func(ref string) bool {
		if c.Depth > 0 {
			return ref == "refs/tags/"+c.Ref
		}
		return strings.HasPrefix(ref, "refs/remotes/origin/") ||
			strings.HasPrefix(ref, "refs/tags/")
	})
	if err != nil {
		return err
	}
	if c.Depth > 0 {
		return c.fetchTag(ctx)
	}
	// With --tags instead, a tag removed from origin would stay and hide a branch.
	// Submodules would be fetched from the urls of an earlier run.
	return c.retry(ctx, "fetch", func(ctx context.Context) (bool, error) {
		if err := lsRemote(ctx, c.path, nil, "origin", "HEAD"); err != nil {
			return false, err
		}
		return false, c.git(ctx, "fetch", "--prune", "--no-recurse-submodules", "origin",
			"+refs/heads/*:refs/remotes/origin/*", "+refs/tags/*:refs/tags/*")
	})
}

// fetchTag fetches the tag of a shallow clone alone: the tags git follows by default
// would bring back history beyond the depth.
func (c *clone) fetchTag(ctx context.Context) error {
	err := c.retry(ctx, "fetch", func(ctx context.Context) (bool, error) {
		if missing, err := c.checkTag(ctx); err != nil {
			return missing, err
		}
		return false, c.git(ctx, "fetch", "--force", "--no-tags",
			"--no-recurse-submodules", "--depth", fmt.Sprint(c.Depth), "origin", "tag", c.Ref)
	})
	if err != nil {
		return c.notTag(err)
	}
	return nil
}

func (c *clone) notTag(err error) error {
	return fmt.Errorf("%s must be a tag for a shallow clone: %w", c.Ref, err)
}

// dropRefs removes every ref that keep does not hold.
func (c *clone) dropRefs(ctx context.Context, keep func(ref string) bool) error {
	refs, err := c.query(ctx, "for-each-ref", "--format=%(refname)")
	if err != nil {
		return err
	}
	for _, ref := range strings.Fields(refs) {
		if keep(ref) {
			continue
		}
		if err := c.git(ctx, "update-ref", "--no-deref", "-d", ref); err != nil {
			return err
		}
	}
	return nil
}

// switchRef checks out Ref as a tag, else as the remote branch, else as a commit. A
// local branch would stay at the commit of an earlier run.
func (c *clone) switchRef(ctx context.Context) error {
	tag, branch := "refs/tags/"+c.Ref, "refs/remotes/origin/"+c.Ref
	found, err := c.hasCommit(ctx, tag)
	if err != nil {
		return err
	}
	if found {
		return c.git(ctx, "checkout", "--force", "--detach", tag)
	}
	if c.Depth > 0 {
		return fmt.Errorf("%s must be a tag for a shallow clone", c.Ref)
	}
	found, err = c.hasCommit(ctx, branch)
	if err != nil {
		return err
	}
	if found {
		return c.git(ctx, "checkout", "--force", "-B", c.Ref, branch)
	}
	commit, err := c.findCommit(ctx)
	if err != nil {
		return err
	}
	if commit == "" {
		return fmt.Errorf("%s is not a tag, a branch or a commit of %s, or is ambiguous",
			c.Ref, c.URL)
	}
	return c.git(ctx, "checkout", "--force", "--detach", commit)
}

// findCommit completes Ref as the SHA of the only commit of the origin branches and tags
// that starts with it. Git itself would prefer a local branch of that name and would
// accept a commit of a branch that origin has removed.
func (c *clone) findCommit(ctx context.Context) (string, error) {
	if !commitRef.MatchString(c.Ref) {
		return "", nil
	}
	commits, err := c.query(ctx, "rev-list", "--tags", "--remotes=origin")
	if err != nil {
		return "", err
	}
	found := ""
	for commit := range strings.FieldsSeq(commits) {
		if !strings.HasPrefix(commit, strings.ToLower(c.Ref)) {
			continue
		}
		if found != "" {
			return "", nil
		}
		found = commit
	}
	return found, nil
}

// dropHistory removes everything of other tags, since .git goes into images.
func (c *clone) dropHistory(ctx context.Context) error {
	err := c.dropRefs(ctx, func(ref string) bool { return ref == "refs/tags/"+c.Ref })
	if err != nil {
		return err
	}
	for _, args := range [][]string{
		// Moves ORIG_HEAD off the earlier commit.
		{"reset", "--hard", "HEAD"},
		{"reflog", "expire", "--expire=now", "--all"},
		{"gc", "--prune=now", "--quiet"},
	} {
		if err := c.git(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

// dropMovedSubmodules removes the repository of a submodule whose url has changed:
// submodule update would keep fetching from the old one.
func (c *clone) dropMovedSubmodules(ctx context.Context) error {
	paths := append([]string{"--"}, c.Submodules...)
	// init resolves a relative url.
	if err := c.git(ctx, append([]string{"submodule", "init"}, paths...)...); err != nil {
		return err
	}
	staged, err := c.query(ctx, append([]string{"ls-files", "--stage", "-z"}, paths...)...)
	if err != nil {
		return err
	}
	wanted := map[string]bool{}
	for entry := range strings.SplitSeq(staged, "\x00") {
		if mode, path, _ := strings.Cut(entry, "\t"); strings.HasPrefix(mode, "160000 ") {
			wanted[path] = true
		}
	}
	modules, err := c.query(ctx, "config", "-z", "--file", ".gitmodules", "--get-regexp",
		`^submodule\..*\.path$`)
	if err != nil {
		return err
	}
	gitDir, err := c.query(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	for entry := range strings.SplitSeq(modules, "\x00") {
		key, path, _ := strings.Cut(entry, "\n")
		if !wanted[path] {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(key, "submodule."), ".path")
		// The name comes from upstream and leads to a directory that gets removed.
		if !filepath.IsLocal(name) || filepath.Clean(name) == "." {
			return fmt.Errorf("submodule %s has the unsafe name %q", path, name)
		}
		url, err := c.query(ctx, "config", "--get", "submodule."+name+".url")
		if err != nil {
			return err
		}
		repository := filepath.Join(gitDir, "modules", name)
		origin, err := c.probe(ctx, "config", "--file",
			filepath.Join(repository, "config"), "--get", "remote.origin.url")
		if err != nil {
			return err
		}
		if origin != url {
			if err := os.RemoveAll(repository); err != nil {
				return err
			}
		}
	}
	return nil
}
