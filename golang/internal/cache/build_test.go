package cache

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuild(t *testing.T) {
	const repo = "127.0.0.1:5000/team/gantry-cache-devel"
	const fragment = "0123456789abcdef"
	digest := strings.Repeat(fragment, 4)
	marker := `Error: failed pushing cache to {{{"127.0.0.1:5000" ` +
		`"team/gantry-cache-devel"} "` + digest + `"} %!q(bool=false)}: denied`
	const first = "<build><--layers><--no-cache><--cache-to><" + repo + ">" +
		"<--target><test><path with spaces>\n"
	const retry = "<build><--layers><--no-cache><--target><test><path with spaces>\n"
	tests := []struct {
		name, diagnostic, status, retryStatus string
		wantRetry, wantErr                    bool
	}{
		{"write denied", marker, "125", "0", true, false},
		{"long diagnostic", marker + strings.Repeat("x", 30000), "125", "0", true, false},
		{"ordinary failure", marker + "\nError: building at STEP", "125", "0", false, true},
		{"different status", marker, "17", "0", false, true},
		{"different destination", strings.Replace(marker, "devel", "release", 1),
			"125", "0", false, true},
		{"successful despite log", marker, "0", "0", false, false},
		{"retry failure", marker, "125", "9", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "podman")
			log := filepath.Join(dir, "calls")
			const podman = `#!/bin/sh
			printf '<%s>' "$@" >> "$CALLS"
			printf '\n' >> "$CALLS"
			if [ "$4" = '--cache-to' ]; then
				printf '%s' "$DIAGNOSTIC" >&2
				exit "$STATUS"
			fi
			exit "$RETRY_STATUS"
			`
			if err := os.WriteFile(path, []byte(podman), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("CALLS", log)
			t.Setenv("DIAGNOSTIC", tt.diagnostic)
			t.Setenv("STATUS", tt.status)
			t.Setenv("RETRY_STATUS", tt.retryStatus)
			args := []string{"build", "--layers", "--no-cache", "--cache-to", repo,
				"--target", "test", "path with spaces"}
			var stderr strings.Builder
			err := Build(t.Context(), dir, args, 3, &stderr)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Build() error = %v, want error %v", err, tt.wantErr)
			}
			if tt.wantErr && tt.wantRetry && !strings.Contains(err.Error(), "exit status 9") {
				t.Fatalf("Build() lost retry error: %v", err)
			}
			got, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			want := first
			if tt.wantRetry {
				want += retry
			}
			if string(got) != want || args[3] != "--cache-to" {
				t.Fatalf("got calls %q and argv %v, want calls %q", got, args, want)
			}
			if !strings.HasPrefix(stderr.String(), tt.diagnostic) ||
				strings.Contains(stderr.String(), "gantry: warning:") != tt.wantRetry {
				t.Fatal("original stderr or retry warning does not match")
			}
		})
	}
}
