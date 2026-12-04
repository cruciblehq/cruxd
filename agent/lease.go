package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/errdefs"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/crex"
)

// How often the agent looks for leases that went unused for [agent.LeaseIdleTimeout].
const leaseExpiryInterval = time.Minute

// The images and containers of one piece of work.
//
// A lease is in use while a request that names it, or one of its containers
// or images, is in progress.
type lease struct {
	containers map[agent.ContainerID]struct{} // Containers created into the lease.
	images     map[agent.ImageID]struct{}     // Images imported, committed, or used to create containers in the lease.
	inUse      int                            // Requests in progress that use the lease.
	lastUsed   time.Time                      // When the last request that used the lease ended.
}

// Creates a lease.
func (c *Client) CreateLease(_ context.Context) (agent.LeaseID, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	id := agent.LeaseID(rand.Text())
	c.mu.Lock()
	c.leases[id] = &lease{
		containers: make(map[agent.ContainerID]struct{}),
		images:     make(map[agent.ImageID]struct{}),
		lastUsed:   time.Now(),
	}
	c.mu.Unlock()
	return id, nil
}

// Removes the lease with its containers and images.
//
// Started containers are stopped first. An image that another lease also
// holds stays. Every container and image is attempted, and every failure is
// returned. Fails with an error wrapping [agent.ErrLeaseNotFound] when there
// is no such lease.
func (c *Client) RemoveLease(ctx context.Context, id agent.LeaseID) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctrs, imgs, err := c.detachLease(id)
	if err != nil {
		return err
	}
	var errs []error
	for _, ctr := range ctrs {
		errs = append(errs, discardContainer(ctx, ctr))
	}
	is := c.conn.ImageService()
	nsCtx := namespaces.WithNamespace(ctx, c.namespace)
	for _, img := range imgs {
		if err := is.Delete(nsCtx, string(img)); err != nil && !errdefs.IsNotFound(err) {
			errs = append(errs, crex.Wrap(ErrContainer, err))
		}
	}
	return errors.Join(errs...)
}

// Forgets the lease id with its containers, and returns them with the images
// of the lease that no other lease holds.
//
// Fails with an error wrapping [agent.ErrLeaseNotFound] when there is no such
// lease.
func (c *Client) detachLease(id agent.LeaseID) ([]*container, []agent.ImageID, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.leases[id]
	if !ok {
		return nil, nil, crex.Newf(agent.ErrLeaseNotFound, "lease %q is not on the instance", id)
	}
	delete(c.leases, id)
	ctrs := make([]*container, 0, len(l.containers))
	for cid := range l.containers {
		if ctr, ok := c.containers[cid]; ok {
			ctrs = append(ctrs, ctr)
			delete(c.containers, cid)
		}
	}
	var imgs []agent.ImageID
	for img := range l.images {
		if !c.imageHeld(img) {
			imgs = append(imgs, img)
		}
	}
	return ctrs, imgs, nil
}

// Stops ctr when it is started, then removes it.
func discardContainer(ctx context.Context, ctr *container) error {
	if err := ctr.stop(ctx); err != nil && !errors.Is(err, agent.ErrContainerNotStarted) {
		return err
	}
	return ctr.remove(ctx)
}

// Whether a lease holds the image. The caller holds c.mu.
func (c *Client) imageHeld(img agent.ImageID) bool {
	for _, l := range c.leases {
		if _, ok := l.images[img]; ok {
			return true
		}
	}
	return false
}

// Marks the lease id in use until the returned function is called.
//
// Fails with an error wrapping [agent.ErrLeaseNotFound] when there is no such
// lease.
func (c *Client) useLease(id agent.LeaseID) (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.leases[id]
	if !ok {
		return nil, crex.Newf(agent.ErrLeaseNotFound, "lease %q is not on the instance", id)
	}
	return c.use(l), nil
}

// Marks every lease that holds the image in use until the returned function
// is called.
func (c *Client) useImage(img agent.ImageID) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	var releases []func()
	for _, l := range c.leases {
		if _, ok := l.images[img]; ok {
			releases = append(releases, c.use(l))
		}
	}
	return func() {
		for _, release := range releases {
			release()
		}
	}
}

// Marks l in use until the returned function is called. The caller holds c.mu.
func (c *Client) use(l *lease) func() {
	l.inUse++
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		l.inUse--
		l.lastUsed = time.Now()
	}
}

// Adds the image to the images lease id holds, if the lease still exists.
func (c *Client) holdImage(id agent.LeaseID, img agent.ImageID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if l, ok := c.leases[id]; ok {
		l.images[img] = struct{}{}
	}
}

// Removes the leases that went unused for [agent.LeaseIdleTimeout], every
// [leaseExpiryInterval], until done is closed.
func (c *Client) expireLeases(done <-chan struct{}) {
	ticker := time.NewTicker(leaseExpiryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			for _, id := range c.idleLeases(time.Now()) {
				if err := c.RemoveLease(context.Background(), id); err != nil {
					slog.Error("idle lease was not removed", "lease", id, "error", err.Error())
					continue
				}
				slog.Info("idle lease removed", "lease", id)
			}
		}
	}
}

// Returns the leases not in use whose last use ended at least
// [agent.LeaseIdleTimeout] before now, in a stable order.
func (c *Client) idleLeases(now time.Time) []agent.LeaseID {
	c.mu.Lock()
	defer c.mu.Unlock()
	var idle []agent.LeaseID
	for id, l := range c.leases {
		if l.inUse == 0 && now.Sub(l.lastUsed) >= agent.LeaseIdleTimeout {
			idle = append(idle, id)
		}
	}
	slices.Sort(idle)
	return idle
}
