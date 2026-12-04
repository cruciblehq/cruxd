package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/containerd/v2/core/snapshots"
	"github.com/containerd/containerd/v2/pkg/identifiers"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/errdefs"

	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/crex"
)

// Returns the containerd namespace of blueprint id.
//
// The name is the agent's namespace and the blueprint joined by a dot, so it
// never equals the agent's namespace. Returns an error when the blueprint
// identifier is not valid or the name is not a valid containerd namespace.
func (c *Client) blueprintNamespace(id manifest.BlueprintID) (string, error) {
	if err := id.Validate(); err != nil {
		return "", err
	}
	ns := fmt.Sprintf("%s.%s", c.namespace, id)
	if err := identifiers.Validate(ns); err != nil {
		return "", crex.Wrapf(ErrBlueprint, err, "containerd namespace %q of blueprint %q is not valid", ns, id)
	}
	return ns, nil
}

// Clears the blueprint namespaces left from an earlier run.
//
// Namespaces in kept lose their containers, leases, and writable snapshots and
// keep their images. Every other blueprint namespace is removed.
func (c *Client) clearBlueprintNamespaces(ctx context.Context, kept map[string]bool) error {
	all, err := c.conn.NamespaceService().List(ctx)
	if err != nil {
		return crex.Wrap(ErrBlueprint, err)
	}
	prefix := fmt.Sprintf("%s.", c.namespace)
	for _, ns := range all {
		if !strings.HasPrefix(ns, prefix) {
			continue
		}
		if kept[ns] {
			err = c.removeContainers(namespaces.WithNamespace(ctx, ns))
		} else {
			err = c.removeBlueprintNamespace(ctx, ns)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Removes everything in blueprint namespace ns, then ns itself and its cgroup.
//
// Cleanup goes on when ctx ends.
func (c *Client) removeBlueprintNamespace(ctx context.Context, ns string) error {
	ctx = namespaces.WithNamespace(context.WithoutCancel(ctx), ns)
	if err := c.removeContainers(ctx); err != nil {
		return err
	}
	if err := c.removeImages(ctx); err != nil {
		return err
	}

	// Content still waiting for garbage collection keeps the namespace, and
	// the next Restore removes it.
	err := c.conn.NamespaceService().Delete(ctx, ns)
	if err != nil && !errdefs.IsNotFound(err) && !errdefs.IsFailedPrecondition(err) {
		return crex.Wrap(ErrBlueprint, err)
	}
	return removeCgroup(filepath.Join(cgroupRoot, ns))
}

// Removes every image in the namespace of ctx, waiting for the garbage
// collector to release its content.
func (c *Client) removeImages(ctx context.Context) error {
	is := c.conn.ImageService()
	imgs, err := is.List(ctx)
	if err != nil {
		return crex.Wrap(ErrContainer, err)
	}
	for _, img := range imgs {
		if err := is.Delete(ctx, img.Name, images.SynchronousDelete()); err != nil && !errdefs.IsNotFound(err) {
			return crex.Wrap(ErrContainer, err)
		}
	}
	return nil
}

// Removes every container, writable snapshot, and lease in the namespace of
// ctx, killing started tasks.
func (c *Client) removeContainers(ctx context.Context) error {
	if err := c.removeContainerRecords(ctx); err != nil {
		return err
	}
	if err := c.removeLeases(ctx); err != nil {
		return err
	}
	return c.removeWritableSnapshots(ctx)
}

// Kills the task of every container in the namespace of ctx and removes the
// container record.
func (c *Client) removeContainerRecords(ctx context.Context) error {
	ctrs, err := c.conn.Containers(ctx)
	if err != nil {
		return crex.Wrap(ErrContainer, err)
	}
	for _, ctr := range ctrs {
		if task, err := ctr.Task(ctx, nil); err == nil {
			if _, err := task.Delete(ctx, containerd.WithProcessKill); err != nil {
				return crex.Wrap(ErrContainer, err)
			}
		}
		if err := ctr.Delete(ctx); err != nil {
			return crex.Wrap(ErrContainer, err)
		}
	}
	return nil
}

// Removes every lease in the namespace of ctx.
func (c *Client) removeLeases(ctx context.Context) error {
	ls := c.conn.LeasesService()
	all, err := ls.List(ctx)
	if err != nil {
		return crex.Wrap(ErrContainer, err)
	}
	for _, l := range all {
		if err := ls.Delete(ctx, l); err != nil {
			return crex.Wrap(ErrContainer, err)
		}
	}
	return nil
}

// Removes every active (writable) snapshot in the namespace of ctx.
func (c *Client) removeWritableSnapshots(ctx context.Context) error {
	sn := c.conn.SnapshotService(overlayfsSnapshotter)
	var active []string
	err := sn.Walk(ctx, func(_ context.Context, info snapshots.Info) error {
		if info.Kind == snapshots.KindActive {
			active = append(active, info.Name)
		}
		return nil
	})
	if err != nil {
		return crex.Wrap(ErrContainer, err)
	}
	for _, name := range active {
		if err := sn.Remove(ctx, name); err != nil {
			return crex.Wrap(ErrContainer, err)
		}
	}
	return nil
}
