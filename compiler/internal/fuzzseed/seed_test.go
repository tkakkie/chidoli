package fuzzseed

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCollect(t *testing.T) {
	t.Run("programs", func(t *testing.T) {
		root := t.TempDir()
		files := []struct{ path, text string }{
			{"v0.0.6/z.chi", "last"},
			{"v0.0.6/a.chi", "shared"},
			{"v0.0.10/z.in", "input"},
			{"v0.0.10/modules/lib.chi/source.chi", "nested"},
			{"v0.0.10/a.chi", "shared"},
			{"v0.0.10/a.out", "ignored extension"},
			{"testdata/v0.0.7/a.chi", "outside a version"},
			{"root.chi", "root file"},
			{"0.0.7/a.chi", "missing v"},
			{"prefix-v0.0.7/a.chi", "extra prefix"},
			{"v0.0.7-extra/a.chi", "extra suffix"},
			{"v0x0x7/a.chi", "wrong separators"},
			{"v0.0.x/a.chi", "nondecimal component"},
		}
		for _, file := range files {
			path := filepath.Join(root, file.path)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(file.text), 0644); err != nil {
				t.Fatal(err)
			}
		}

		for _, tc := range []struct {
			name       string
			extensions []string
			want       []string
		}{
			{"chi_and_in", []string{".chi", ".in"}, []string{"shared", "nested", "input", "last"}},
			{"chi_only", []string{".chi"}, []string{"shared", "nested", "last"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := collect(root, tc.extensions)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.EqualFunc(got, tc.want, func(seed []byte, text string) bool {
					return string(seed) == text
				}) {
					t.Fatalf("seeds = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("no_versions", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "v0.0.7"), []byte("version-shaped file"), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := collect(root, []string{".chi"}); err == nil {
			t.Fatal("collect succeeded without a version directory")
		}
	})
}
