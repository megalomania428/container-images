// Package manifest expands the tests of a recipe into jobs.
package manifest

// cspell:ignore appimage

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Names of the main jobs; a job of the jobs list is pre-<name> or post-<name>.
const (
	JobPre  = "pre"
	JobPost = "post"
)

var jobName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Tests are the jobs before and after the build of the image.
type Tests struct {
	Pre  *TestSection `yaml:"pre"`
	Post *TestSection `yaml:"post"`
}

// TestSection is a main job and more jobs that run in parallel with it. The fields
// are those of TestJob.
type TestSection struct {
	Runner   string    `yaml:"runner"`
	Timeout  int       `yaml:"timeout"`
	Stage    string    `yaml:"stage"`
	Image    string    `yaml:"image"`
	Host     bool      `yaml:"host"`
	AppImage bool      `yaml:"appimage"`
	Steps    []string  `yaml:"steps"`
	Jobs     []TestJob `yaml:"jobs"`
}

// TestJob is one tests job. It takes the runner, the timeout and what it tests or
// runs in from its section unless it sets them.
type TestJob struct {
	Name string `yaml:"name"`
	// Runner is ubuntu-24.04 by default.
	Runner string `yaml:"runner"`
	// Timeout is in minutes, 22 by default.
	Timeout int `yaml:"timeout"`
	// Stage makes a pre job a podman build --target of this stage.
	Stage string `yaml:"stage"`
	// Image of a pre job is the reference of the image its steps run in, over the
	// patched upstream. Image of a post job is the name of the published image it
	// tests, the main one by default; the AppImage variant is not published, so there
	// the name stays without TagSuffix.
	Image string `yaml:"image"`
	// Host runs a pre job on the runner and is never inherited from its section.
	Host bool `yaml:"host"`
	// AppImage makes a post job test the AppImage instead of an image.
	AppImage bool `yaml:"appimage"`
	// Steps are bash scripts passed as they are, without references.
	Steps []string `yaml:"steps"`
}

// Job finds a job by its GANTRY_TARGET.
func (r *Recipe) Job(target string) (*TestJob, error) {
	for i := range r.Jobs {
		if r.Jobs[i].Name == target {
			return &r.Jobs[i], nil
		}
	}
	return nil, fmt.Errorf("%s: no tests job %q", r.file, target)
}

// validateTests checks both sections and fills Jobs.
func (r *Recipe) validateTests(bad func(field, why string) error) error {
	if r.Tests == nil {
		return nil
	}
	if err := r.expandJobs(JobPre, r.Tests.Pre, r.checkPre, bad); err != nil {
		return err
	}
	return r.expandJobs(JobPost, r.Tests.Post, r.checkPost, bad)
}
func (r *Recipe) expandJobs(kind string, s *TestSection,
	check func(job *TestJob, field string, bad func(field, why string) error) error,
	bad func(field, why string) error) error {
	if s == nil {
		return nil
	}
	section := TestJob{
		Name:     kind,
		Runner:   cmp.Or(s.Runner, "ubuntu-24.04"),
		Timeout:  cmp.Or(s.Timeout, 22),
		Stage:    s.Stage,
		Image:    s.Image,
		Host:     s.Host,
		AppImage: s.AppImage,
		Steps:    s.Steps,
	}
	for i, job := range append([]TestJob{section}, s.Jobs...) {
		field := "tests." + kind
		if i > 0 {
			field = fmt.Sprintf("%s.jobs[%d]", field, i-1)
			if !jobName.MatchString(job.Name) {
				return bad(field+".name", "must look like smoke-1")
			}
			job.Name = kind + "-" + job.Name
			if slices.ContainsFunc(r.Jobs, func(other TestJob) bool {
				return other.Name == job.Name
			}) {
				return bad(field+".name", "duplicate job name")
			}
			job.Runner = cmp.Or(job.Runner, section.Runner)
			job.Timeout = cmp.Or(job.Timeout, section.Timeout)
			if !job.Host && job.Image == "" && job.Stage == "" && !job.AppImage {
				job.Image, job.AppImage = section.Image, section.AppImage
			}
		}
		// GitHub-hosted runners stop any job after 360 minutes.
		if job.Timeout < 1 || job.Timeout > 360 {
			return bad(field+".timeout", "must be from 1 to 360 minutes")
		}
		for j, step := range job.Steps {
			if strings.TrimSpace(step) == "" {
				return bad(fmt.Sprintf("%s.steps[%d]", field, j), "empty step")
			}
		}
		if err := check(&job, field, bad); err != nil {
			return err
		}
		r.Jobs = append(r.Jobs, job)
	}
	return nil
}
func (r *Recipe) checkPre(job *TestJob, field string,
	bad func(field, why string) error) error {
	switch {
	case job.Host && (job.Image != "" || job.Stage != "" || job.AppImage):
		return bad(field+".host", "cannot be combined with image, stage or appimage")
	case job.AppImage:
		return bad(field+".appimage", "only a post job tests the AppImage")
	case job.Stage != "" && len(job.Steps) > 0:
		return bad(field+".steps", "needs either stage or steps")
	case job.Stage == "" && len(job.Steps) == 0:
		return bad(field, "needs either stage or steps")
	case job.Stage != "" && !stageName.MatchString(job.Stage):
		return bad(field+".stage", "must be a stage name")
	case job.Stage != "" && job.Image != "":
		return bad(field+".image", "only steps run in an image")
	case job.Stage != "" || job.Host:
		return nil
	case job.Image == "" || strings.ContainsAny(job.Image, " \t\r\n"):
		return bad(field+".image", "steps need the image they run in")
	case len(r.Upstream) == 0:
		return bad(field+".steps", "steps need an upstream to run over")
	}
	return nil
}
func (r *Recipe) checkPost(job *TestJob, field string,
	bad func(field, why string) error) error {
	switch {
	case job.Host:
		return bad(field+".host", "only a pre job selects the runner with host")
	case job.Stage != "":
		return bad(field+".stage", "only a pre job builds a stage")
	case len(job.Steps) == 0:
		return bad(field+".steps", "at least one required")
	case job.AppImage && job.Image != "":
		return bad(field+".image", "a job tests either an image or the AppImage")
	case job.AppImage && r.AppImage == nil:
		return bad(field+".appimage", "the recipe builds no AppImage")
	case job.AppImage:
		return nil
	case !*r.Container:
		return bad(field, "the images are not published because of container: false")
	}
	job.Image = cmp.Or(job.Image, r.Name)
	// The AppImage variant may drop an extra image; its test belongs to the other one.
	if job.Image != r.Name && !slices.Contains(r.published, job.Image) {
		return bad(field+".image", "must be an image of the recipe")
	}
	return nil
}
