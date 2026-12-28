package images

// cspell:ignore appimage pyenv

import (
	"os"
	"strings"
	"testing"
	"time"
)

// setEnv leaves only the given GANTRY_* variables.
func setEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "GANTRY_") {
			t.Setenv(name, "")
		}
	}
	for name, value := range env {
		t.Setenv(name, value)
	}
}
func TestTags(t *testing.T) {
	const date = "20261227"
	released := "r/a:latest r/a:006 r/a:20261227 r/a:006-20261227"
	dev := "r/a:latest r/a:999 r/a:20261227 r/a:999-20261227 r/a:dev.7.1"
	for _, tt := range []struct{ mode, version, build, push, test string }{
		{"", "006", released, "r/a:latest r/a:20261227 r/a:006 r/a:006-20261227",
			"r/a:006-20261227"},
		{"release", "006", released, "r/a:latest r/a:20261227 r/a:006 r/a:006-20261227",
			"r/a:006-20261227"},
		{"schedule", "006", released, "r/a:latest r/a:20261227 r/a:006 r/a:006-20261227",
			"r/a:006-20261227"},
		{"release", "999", "r/a:latest r/a:999 r/a:20261227 r/a:999-20261227",
			"r/a:999 r/a:999-20261227", "r/a:999-20261227"},
		{"dev", "006", dev, "r/a:999 r/a:999-20261227 r/a:dev.7.1", "r/a:dev.7.1"},
		{"skip", "006", dev, "", "localhost/a:local"},
	} {
		t.Run(tt.mode+tt.version, func(t *testing.T) {
			env := map[string]string{"GANTRY_REGISTRY": "r", "GANTRY_DATE": date}
			if tt.mode != "" {
				env["GANTRY_MODE"], env["GANTRY_VERSION_SUFFIX"] = tt.mode, "7.1"
			}
			setEnv(t, env)
			e, err := FromEnv()
			if err != nil {
				t.Fatal(err)
			}
			build := strings.Join(e.BuildTags("a", tt.version), " ")
			if build != "localhost/a:local "+tt.build {
				t.Errorf("build %s", build)
			}
			if push := strings.Join(e.PushTags("a", tt.version), " "); push != tt.push {
				t.Errorf("push %s", push)
			}
			if test := e.TestTag("a", tt.version); test != tt.test {
				t.Errorf("test %s", test)
			}
		})
	}
}
func TestFromEnv(t *testing.T) {
	setEnv(t, nil)
	before := time.Now().Format("20060102")
	e, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if e.Date != before && e.Date != time.Now().Format("20060102") {
		t.Errorf("date %s", e.Date)
	}
	e.Date = ""
	want := Env{DefaultBranch: "master", Registry: DefaultRegistry, PyenvVersion: "3.11.17"}
	if *e != want {
		t.Errorf("%+v", e)
	}
	mode := func(mode, suffix string) map[string]string {
		return map[string]string{"GANTRY_MODE": mode, "GANTRY_VERSION_SUFFIX": suffix}
	}
	for _, env := range []map[string]string{
		mode("dev", "0.1"), mode("skip", "01a.b-2"), mode("schedule", "10"),
		{"GANTRY_TARGET": "post-smoke_1"}, {"GANTRY_TARGET": "build"},
		{"GANTRY_DRY_RUN": "0", "GANTRY_APPIMAGE": "1"},
	} {
		setEnv(t, env)
		if _, err := FromEnv(); err != nil {
			t.Errorf("%v: %v", env, err)
		}
	}
	for _, tt := range []struct {
		name             string
		dryRun, appImage bool
	}{{"GANTRY_DRY_RUN", true, false}, {"GANTRY_APPIMAGE", false, true}} {
		setEnv(t, map[string]string{tt.name: "1"})
		e, err := FromEnv()
		if err != nil || e.DryRun != tt.dryRun || e.AppImage != tt.appImage {
			t.Errorf("%s: %+v, %v", tt.name, e, err)
		}
	}
	for _, env := range []map[string]string{
		mode("dev", ""), mode("", "1.2"), mode("draft", "1.2"), mode("dev", "1.02"),
		mode("dev", "00"), mode("dev", "1..2"), mode("dev", "1_2"), mode("dev", "1.2\n"),
		{"GANTRY_TARGET": "post-"}, {"GANTRY_TARGET": "tests"},
		{"GANTRY_DRY_RUN": "true"}, {"GANTRY_APPIMAGE": "yes"},
		{"GANTRY_DATE": "2026-12-27"}, {"GANTRY_DATE": "20261301"},
	} {
		setEnv(t, env)
		if e, err := FromEnv(); err == nil {
			t.Errorf("%v: accepted as %+v", env, e)
		}
	}
}
