package upstream

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/megalomania428/container-images/golang/internal/manifest"
)

func TestPatch(t *testing.T) {
	const file = "a\nb\nc\nd\ne\nf\ng\n"
	change := func(path, from, to string) string {
		return "--- a/" + path + "\n+++ b/" + path +
			"\n@@ -1,7 +1,7 @@\n a\n b\n c\n-" + from + "\n+" + to + "\n e\n f\n g\n"
	}
	first := change("one/file", "d", "D")
	tests := []struct {
		name    string
		patches map[string]string
		source  string
		strict  bool
		want    string
		fail    string
	}{
		{name: "by name from the common root", source: file, strict: true, want: "2",
			patches: map[string]string{
				"001.patch": first + change("two/file", "d", "2"),
				"002.patch": change("one/file", "D", "2"),
				"003.diff":  "broken", ".004.patch": "broken",
			}},
		{name: "fuzz", source: "X" + file[1:], want: "D",
			patches: map[string]string{"001.patch": first}},
		{name: "strict fuzz", source: "X" + file[1:], strict: true, want: "d",
			patches: map[string]string{"001.patch": first}, fail: "001.patch"},
		{name: "applied before", source: strings.Replace(file, "d", "D", 1), want: "D",
			patches: map[string]string{"001.patch": first}, fail: "001.patch"},
		{name: "no directory", source: file, want: "d", fail: "patches: "},
		{name: "no patches", source: file, want: "d", fail: "no *.patch in ",
			patches: map[string]string{"001.diff": first}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "sources", "app")
			files := map[string]string{"_shared/up/one/file": tt.source,
				"_shared/up/two/file": file}
			for name, content := range tt.patches {
				files["patches/"+name] = content
			}
			for name, content := range files {
				path := filepath.Join(source, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			err := Patch(t.Context(), root, &manifest.Recipe{Name: "app",
				Patches: &manifest.Patches{Dir: "patches", Target: "_shared/up",
					Strict: tt.strict}})
			if (err != nil) != (tt.fail != "") ||
				err != nil && !strings.Contains(err.Error(), tt.fail) {
				t.Fatalf("got %v, want %q", err, tt.fail)
			}
			data, err := os.ReadFile(filepath.Join(source, "_shared/up/one/file"))
			if err != nil {
				t.Fatal(err)
			}
			if line := strings.Split(string(data), "\n")[3]; line != tt.want {
				t.Fatalf("got %q, want %q", line, tt.want)
			}
		})
	}
	if err := Patch(t.Context(), t.TempDir(), &manifest.Recipe{Name: "app"}); err != nil {
		t.Fatal(err)
	}
}
