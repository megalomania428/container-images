// Package selector turns the chosen recipes into the matrices of the workflows.
package selector

// cspell:ignore appimage

import (
	"cmp"
	"slices"
	"strings"

	"github.com/megalomania428/container-images/golang/internal/manifest"
)

// A recipe does not choose the runner and the timeout of its build.
const (
	buildRunner  = "ubuntu-24.04"
	buildTimeout = 22
)

// Job is one job of Actions. Target is its GANTRY_TARGET, Timeout is in minutes.
type Job struct {
	Source  string `json:"source"`
	Target  string `json:"target"`
	Name    string `json:"name"`
	Runner  string `json:"runner"`
	Timeout int    `json:"timeout"`
	Stage   bool   `json:"stage,omitempty"`
}

// Jobs is the matrix of parallel jobs.
type Jobs struct {
	Include []Job `json:"include"`
}

// Pipeline is the chain of one source: the jobs before the build, the build and the
// jobs after it. Pre and Post are null without jobs, HasPre and HasPost tell it to the
// if of a workflow. The extra pre matrices partition container tests in PRs.
type Pipeline struct {
	Source  string `json:"source"`
	HasPre  bool   `json:"has_pre"`
	Pre     *Jobs  `json:"pre"`
	Build   Job    `json:"build"`
	HasPost bool   `json:"has_post"`
	Post    *Jobs  `json:"post"`

	RegistryCache   bool  `json:"registry_cache,omitempty"`
	PreWithCache    *Jobs `json:"pre_with_cache,omitempty"`
	PreWithoutCache *Jobs `json:"pre_without_cache,omitempty"`
}

// Matrix is the top matrix of a workflow, one chain per source.
type Matrix struct {
	Include []Pipeline `json:"include"`
}

// Matrices are those of containers.yaml and appimages.yaml.
type Matrices struct {
	Containers Matrix
	AppImages  Matrix
}

// NewMatrices sorts the sources by name; without tests it leaves only the builds. The
// jobs before the build run once, with the image or, when it is not published, with
// the AppImage.
func NewMatrices(recipes []*manifest.Recipe, tests bool) Matrices {
	m := Matrices{Matrix{[]Pipeline{}}, Matrix{[]Pipeline{}}}
	for _, r := range slices.SortedFunc(slices.Values(recipes),
		func(a, b *manifest.Recipe) int { return cmp.Compare(a.Name, b.Name) }) {
		container := pipeline(r.Name, "build")
		container.RegistryCache = r.RegistryCache
		appImage := pipeline(r.Name, "appimage")
		if tests {
			for _, test := range r.Jobs {
				job := Job{r.Name, test.Name, test.Name, test.Runner, test.Timeout,
					test.Stage != ""}
				switch {
				case strings.HasPrefix(test.Name, manifest.JobPre) && *r.Container:
					container.Pre = container.Pre.with(job)
					if r.RegistryCache {
						if job.Stage {
							container.PreWithCache = container.PreWithCache.with(job)
						} else {
							container.PreWithoutCache = container.PreWithoutCache.with(job)
						}
					}
				case strings.HasPrefix(test.Name, manifest.JobPre):
					appImage.Pre = appImage.Pre.with(job)
				case test.AppImage:
					appImage.Post = appImage.Post.with(job)
				default:
					container.Post = container.Post.with(job)
				}
			}
		}
		if *r.Container {
			m.Containers.add(container)
		}
		if r.AppImage != nil {
			m.AppImages.add(appImage)
		}
	}
	return m
}
func pipeline(source, name string) Pipeline {
	return Pipeline{Source: source,
		Build: Job{source, "build", name, buildRunner, buildTimeout, false}}
}
func (j *Jobs) with(job Job) *Jobs {
	if j == nil {
		j = &Jobs{}
	}
	j.Include = append(j.Include, job)
	return j
}
func (m *Matrix) add(p Pipeline) {
	p.HasPre, p.HasPost = p.Pre != nil, p.Post != nil
	m.Include = append(m.Include, p)
}
