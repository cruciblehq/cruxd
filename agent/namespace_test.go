package agent

import (
	"errors"
	"testing"

	"github.com/cruciblehq/spec/manifest"
)

func TestBlueprintNamespace(t *testing.T) {
	c := testClient(t)
	ns, err := c.blueprintNamespace(manifest.BlueprintID{Name: "acme/shop", Version: "1.2.3"})
	if err != nil {
		t.Fatalf("blueprintNamespace() = %v", err)
	}
	if ns != "crux.acme.shop.1.2.3" {
		t.Errorf("blueprintNamespace() = %q, want %q", ns, "crux.acme.shop.1.2.3")
	}
}

func TestBlueprintNamespacePrerelease(t *testing.T) {
	c := testClient(t)
	ns, err := c.blueprintNamespace(manifest.BlueprintID{Name: "acme/api", Version: "1.2.3-rc.1"})
	if err != nil {
		t.Fatalf("blueprintNamespace() = %v", err)
	}
	if ns != "crux.acme.api.1.2.3-rc.1" {
		t.Errorf("blueprintNamespace() = %q, want %q", ns, "crux.acme.api.1.2.3-rc.1")
	}
}

func TestBlueprintNamespaceRejectsInvalidBlueprint(t *testing.T) {
	c := testClient(t)
	_, err := c.blueprintNamespace(manifest.BlueprintID{Name: "../escape", Version: "1.0.0"})
	if !errors.Is(err, manifest.ErrInvalidBlueprintID) {
		t.Errorf("blueprintNamespace() = %v, want %v", err, manifest.ErrInvalidBlueprintID)
	}
}

func TestBlueprintNamespaceRejectsLongName(t *testing.T) {
	c := testClient(t)
	c.namespace = "a-namespace-long-enough-to-push-the-joined-name-past-the-limit"
	_, err := c.blueprintNamespace(manifest.BlueprintID{Name: "acme/a123456789b123456789c123456789", Version: "1.0.0"})
	if !errors.Is(err, ErrBlueprint) {
		t.Errorf("blueprintNamespace() = %v, want %v", err, ErrBlueprint)
	}
}
