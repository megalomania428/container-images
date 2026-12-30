// Package assets copies, downloads and unpacks the files of the build context.
package assets

// cspell:ignore globstar nullglob shopt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	ci "github.com/megalomania428/go-lib-ci"

	"github.com/megalomania428/container-images/golang/internal/manifest"
	"github.com/megalomania428/container-images/golang/internal/run"
)

// globScript prints the matches of its argument, each ended by a zero byte. An empty
// IFS keeps a pattern with spaces in one piece.
const globScript = `shopt -s nullglob globstar
IFS=
set -- $1
(($# == 0)) || printf '%s\0' "$@"`

// tree reads below the repository root and writes below _shared. os.Root keeps symlinks
// of an upstream tree from leading a write out of _shared, but does not guard tar and
// the temporary file of FetchURL, which get a host path.
type tree struct {
	base   string
	root   string
	repo   *os.Root
	shared *os.Root
}

// inShared makes a path of the recipe relative to _shared.
func inShared(name string) string {
	return path.Join(".", strings.TrimPrefix(name, "_shared"))
}

// within reports whether name is dir or lies below it.
func within(name, dir string) bool {
	return name == dir || strings.HasPrefix(name, dir+"/")
}

// places resolves name component by component and returns where every symlink on the
// way lies, those inside link targets too, and then where name ends up. A symlink in the
// last component is resolved only with follow. A missing rest of the path stays as is.
func (t *tree) places(name string, follow bool) ([]string, error) {
	full, err := filepath.Abs(filepath.Join(t.root, name))
	if err != nil {
		return nil, err
	}
	var out []string
	at := string(filepath.Separator)
	rest := strings.Split(full, string(filepath.Separator))
	for links := 0; len(rest) > 0; {
		next := filepath.Join(at, rest[0])
		rest = rest[1:]
		info, err := os.Lstat(next)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return append(out, filepath.Join(next, filepath.Join(rest...))), nil
		case err != nil:
			return nil, err
		case info.Mode()&fs.ModeSymlink == 0 || (len(rest) == 0 && !follow):
			at = next
			continue
		}
		// The bound of filepath.EvalSymlinks, which turns a cycle into an error.
		if links++; links > 255 {
			return nil, &fs.PathError{Op: "resolve", Path: full, Err: syscall.ELOOP}
		}
		target, err := os.Readlink(next)
		if err != nil {
			return nil, err
		}
		out = append(out, next)
		if filepath.IsAbs(target) {
			at = string(filepath.Separator)
		}
		rest = append(strings.Split(target, string(filepath.Separator)), rest...)
	}
	return append(out, at), nil
}

// place is where name ends up.
func (t *tree) place(name string, follow bool) (string, error) {
	all, err := t.places(name, follow)
	if err != nil {
		return "", err
	}
	return all[len(all)-1], nil
}

// overlap reports whether removing dst can take src with it: a symlink on the way to
// src or its end lies in dst, or dst lies in that end. With follow the target of a
// symlink src counts too.
func (t *tree) overlap(src, dst string, follow bool) (bool, error) {
	to, err := t.place(dst, false)
	if err != nil {
		return false, err
	}
	from, err := t.places(src, follow)
	if err != nil {
		return false, err
	}
	removed := func(name string) bool { return within(name, to) }
	// The names count too: a symlink on the way to dst may lead it out of src.
	return within(dst, src) || slices.ContainsFunc(from, removed) ||
		within(to, from[len(from)-1]), nil
}

// full makes a path below _shared relative to the repository root.
func (t *tree) full(name string) string {
	return path.Join(t.base, "_shared", name)
}

// host is the path below _shared for a program that takes no os.Root.
func (t *tree) host(name string) string {
	return filepath.Join(t.root, t.full(name))
}
func (t *tree) mkdirAll(name string) error {
	if name == "." {
		return nil
	}
	return t.shared.MkdirAll(name, 0o755)
}

// asset stages one asset. The matches of a glob land in its destination under their
// own names.
func (t *tree) asset(ctx context.Context, a manifest.Asset) error {
	dst := inShared(a.Dest)
	switch a.Kind {
	case manifest.AssetFile, manifest.AssetDir:
		info, err := t.source(a.Source)
		switch {
		case err != nil:
			return err
		case a.Kind == manifest.AssetDir && !info.IsDir():
			return errors.New("not a directory, drop the trailing slash")
		case a.Kind == manifest.AssetDir:
			// The destination takes no mode of the source: the shell used mkdir -p.
			return t.copyTree(ctx, path.Clean(a.Source), dst, dst, false)
		case info.IsDir():
			return errors.New("a directory needs a trailing slash")
		}
		return t.file(path.Clean(a.Source), dst, info)
	}
	matches, err := t.glob(ctx, a)
	if err != nil {
		return err
	}
	if len(matches) == 0 {
		return errors.New("the glob matches nothing")
	}
	if err := t.mkdirAll(dst); err != nil {
		return err
	}
	for _, match := range matches {
		info, err := t.source(match)
		if err != nil {
			return err
		}
		to := path.Join(dst, path.Base(match))
		if info.IsDir() {
			err = t.copyTree(ctx, match, to, path.Dir(to), false)
		} else if err = regular(match, info); err == nil {
			err = t.copyFile(t.repo, match, to)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// glob asks Bash for nullglob and globstar, which path.Match and fs.Glob lack: **
// spans directories, and a pattern without matches expands to nothing.
func (t *tree) glob(ctx context.Context, a manifest.Asset) ([]string, error) {
	pattern := a.Source
	if a.Kind == manifest.AssetGlobDirs {
		pattern += "/"
	}
	out, err := (&run.Runner{}).Output(ctx, run.Command{
		Name: "bash",
		Args: []string{"-c", globScript, "bash", pattern},
		Dir:  t.root,
		Env:  []string{"LC_ALL=C"},
	})
	if err != nil {
		return nil, err
	}
	matches := strings.FieldsFunc(out, func(r rune) bool { return r == 0 })
	for i, match := range matches {
		matches[i] = path.Clean(match)
	}
	return matches, nil
}

// source describes an asset and rejects a symlink in any component of its path.
func (t *tree) source(name string) (info fs.FileInfo, err error) {
	at := "."
	for part := range strings.SplitSeq(path.Clean(name), "/") {
		at = path.Join(at, part)
		if info, err = t.repo.Lstat(at); err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, linkError(at)
		}
	}
	return info, nil
}
func linkError(name string) error {
	return fmt.Errorf("%s is a symlink, assets do not support them", name)
}
func regular(name string, info fs.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is neither a regular file nor a directory", name)
	}
	return nil
}

// file copies one file to dst or, as cp does, into the directory dst.
func (t *tree) file(src, dst string, info fs.FileInfo) error {
	if err := regular(src, info); err != nil {
		return err
	}
	if to, err := t.shared.Stat(dst); err == nil && to.IsDir() {
		dst = path.Join(dst, path.Base(src))
	}
	if err := t.mkdirAll(path.Dir(dst)); err != nil {
		return err
	}
	return t.copyFile(t.repo, src, dst)
}

// copyFile gives a new file the mode of the source under the umask and keeps the mode
// of an existing one. A read-only file is replaced, as cp -f does.
func (t *tree) copyFile(from *os.Root, src, dst string) error {
	in, err := from.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if old, err := t.shared.Stat(dst); err == nil && os.SameFile(info, old) {
		return fmt.Errorf("%s and %s are the same file", src, t.full(dst))
	}
	const flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	out, err := t.shared.OpenFile(dst, flags, info.Mode().Perm())
	if errors.Is(err, fs.ErrPermission) {
		if t.shared.Remove(dst) == nil {
			out, err = t.shared.OpenFile(dst, flags, info.Mode().Perm())
		}
	}
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// copyTree merges the contents of a directory into dst and writes nothing into src. It
// creates the directory made only after that check of the roots. For the copy field of a
// recipe it keeps symlinks and leaves out .git at any depth; an asset may have none.
func (t *tree) copyTree(ctx context.Context, src, dst, made string, field bool) error {
	source, err := t.place(src, true)
	if err != nil {
		return err
	}
	target, err := t.place(t.full(dst), true)
	if err != nil {
		return err
	}
	if within(t.full(dst), src) || within(target, source) {
		return fmt.Errorf("%s is inside %s", t.full(dst), src)
	}
	if err := t.mkdirAll(made); err != nil {
		return err
	}
	from, err := t.repo.OpenRoot(src)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()
	return fs.WalkDir(from.FS(), ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if field && name != "." && e.Name() == ".git" {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		isLink := e.Type()&fs.ModeSymlink != 0
		if isLink && !field {
			return linkError(path.Join(src, name))
		}
		to := path.Join(dst, name)
		// A symlink of dst may lead into src. A link replaces it, anything else opens it.
		write, err := t.place(t.full(to), !isLink)
		if err != nil {
			return err
		}
		if within(write, source) {
			return fmt.Errorf("%s would write into %s", t.full(to), src)
		}
		if isLink {
			return t.link(from, name, to)
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if e.IsDir() {
			return t.mkdir(to, info.Mode().Perm())
		}
		if err := regular(path.Join(src, name), info); err != nil {
			return err
		}
		return t.copyFile(from, name, to)
	})
}

// mkdir accepts an existing directory. The owner can write into a new one whatever the
// source allows, or the next build could not empty _shared.
func (t *tree) mkdir(name string, perm fs.FileMode) error {
	err := t.shared.Mkdir(name, perm|0o700)
	if errors.Is(err, fs.ErrExist) {
		if info, statErr := t.shared.Stat(name); statErr == nil && info.IsDir() {
			return nil
		}
	}
	return err
}

// link copies a symlink as it is, in place of a previous file or symlink.
func (t *tree) link(from *os.Root, name, to string) error {
	target, err := from.Readlink(name)
	if err != nil {
		return err
	}
	if err := t.shared.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return t.shared.Symlink(target, to)
}
func (t *tree) copyAll(ctx context.Context, copies []manifest.Copy) error {
	for _, c := range copies {
		if err := t.copy(ctx, c); err != nil {
			return fmt.Errorf("copy %s: %w", c.Src, err)
		}
	}
	return nil
}
func (t *tree) copy(ctx context.Context, c manifest.Copy) error {
	src, dst := path.Join(t.base, c.Src), inShared(c.Dst)
	info, err := t.repo.Lstat(src)
	if err != nil {
		return err
	}
	if c.Replace {
		over, err := t.overlap(src, t.full(dst), false)
		if err != nil {
			return err
		}
		if over {
			return fmt.Errorf("replace of %s would remove files of %s", t.full(dst), src)
		}
		if err := t.shared.RemoveAll(dst); err != nil {
			return err
		}
	}
	switch {
	case info.IsDir():
		return t.copyTree(ctx, src, dst, path.Dir(dst), true)
	case info.Mode()&fs.ModeSymlink == 0:
		return t.file(src, dst, info)
	}
	// Lstat: a link to a directory from the previous build is replaced, not entered.
	if to, err := t.shared.Lstat(dst); err == nil && to.IsDir() {
		dst = path.Join(dst, path.Base(src))
	}
	if err := t.mkdirAll(path.Dir(dst)); err != nil {
		return err
	}
	return t.link(t.repo, src, dst)
}

// download keeps a file that has the digest of the recipe and replaces any other one
// only by a verified download.
func (t *tree) download(ctx context.Context, d manifest.Download) error {
	name := inShared(d.Dest)
	if sum, err := t.digest(name); err == nil && sum == d.SHA256 {
		return nil
	}
	if err := t.mkdirAll(path.Dir(name)); err != nil {
		return err
	}
	_, err := ci.FetchURL(ctx, d.URL, t.host(name),
		ci.DownloadOptions{FileMode: 0o644, WantDigest: d.SHA256})
	return err
}
func (t *tree) digest(name string) (string, error) {
	file, err := t.shared.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// extract unpacks with tar, which detects the compression itself.
func (t *tree) extract(ctx context.Context, e manifest.Extract) error {
	archive, dst := path.Join(t.base, e.Archive), inShared(e.Dest)
	if _, err := t.repo.Stat(archive); err != nil {
		return err
	}
	if e.Clean != "" {
		clean := inShared(e.Clean)
		over, err := t.overlap(archive, t.full(clean), true)
		if err != nil {
			return err
		}
		if over {
			return fmt.Errorf("clean of %s would remove %s", t.full(clean), archive)
		}
		if err := t.shared.RemoveAll(clean); err != nil {
			return err
		}
	}
	if err := t.mkdirAll(dst); err != nil {
		return err
	}
	return ci.RunCommand(ctx,
		ci.WithCommand("tar", "-xf", filepath.Join(t.root, archive), "-C", t.host(dst),
			"--strip-components="+strconv.Itoa(e.Strip)),
		ci.WithCommandStdout(os.Stderr))
}
func (t *tree) write(f manifest.File) error {
	name := inShared(f.Path)
	if err := t.mkdirAll(path.Dir(name)); err != nil {
		return err
	}
	return t.shared.WriteFile(name, []byte(f.Content), 0o644)
}
