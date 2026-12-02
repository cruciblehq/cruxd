package agent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveCgroupRemovesNestedDirectories(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blueprint")
	if err := os.MkdirAll(filepath.Join(dir, "s1", "worker"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := removeCgroup(dir); err != nil {
		t.Fatalf("removeCgroup() = %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat() = %v, want %v", err, os.ErrNotExist)
	}
}

func TestRemoveCgroupMissing(t *testing.T) {
	if err := removeCgroup(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Errorf("removeCgroup() = %v, want nil", err)
	}
}
