package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/retry"
)

func testClient(t *testing.T) *Client {
	t.Helper()
	restarts, err := retry.NewConstant(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return &Client{
		namespace:    DefaultNamespace,
		blueprintDir: t.TempDir(),
		restarts:     restarts,
		leases:       make(map[agent.LeaseID]*lease),
		containers:   make(map[agent.ContainerID]*container),
		blueprints:   make(map[manifest.BlueprintID]*blueprint),
	}
}

func TestCheckOpen(t *testing.T) {
	c := testClient(t)
	if err := c.checkOpen(); err != nil {
		t.Errorf("checkOpen() = %v, want nil", err)
	}
}

func TestCheckOpenClosed(t *testing.T) {
	c := testClient(t)
	c.closed.Store(true)
	if err := c.checkOpen(); !errors.Is(err, agent.ErrClosed) {
		t.Errorf("checkOpen() = %v, want %v", err, agent.ErrClosed)
	}
}

func TestCloseClosed(t *testing.T) {
	c := testClient(t)
	c.closed.Store(true)
	if err := c.Close(); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}
}

func TestHealthClosed(t *testing.T) {
	c := testClient(t)
	c.closed.Store(true)
	if err := c.Health(context.Background()); !errors.Is(err, agent.ErrClosed) {
		t.Errorf("Health() = %v, want %v", err, agent.ErrClosed)
	}
}
