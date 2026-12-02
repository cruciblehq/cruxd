package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
)

func TestServiceImageRefusesLocalResources(t *testing.T) {
	c := testClient(t)
	b := &blueprint{namespace: "crux.acme.shop.1.2.3", images: make(map[string]agent.ImageID)}
	s := manifest.Ref{ID: "api", Ref: "file:///srv/api.tar.zst sha256:abc"}
	if err := c.serviceImage(context.Background(), b, s, pullToken{}); !errors.Is(err, agent.ErrUnsupportedLocalResource) {
		t.Errorf("serviceImage() = %v, want %v", err, agent.ErrUnsupportedLocalResource)
	}
}
