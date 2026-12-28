// Package release publishes AppImages to GitHub releases and tests them from there.
package release

// cspell:ignore appimage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	ci "github.com/megalomania428/go-lib-ci"
)

const draftTag = "v999"

var (
	newGitHubClient = ci.NewGitHubClient
	repoPart        = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	positive        = regexp.MustCompile(`^[1-9][0-9]*$`)
)

// Event is the release that the GitHub event of a run publishes to.
type Event struct {
	Tag   string
	Draft bool
	Name  string
	Body  string
	// trigger is GITHUB_EVENT_NAME, which a dry run prints.
	trigger string
}

// EventFromEnv chooses the release by the event and not by the mode of the run.
func EventFromEnv() (Event, error) {
	trigger, ref := os.Getenv("GITHUB_EVENT_NAME"), os.Getenv("GITHUB_REF")
	tag, isTag := strings.CutPrefix(ref, "refs/tags/")
	switch {
	case trigger == "pull_request" || trigger == "schedule" ||
		trigger == "push" && ref == "refs/heads/master":
		branch := cmp.Or(os.Getenv("GITHUB_HEAD_REF"), os.Getenv("GITHUB_REF_NAME"))
		if branch == "" {
			return Event{}, errors.New("a draft needs GITHUB_HEAD_REF or GITHUB_REF_NAME")
		}
		name := "branch [" + branch + "] of AppImage binaries"
		return Event{Tag: draftTag, Draft: true, Name: name,
			Body: name + " from recent commit by GitHub actions", trigger: trigger}, nil
	case trigger == "push" && isTag && tag != "":
		return Event{Tag: tag, Name: "AppImage [v" + tag + "] binaries",
			Body: "version [" + tag + "] of AppImage binaries", trigger: trigger}, nil
	}
	return Event{}, fmt.Errorf("no release for GITHUB_EVENT_NAME=%q GITHUB_REF=%q",
		trigger, ref)
}

// Publisher works with the releases of one repository; in a dry run it only prints.
type Publisher struct {
	repo   string
	dry    bool
	log    io.Writer
	token  string
	client *ci.GitHubClient
}

// NewPublisher needs GH_TOKEN, except in a dry run, which makes no client at all.
func NewPublisher(repo string, dryRun bool, log io.Writer) (*Publisher, error) {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || slices.ContainsFunc(parts, func(part string) bool {
		return !repoPart.MatchString(part) || part == "." || part == ".."
	}) {
		return nil, fmt.Errorf("GITHUB_REPOSITORY %q: expected owner/name", repo)
	}
	p := &Publisher{repo: repo, dry: dryRun, log: log}
	if dryRun {
		return p, nil
	}
	p.token = strings.TrimSpace(os.Getenv("GH_TOKEN"))
	if p.token == "" {
		return nil, errors.New("GH_TOKEN is required")
	}
	// The SDK quotes replies of GitHub in its messages, which may echo the token.
	client, err := newGitHubClient(ci.WithGitHubRepo(repo), ci.WithGitHubToken(p.token),
		ci.WithGitHubStderr(io.Discard))
	if err != nil {
		return nil, p.fail("GitHub client of "+repo, err)
	}
	p.client = client
	return p, nil
}

// Ensure creates or updates the release and returns its ID, none in a dry run.
func (p *Publisher) Ensure(ctx context.Context, event Event) (int64, error) {
	if p.dry {
		err := p.printf("ensure release event=%s repo=%s tag=%s draft=%t name=%q body=%q",
			event.trigger, p.repo, event.Tag, event.Draft, event.Name, event.Body)
		if err != nil {
			err = fmt.Errorf("print ensure release %s of %s: %w", event.Tag, p.repo, err)
		}
		return 0, err
	}
	action := "ensure release " + event.Tag + " of " + p.repo
	release, err := p.client.EnsureRelease(ctx, ci.WithReleaseTag(event.Tag),
		ci.WithReleaseDraft(event.Draft), ci.WithReleaseName(event.Name),
		ci.WithReleaseBody(event.Body))
	if err != nil {
		return 0, p.fail(action, err)
	}
	if release.ID <= 0 {
		return 0, fmt.Errorf("%s: GitHub returned release ID %d", action, release.ID)
	}
	return release.ID, nil
}

// IDFromEnv reads the outputs of ensure-release. Only a dry run may lack them, and it
// gets the ID 0 then.
func IDFromEnv(repo string, dryRun bool) (int64, error) {
	from := os.Getenv("GANTRY_RELEASE_REPO")
	if from != "" && from != repo || from == "" && !dryRun {
		return 0, fmt.Errorf("GANTRY_RELEASE_REPO %q is not GITHUB_REPOSITORY %q",
			from, repo)
	}
	value := os.Getenv("GANTRY_RELEASE_ID")
	if value == "" && dryRun {
		return 0, nil
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || !positive.MatchString(value) {
		return 0, fmt.Errorf("GANTRY_RELEASE_ID %q: expected a positive decimal number",
			value)
	}
	return id, nil
}

func (p *Publisher) printf(format string, args ...any) error {
	_, err := fmt.Fprintf(p.log, "dry-run: "+format+"\n", args...)
	return err
}

// fail keeps the operation in the error and hides the token.
func (p *Publisher) fail(action string, err error) error {
	return fmt.Errorf("%s: %s", action, strings.ReplaceAll(err.Error(), p.token, "***"))
}

// releaseLabel names a release in a dry run, which may not know the ID.
func releaseLabel(id int64) string {
	if id == 0 {
		return "<release-id>"
	}
	return strconv.FormatInt(id, 10)
}
