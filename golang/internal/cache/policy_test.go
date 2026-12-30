package cache

import (
	"slices"
	"testing"

	"github.com/megalomania428/container-images/golang/internal/images"
	"github.com/megalomania428/container-images/golang/internal/manifest"
)

func TestFlags(t *testing.T) {
	const registry = "registry.example.invalid/team"
	const prefix = registry + "/gantry-cache-v1/example/"
	const dev = prefix + "dev-15"
	const release = prefix + "release"
	const preOne = dev + "-pre-1"
	const preTwo = dev + "-pre-2"
	recipe := manifest.Recipe{Name: "example", Jobs: []manifest.TestJob{
		{Name: "pre", Stage: "first"},
		{Name: "pre-steps", Steps: []string{"check"}},
		{Name: "pre-other", Stage: "second"},
	}}
	devBuild := []string{"--layers", "--cache-from", preOne, "--cache-from", preTwo,
		"--cache-from", dev, "--cache-from", release, "--cache-to", dev,
		"--cache-ttl", "192h"}
	tests := []struct {
		name    string
		mode    images.Mode
		target  string
		attempt string
		id      string
		pre     bool
		want    []string
		wantErr bool
	}{
		{name: "manual", id: "15"},
		{name: "skip", mode: images.ModeSkip, id: "15"},
		{name: "local dev", mode: images.ModeDev},
		{name: "bad run ID", mode: images.ModeDev, id: "15.2", wantErr: true},
		{name: "release pre", mode: images.ModeRelease, pre: true},
		{name: "release build", mode: images.ModeRelease, id: "15.2",
			want: []string{"--layers", "--cache-from", release, "--cache-to", release,
				"--cache-ttl", "192h"}},
		{name: "scheduled pre", mode: images.ModeSchedule, pre: true,
			want: []string{"--no-cache"}},
		{name: "scheduled build", mode: images.ModeSchedule,
			want: []string{"--layers", "--no-cache", "--cache-to", release}},
		{name: "first pre writes alone", mode: images.ModeDev, target: "pre", id: "15",
			pre: true, want: []string{"--layers", "--no-cache", "--cache-to", preOne}},
		{name: "second pre writes alone", mode: images.ModeDev, target: "pre-other",
			id: "15", pre: true,
			want: []string{"--layers", "--no-cache", "--cache-to", preTwo}},
		{name: "steps do not write", mode: images.ModeDev, target: "pre-steps",
			id: "15", pre: true, wantErr: true},
		{name: "dev reads both parents", mode: images.ModeDev, id: "15",
			attempt: "1", want: devBuild},
		{name: "retry reads the original parents", mode: images.ModeDev, id: "15",
			attempt: "2", want: devBuild},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_RUN_ID", tt.id)
			t.Setenv("GITHUB_RUN_ATTEMPT", tt.attempt)
			env := images.Env{Registry: registry, Mode: tt.mode, Target: tt.target}
			got, err := Flags(&env, &recipe, tt.pre)
			if (err != nil) != tt.wantErr || !slices.Equal(got, tt.want) {
				t.Fatalf("Flags() = %v, %v; want %v, error: %v",
					got, err, tt.want, tt.wantErr)
			}
		})
	}
}
