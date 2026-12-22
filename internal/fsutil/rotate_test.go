package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRotatingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(path, []byte("old-"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := OpenRotating(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"12345", "abcdef", "ghijkl"} {
		if _, err := r.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{path: "ghijkl", path + ".1": "abcdef"} {
		if got, _ := os.ReadFile(file); string(got) != want {
			t.Errorf("%s = %q, want %q", filepath.Base(file), got, want)
		}
	}
	if _, err := r.Write([]byte("x")); err == nil {
		t.Error("write after close must fail")
	}
}
