package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cruciblehq/spec/agent"
)

func TestCreateLease(t *testing.T) {
	c := testClient(t)

	id, err := c.CreateLease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.leases[id]; !ok {
		t.Errorf("leases has no %q after CreateLease", id)
	}
}

func TestCreateLeaseClosed(t *testing.T) {
	c := testClient(t)
	c.closed.Store(true)
	if _, err := c.CreateLease(context.Background()); !errors.Is(err, agent.ErrClosed) {
		t.Errorf("CreateLease() = %v, want %v", err, agent.ErrClosed)
	}
}

func TestRemoveLeaseNotFound(t *testing.T) {
	c := testClient(t)
	if err := c.RemoveLease(context.Background(), "missing"); !errors.Is(err, agent.ErrLeaseNotFound) {
		t.Errorf("RemoveLease() = %v, want %v", err, agent.ErrLeaseNotFound)
	}
}

func TestDetachLeaseKeepsSharedImages(t *testing.T) {
	c := testClient(t)
	id := addContainer(t, c, false)
	removed := c.containers[id].lease
	other, err := c.CreateLease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c.holdImage(removed, "sha256:own")
	c.holdImage(removed, "sha256:shared")
	c.holdImage(other, "sha256:shared")

	ctrs, imgs, err := c.detachLease(removed)
	if err != nil {
		t.Fatalf("detachLease() = %v, want nil", err)
	}

	if len(ctrs) != 1 || ctrs[0].id != id {
		t.Errorf("containers = %v, want [%s]", ctrs, id)
	}
	if len(imgs) != 1 || imgs[0] != "sha256:own" {
		t.Errorf("images = %v, want [sha256:own]", imgs)
	}
	if _, ok := c.leases[removed]; ok {
		t.Error("lease still known after detachLease")
	}
	if _, ok := c.containers[id]; ok {
		t.Error("container still known after detachLease")
	}
}

func TestImportImageLeaseNotFound(t *testing.T) {
	c := testClient(t)
	if _, err := c.ImportImage(context.Background(), "missing", nil); !errors.Is(err, agent.ErrLeaseNotFound) {
		t.Errorf("ImportImage() = %v, want %v", err, agent.ErrLeaseNotFound)
	}
}

func TestImageHeld(t *testing.T) {
	c := testClient(t)
	id, err := c.CreateLease(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	c.holdImage(id, "sha256:a")

	if !c.imageHeld("sha256:a") {
		t.Error("imageHeld(sha256:a) = false, want true")
	}
	if c.imageHeld("sha256:b") {
		t.Error("imageHeld(sha256:b) = true, want false")
	}
}

func TestUseImageMarksHoldingLeases(t *testing.T) {
	c := testClient(t)
	id, err := c.CreateLease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c.holdImage(id, "sha256:a")

	release := c.useImage("sha256:a")
	if c.leases[id].inUse != 1 {
		t.Errorf("inUse = %d while the image is used, want 1", c.leases[id].inUse)
	}
	release()
	if c.leases[id].inUse != 0 {
		t.Errorf("inUse = %d after release, want 0", c.leases[id].inUse)
	}
}

func TestIdleLeases(t *testing.T) {
	c := testClient(t)
	idle, err := c.CreateLease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	busy, err := c.CreateLease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateLease(context.Background()); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-agent.LeaseIdleTimeout)
	c.leases[idle].lastUsed = past
	c.leases[busy].lastUsed = past
	c.leases[busy].inUse = 1

	got := c.idleLeases(time.Now())

	if len(got) != 1 || got[0] != idle {
		t.Errorf("idleLeases() = %v, want [%s]", got, idle)
	}
}
