package cache

import (
	"slices"
	"testing"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
)

func TestFlags(t *testing.T) {
	const registry = "registry.example.invalid/team"
	const dev = registry + "/gantry-cache-devel"
	const release = registry + "/gantry-cache-release"
	devPre := []string{"--layers", "--no-cache", "--cache-to", dev}
	devBuild := []string{"--layers", "--cache-from", dev, "--cache-from", release,
		"--cache-to", dev, "--cache-ttl", "192h"}
	tests := []struct {
		name    string
		mode    images.Mode
		target  string
		ci      string
		pre     bool
		want    []string
		wantErr bool
	}{
		{name: "manual", ci: "true"},
		{name: "skip", mode: images.ModeSkip, ci: "true"},
		{name: "local dev", mode: images.ModeDev},
		{name: "local dev pre", mode: images.ModeDev, pre: true},
		{name: "not the CI signal", mode: images.ModeDev, ci: "TRUE"},
		{name: "release pre", mode: images.ModeRelease, pre: true},
		{name: "release build", mode: images.ModeRelease,
			want: []string{"--layers", "--cache-from", release, "--cache-to", release,
				"--cache-ttl", "192h"}},
		{name: "scheduled pre", mode: images.ModeSchedule, pre: true,
			want: []string{"--no-cache"}},
		{name: "scheduled build", mode: images.ModeSchedule,
			want: []string{"--layers", "--no-cache", "--cache-to", release}},
		{name: "first pre writes devel", mode: images.ModeDev, target: "pre", ci: "true",
			pre: true, want: devPre},
		{name: "second pre writes devel", mode: images.ModeDev, target: "pre-other",
			ci: "true", pre: true, want: devPre},
		{name: "steps do not write", mode: images.ModeDev, target: "pre-steps",
			ci: "true", pre: true, wantErr: true},
		{name: "dev reads devel before release", mode: images.ModeDev, ci: "true",
			want: devBuild},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_ACTIONS", tt.ci)
			for _, name := range []string{"example", "other"} {
				recipe := manifest.Recipe{Name: name, Jobs: []manifest.TestJob{
					{Name: "pre", Stage: "first"},
					{Name: "pre-steps", Steps: []string{"check"}},
					{Name: "pre-other", Stage: "second"},
				}}
				env := images.Env{Registry: registry + "/", Mode: tt.mode, Target: tt.target}
				got, err := Flags(&env, &recipe, tt.pre)
				if (err != nil) != tt.wantErr || !slices.Equal(got, tt.want) {
					t.Fatalf("%s: Flags() = %v, %v; want %v, error: %v",
						name, got, err, tt.want, tt.wantErr)
				}
			}
		})
	}
}
