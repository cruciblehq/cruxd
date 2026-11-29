package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/spec/reference"
	"github.com/cruciblehq/spec/registry/cache"
	"github.com/cruciblehq/utils-go/archive"
)

func TestServiceImageName(t *testing.T) {
	if got := serviceImageName("api"); got != "crucible/service/api" {
		t.Errorf("serviceImageName() = %q, want %q", got, "crucible/service/api")
	}
}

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
	c := testClient(t, context.Background())
	c.cache = archives
	c.localResources = true

	if err := c.ImportPackage(context.Background(), manifest.BlueprintID{Name: "acme/shop", Version: "1.0.0"}, &buf); err != nil {
		t.Fatal(err)
	}
	if ok, err := archives.Has(expected.String()); err != nil || !ok {
		t.Errorf("cache has %q = %v, %v, want true", expected, ok, err)
	}
}

func TestImportPackage_LocalResourcesRefused(t *testing.T) {
	c := testClient(t, context.Background())
	err := c.ImportPackage(context.Background(), manifest.BlueprintID{Name: "acme/shop", Version: "1.0.0"}, bytes.NewReader(nil))
	if !errors.Is(err, agent.ErrLocalResource) {
		t.Errorf("ImportPackage() = %v, want %v", err, agent.ErrLocalResource)
	}
}

func TestServiceImage_LocalResourcesRefused(t *testing.T) {
	c := testClient(t, context.Background())
	err := c.serviceImage(context.Background(), "crux.acme.shop.1.0.0", "api", "file:///srv/api.tar.zst sha256:abc", launchToken{})
	if !errors.Is(err, agent.ErrLocalResource) {
		t.Errorf("serviceImage() = %v, want %v", err, agent.ErrLocalResource)
	}
}

func TestLaunchTokenSentToIssuer(t *testing.T) {
	token := launchToken{issuer: reference.MustParseRegistry("https://hub.example.com"), token: "secret"}
	got, err := token.Credential(context.Background(), reference.MustParseRegistry("https://HUB.example.com:443"))
	if err != nil || got != "secret" {
		t.Errorf("Credential(issuer) = %q, %v, want %q, nil", got, err, "secret")
	}
}

func TestLaunchTokenNotSentElsewhere(t *testing.T) {
	token := launchToken{issuer: reference.MustParseRegistry("https://hub.example.com"), token: "secret"}
	got, err := token.Credential(context.Background(), reference.MustParseRegistry("https://evil.example.com"))
	if err != nil || got != "" {
		t.Errorf("Credential(other registry) = %q, %v, want none", got, err)
	}
}
