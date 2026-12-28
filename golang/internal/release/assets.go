// Package release names, uploads and downloads the assets of a release.
package release

// cspell:ignore appimage

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/megalomania428/container-images/golang/internal/appimage"
	"github.com/megalomania428/container-images/golang/internal/manifest"
	ci "github.com/megalomania428/go-lib-ci"
)

// AssetName is the name of the AppImage in a release. In a draft it carries the run
// and its attempt, so that runs do not replace the files of each other.
func AssetName(recipe *manifest.Recipe, draft bool) (string, error) {
	if !draft {
		return fileName(recipe, recipe.Version), nil
	}
	run, err := positiveEnv("GITHUB_RUN_NUMBER")
	if err != nil {
		return "", err
	}
	attempt, err := positiveEnv("GITHUB_RUN_ATTEMPT")
	if err != nil {
		return "", err
	}
	return fileName(recipe, fileVersion(recipe.Version+".dev."+run+"."+attempt)), nil
}

// TestAssetName is GANTRY_APPIMAGE_ASSET, the draft asset that a build of this run has
// uploaded. A rerun of the test alone keeps the attempt of that build. A dry run may
// lack the name and gets an empty one then.
func TestAssetName(recipe *manifest.Recipe, dryRun bool) (string, error) {
	name := os.Getenv("GANTRY_APPIMAGE_ASSET")
	if name == "" && dryRun {
		return "", nil
	}
	run, err := positiveEnv("GITHUB_RUN_NUMBER")
	if err != nil {
		return "", err
	}
	version := fileVersion(recipe.Version + ".dev." + run + ".")
	prefix := strings.TrimSuffix(fileName(recipe, version), ".AppImage")
	rest, fromRun := strings.CutPrefix(name, prefix)
	attempt, isAppImage := strings.CutSuffix(rest, ".AppImage")
	if !fromRun || !isAppImage || !positive.MatchString(attempt) {
		return "", fmt.Errorf("GANTRY_APPIMAGE_ASSET %q: expected %s<attempt>.AppImage",
			name, prefix)
	}
	return name, nil
}

// Upload puts the file into the release, replacing the asset of the same name.
func (p *Publisher) Upload(ctx context.Context, id int64, path, name string) error {
	if p.dry {
		err := p.printf("upload asset repo=%s release=%s path=%s name=%s",
			p.repo, releaseLabel(id), path, name)
		if err != nil {
			err = fmt.Errorf("print upload of %s to %s: %w", name, p.repo, err)
		}
		return err
	}
	_, err := p.client.UploadAsset(ctx, ci.WithAssetRelease(id), ci.WithAssetPath(path),
		ci.WithAssetName(name), ci.WithAssetReplace(true), ci.WithAssetRetries(3),
		ci.WithAssetResponseTimeout(33*time.Second))
	if err != nil {
		return p.fail(fmt.Sprintf("upload %s to release %d of %s", name, id, p.repo), err)
	}
	return nil
}

// Fetch downloads the asset of the release into destDir and returns its path, the
// planned one in a dry run.
func (p *Publisher) Fetch(ctx context.Context, id int64, name, destDir string) (
	string, error) {
	if p.dry {
		name = cmp.Or(name, "<appimage-asset>")
		err := p.printf("fetch asset repo=%s release=%s name=%s dir=%s",
			p.repo, releaseLabel(id), name, destDir)
		if err != nil {
			return "", fmt.Errorf("print fetch of %s from %s: %w", name, p.repo, err)
		}
		return filepath.Join(destDir, name), nil
	}
	path, err := p.client.FetchRelease(ctx, ci.WithFetchReleaseID(id),
		ci.WithFetchAsset(name), ci.WithFetchDestDir(destDir), ci.WithFetchStdout(p.log))
	if err != nil {
		return "", p.fail(fmt.Sprintf("fetch %s of release %d of %s", name, id, p.repo), err)
	}
	return path, nil
}

// fileName is the name that the packer gives a file of this version.
func fileName(recipe *manifest.Recipe, version string) string {
	named := *recipe
	named.Version = version
	return filepath.Base(appimage.OutputPath("", &named))
}

// fileVersion is the version of a draft file name, as GRAVES_FILE_VERSION.
func fileVersion(version string) string {
	return strings.NewReplacer(".", "_", "/", "_").Replace(version)
}

func positiveEnv(name string) (string, error) {
	value := os.Getenv(name)
	if !positive.MatchString(value) {
		return "", fmt.Errorf("%s %q: expected a positive decimal number", name, value)
	}
	return value, nil
}
