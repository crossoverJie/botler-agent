package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStageCopiesNativeLibrary(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "cache", "libghostty-vt.dylib")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("library"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "bin")
	if err := stage(source, out); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, "libghostty-vt.dylib"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "library" {
		t.Fatalf("staged data = %q", got)
	}
}
