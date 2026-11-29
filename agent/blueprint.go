package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/containerd/v2/pkg/identifiers"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/errdefs"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/codec"
	"github.com/cruciblehq/utils-go/crex"
	"github.com/cruciblehq/utils-go/retry"
)

// Restart delays of a worker that exits.
const (
	minRestartDelay = time.Second // Delay before restarting a worker that exits for the first time.
	maxRestartDelay = time.Minute // Longest delay before restarting a worker.
	restartReset    = time.Minute // Run time after which the delay starts over.
)

// Mount point of the unified cgroup hierarchy on the instance.
const cgroupRoot = "/sys/fs/cgroup"

// One version of a blueprint on the instance and the workers that run it.
//
// The blueprint's images and containers live in its own containerd namespace,
// and its cgroup holds one cgroup per slice, which holds the cgroups of the
// workers placed in it. Each worker is supervised by its own goroutine, which
// runs under ctx and is tracked by done.
type blueprint struct {
	request   agent.ApplyRequest // Request the client applied, without its token.
	namespace string             // Containerd namespace of the blueprint.
	replicas  []*replica         // Replicas, ordered by slice ID.
	ctx       context.Context    // Context the supervisors run under; ended by cancel.
	cancel    context.CancelFunc // Ends ctx.
	done      sync.WaitGroup     // Tracks the supervisors.
}

// One replica of a blueprint.
type replica struct {
	desc    manifest.Replica // Replica as the request describes it.
	slice   string           // ID of the slice the replica runs in.
	cgroup  string           // Cgroup path of the replica's slice, relative to the cgroup root.
	workers []*worker        // Workers in the order the replica declares them.
}

// One worker of a replica and the container it currently runs in.
//
// ctr, started, and delays belong to whoever starts and stops the worker: the
// supervisor while it runs, and the caller that applies or destroys the
// blueprint otherwise. mu protects running and restarts, which are read from
// outside.
type worker struct {
	desc     manifest.Worker   // Worker as the request describes it.
	image    agent.ImageID     // Image of the worker's service in the blueprint's store.
	opts     agent.ExecOptions // Container spec and environment of the main process.
	delays   *retry.Backoff    // Delays before restarts.
	ctr      *Container        // Container the worker runs in; nil when it has none.
	started  time.Time         // When the current container started.
	mu       sync.Mutex        // Protects running and restarts.
	running  bool              // Whether the worker's main process is running.
	restarts int               // Times the worker was restarted since the blueprint started.
}

// Runs the slices of a version of a blueprint on the instance.
//
// The image of each service is put in the blueprint's store ([Client.serviceImage]),
// and each must have an entrypoint or a command. The request is recorded,
// without its token, before its workers start so [Client.Restore] runs it
// again after a restart. When a worker fails to start, the blueprint is
// destroyed and the error returned. Applying the same request again does
// nothing, and applying a different one for a blueprint the instance runs
// fails with an error tagged [agent.ErrBlueprintChanged].
func (c *Client) Apply(ctx context.Context, req agent.ApplyRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	issuer, err := req.Issuer()
	if err != nil {
		return err
	}
	token := launchToken{issuer: issuer, token: req.Token}
	req.Token = ""
	req.TokenRegistry = ""

	c.blueprintOps.Lock()
	defer c.blueprintOps.Unlock()

	if b, ok := c.lookup(req.Blueprint); ok {
		same, err := sameRequest(b.request, req)
		if err != nil {
			return err
		}
		if !same {
			return crex.Tag(crex.Newf(ErrBlueprint, "blueprint %q already runs on the instance with different slices", req.Blueprint), agent.ErrBlueprintChanged)
		}
		return nil
	}

	b, err := c.newBlueprint(req)
	if err != nil {
		return err
	}
	for _, s := range req.Services {
		if err := c.serviceImage(ctx, b.namespace, s.ID, s.Ref, token); err != nil {
			return err
		}
	}
	if err := writeBlueprintRecord(c.blueprintDir, req); err != nil {
		return err
	}
	for _, rp := range b.replicas {
		for _, w := range rp.workers {
			if err := c.startWorker(ctx, b, rp, w); err != nil {
				_ = c.destroyBlueprint(ctx, b)
				return err
			}
		}
	}
	c.supervise(b)
	return nil
}

// Runs again every blueprint whose record is in the blueprint directory.
//
// Must run once when the agent starts, before any other blueprint operation.
// Containers, leases, and writable snapshots left in the namespace of each
// recorded blueprint are removed first, so every worker starts from its image
// with a fresh writable layer. Blueprint namespaces with no record are removed.
// An image missing from a blueprint's store is pulled again without a token. A
// worker that fails to start is retried like one that exits.
func (c *Client) Restore(ctx context.Context) error {
	c.blueprintOps.Lock()
	defer c.blueprintOps.Unlock()

	records, err := readBlueprintRecords(c.blueprintDir)
	if err != nil {
		return err
	}
	restored := make([]*blueprint, 0, len(records))
	kept := make(map[string]bool, len(records))
	for _, req := range records {
		b, err := c.newBlueprint(req)
		if err != nil {
			return err
		}
		restored = append(restored, b)
		kept[b.namespace] = true
	}
	if err := c.clearBlueprintNamespaces(ctx, kept); err != nil {
		return err
	}

	for _, b := range restored {
		for _, s := range b.request.Services {
			if err := c.serviceImage(ctx, b.namespace, s.ID, s.Ref, launchToken{}); err != nil {
				slog.Error("image of restored service is missing", "blueprint", b.request.Blueprint, "service", s.ID, "error", err)
			}
		}
		for _, rp := range b.replicas {
			for _, w := range rp.workers {
				if err := c.startWorker(ctx, b, rp, w); err != nil {
					slog.Error("worker of restored blueprint did not start", "blueprint", b.request.Blueprint, "service", rp.desc.Service, "replica", rp.desc.ID, "worker", w.desc.Name, "error", err)
				}
			}
		}
		c.supervise(b)
	}
	return nil
}

// Returns the state of blueprint id on the instance.
//
// Returns an error tagged [agent.ErrNotFound] when the instance does not run
// the blueprint.
func (c *Client) InspectBlueprint(_ context.Context, id manifest.BlueprintID) (agent.BlueprintStatus, error) {
	b, ok := c.lookup(id)
	if !ok {
		return agent.BlueprintStatus{}, crex.Tag(crex.Newf(ErrBlueprint, "blueprint %q does not run on the instance", id), agent.ErrNotFound)
	}
	return b.status(), nil
}

// Returns the blueprints the instance runs, ordered by name and version.
func (c *Client) ListBlueprints(_ context.Context) ([]manifest.BlueprintID, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]manifest.BlueprintID, 0, len(c.blueprints))
	for id := range c.blueprints {
		out = append(out, id)
	}
	slices.SortFunc(out, manifest.BlueprintID.Compare)
	return out, nil
}

// Destroys everything blueprint id has on the instance.
//
// Stops its workers, then removes its record, its namespace with its images,
// and its cgroups. Succeeds when the instance does not run the blueprint, and
// then still removes the blueprint's namespace, which may hold images imported
// before an apply.
func (c *Client) DestroyBlueprint(ctx context.Context, id manifest.BlueprintID) error {
	ns, err := c.blueprintNamespace(id)
	if err != nil {
		return err
	}

	c.blueprintOps.Lock()
	defer c.blueprintOps.Unlock()

	if b, ok := c.lookup(id); ok {
		return c.destroyBlueprint(ctx, b)
	}
	return c.removeBlueprintNamespace(ctx, ns)
}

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

// Returns the blueprint described by req, with its workers not started.
//
// Replicas are ordered by slice ID. The blueprint's context derives from the
// client's, so [Client.Close] ends it.
func (c *Client) newBlueprint(req agent.ApplyRequest) (*blueprint, error) {
	ns, err := c.blueprintNamespace(req.Blueprint)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(c.ctx)
	b := &blueprint{
		request:   req,
		namespace: ns,
		ctx:       ctx,
		cancel:    cancel,
	}
	for _, id := range slices.Sorted(maps.Keys(req.Slices)) {
		for _, desc := range req.Slices[id].Replicas {
			rp := &replica{desc: desc, slice: id, cgroup: path.Join("/", ns, id)}
			env := req.Environments[desc.Environment].Variables
			for _, w := range desc.Workers {
				delays, err := retry.NewBackoff(c.restarts, restartReset)
				if err != nil {
					cancel()
					return nil, err
				}
				rp.workers = append(rp.workers, &worker{
					desc:   w,
					image:  serviceImageName(desc.Service),
					opts:   agent.ExecOptions{OCI: w.Spec.OCI, Env: env, HostNetwork: true},
					delays: delays,
				})
			}
			b.replicas = append(b.replicas, rp)
		}
	}
	return b, nil
}

// Starts w in a fresh container inside the cgroup of the slice of rp.
//
// Workers use the host network until slices get a network of their own.
func (c *Client) startWorker(ctx context.Context, b *blueprint, rp *replica, w *worker) error {
	ctr, err := c.load(ctx, b.namespace, rp.cgroup, w.image, w.opts)
	if err != nil {
		return crex.Wrapf(ErrBlueprint, err, "worker %q of replica %q of service %q cannot be created", w.desc.Name, rp.desc.ID, rp.desc.Service)
	}
	if err := ctr.Start(ctx); err != nil {
		_ = ctr.Destroy(context.WithoutCancel(ctx))
		return crex.Wrapf(ErrBlueprint, err, "worker %q of replica %q of service %q cannot be started", w.desc.Name, rp.desc.ID, rp.desc.Service)
	}
	w.ctr = ctr
	w.started = time.Now()
	w.mu.Lock()
	w.running = true
	w.mu.Unlock()
	return nil
}

// Destroys the container of w, if it has one.
func (c *Client) discardWorker(ctx context.Context, w *worker) error {
	if w.ctr == nil {
		return nil
	}
	w.mu.Lock()
	w.running = false
	w.mu.Unlock()
	err := w.ctr.Destroy(ctx)
	w.ctr = nil
	return err
}

// Registers b and starts supervising each of its workers.
func (c *Client) supervise(b *blueprint) {
	c.mu.Lock()
	c.blueprints[b.request.Blueprint] = b
	c.mu.Unlock()
	for _, rp := range b.replicas {
		for _, w := range rp.workers {
			b.done.Go(func() {
				c.superviseWorker(b, rp, w)
			})
		}
	}
}

// Restarts w in a fresh container each time it exits, until the blueprint's
// context ends.
//
// The delay before each restart comes from the worker's backoff, fed with how
// long the worker ran. A worker without a container, because it failed to
// start, is started after the next delay. The last container is left to
// whoever ended the context.
func (c *Client) superviseWorker(b *blueprint, rp *replica, w *worker) {
	cleanup := context.WithoutCancel(b.ctx)
	for {
		var ran time.Duration
		if w.ctr != nil {
			select {
			case <-b.ctx.Done():
				return
			case <-w.ctr.exitCh:
			}
			ran = time.Since(w.started)
			if err := c.discardWorker(cleanup, w); err != nil {
				slog.Error("container of exited worker was not removed", "blueprint", b.request.Blueprint, "service", rp.desc.Service, "worker", w.desc.Name, "error", err)
			}
		}
		if !sleep(b.ctx, w.delays.Next(ran)) {
			return
		}
		if err := c.startWorker(b.ctx, b, rp, w); err != nil {
			slog.Error("worker did not restart", "blueprint", b.request.Blueprint, "service", rp.desc.Service, "worker", w.desc.Name, "error", err)
			continue
		}
		w.mu.Lock()
		w.restarts++
		w.mu.Unlock()
	}
}

// Stops supervising b, removes its record, and destroys its workers, its
// namespace, and its cgroups.
//
// The record goes first, so a blueprint whose containers fail to go away is
// not run again by [Client.Restore], which removes them instead. Cleanup goes
// on when ctx ends.
func (c *Client) destroyBlueprint(ctx context.Context, b *blueprint) error {
	if err := removeBlueprintRecord(c.blueprintDir, b.request.Blueprint); err != nil {
		return err
	}
	b.cancel()
	b.done.Wait()

	c.mu.Lock()
	delete(c.blueprints, b.request.Blueprint)
	c.mu.Unlock()

	ctx = context.WithoutCancel(ctx)
	for _, rp := range b.replicas {
		for _, w := range rp.workers {
			if err := c.discardWorker(ctx, w); err != nil {
				return err
			}
		}
	}
	return c.removeBlueprintNamespace(ctx, b.namespace)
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
			err = c.pruneNamespace(namespaces.WithNamespace(ctx, ns))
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
	if err := c.pruneNamespace(ctx); err != nil {
		return err
	}
	is := c.conn.ImageService()
	imgs, err := is.List(ctx)
	if err != nil {
		return crex.Wrap(ErrBlueprint, err)
	}
	for _, img := range imgs {
		if err := is.Delete(ctx, img.Name, images.SynchronousDelete()); err != nil && !errdefs.IsNotFound(err) {
			return crex.Wrap(ErrBlueprint, err)
		}
	}

	// Content still waiting for garbage collection keeps the namespace, and
	// the next Restore removes it.
	err = c.conn.NamespaceService().Delete(ctx, ns)
	if err != nil && !errdefs.IsNotFound(err) && !errdefs.IsFailedPrecondition(err) {
		return crex.Wrap(ErrBlueprint, err)
	}
	return removeCgroup(filepath.Join(cgroupRoot, ns))
}

// Returns the blueprint with identifier id, and whether the instance runs it.
func (c *Client) lookup(id manifest.BlueprintID) (*blueprint, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.blueprints[id]
	return b, ok
}

// Returns the state of b.
func (b *blueprint) status() agent.BlueprintStatus {
	st := agent.BlueprintStatus{
		Blueprint: b.request.Blueprint,
		Replicas:  make([]agent.ReplicaStatus, 0, len(b.replicas)),
	}
	for _, rp := range b.replicas {
		rs := agent.ReplicaStatus{
			ID:      rp.desc.ID,
			Service: rp.desc.Service,
			Slice:   rp.slice,
			Workers: make([]agent.WorkerStatus, 0, len(rp.workers)),
		}
		for _, w := range rp.workers {
			w.mu.Lock()
			rs.Workers = append(rs.Workers, agent.WorkerStatus{
				Name:     w.desc.Name,
				Image:    w.image,
				Running:  w.running,
				Restarts: w.restarts,
			})
			w.mu.Unlock()
		}
		st.Replicas = append(st.Replicas, rs)
	}
	return st
}

// Whether a and b encode to the same bytes.
//
// Comparing the encoded form treats an empty and a missing collection alike,
// as they are after a round trip through a record or a request.
func sameRequest(a, b agent.ApplyRequest) (bool, error) {
	ea, err := codec.Encode(a, blueprintFormat)
	if err != nil {
		return false, crex.Wrap(ErrBlueprint, err)
	}
	eb, err := codec.Encode(b, blueprintFormat)
	if err != nil {
		return false, crex.Wrap(ErrBlueprint, err)
	}
	return bytes.Equal(ea, eb), nil
}

// Waits for d and returns true, or returns false when ctx ends first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Removes the cgroup directory dir and every cgroup below it.
//
// Each directory is removed from the bottom up, since a cgroup directory goes
// away with its interface files but not with child cgroups. A missing
// directory is not an error. A cgroup that still has processes cannot be
// removed.
func removeCgroup(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return crex.Wrap(ErrBlueprint, err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := removeCgroup(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return crex.Wrapf(ErrBlueprint, err, "cgroup %q cannot be removed", dir)
	}
	return nil
}
