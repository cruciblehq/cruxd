package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/reference"
	"github.com/cruciblehq/spec/registry/cache"
	"github.com/cruciblehq/utils-go/archive"
)

func TestImportPackage(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "image.tar"), []byte("image"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := archive.Write(&buf, src, "", archive.Zstd); err != nil {
		t.Fatal(err)
	}
	expected, err := reference.ComputeDigest(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	archives, err := cache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer archives.Close()
	c := testClient(t)
	c.cache = archives
	c.localResources = true

	digest, err := c.ImportPackage(context.Background(), &buf)
	if err != nil {
		t.Fatalf("ImportPackage() = %v", err)
	}
	if digest != expected.String() {
		t.Errorf("ImportPackage() = %q, want %q", digest, expected)
	}
	ok, err := archives.Has(expected.String())
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Errorf("cache has %q = false, want true", expected)
	}
}

func TestImportPackageRefusesLocalResources(t *testing.T) {
	c := testClient(t)
	_, err := c.ImportPackage(context.Background(), bytes.NewReader(nil))
	if !errors.Is(err, agent.ErrUnsupportedLocalResource) {
		t.Errorf("ImportPackage() = %v, want %v", err, agent.ErrUnsupportedLocalResource)
	}
}

func TestImportPackageClosed(t *testing.T) {
	c := testClient(t)
	c.closed.Store(true)
	_, err := c.ImportPackage(context.Background(), bytes.NewReader(nil))
	if !errors.Is(err, agent.ErrClosed) {
		t.Errorf("ImportPackage() = %v, want %v", err, agent.ErrClosed)
	}
}
