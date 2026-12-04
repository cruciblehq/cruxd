package agent

import (
	"context"
	"log/slog"
	"maps"
	"path"
	"slices"
	"sync"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/crex"
	"github.com/cruciblehq/utils-go/retry"
)

// One blueprint on the instance and the workers that run it.
//
// The blueprint's images and containers live in its own containerd namespace,
// and its cgroup holds one cgroup per slice, which holds the cgroups of the
// workers placed in it. While the blueprint is started, each worker is
// supervised by its own goroutine, which runs until cancel is called and is
// tracked by done. started is protected by [Client.mu].
type blueprint struct {
	id        manifest.BlueprintID     // Identity of the blueprint.
	info      agent.BlueprintInfo      // Description the client created the blueprint from, without its token.
	images    map[string]agent.ImageID // Image of each service in the blueprint's store, by service ID.
	namespace string                   // Containerd namespace of the blueprint.
	replicas  []*replica               // Replicas, ordered by slice ID.
	started   bool                     // Whether the blueprint is started.
	cancel    context.CancelFunc       // Ends the context the supervisors run under.
	done      sync.WaitGroup           // Tracks the supervisors.
}

// One replica of a blueprint.
type replica struct {
	desc    manifest.Replica // Replica as the description gives it.
	slice   string           // ID of the slice the replica runs in.
	cgroup  string           // Cgroup path of the replica's slice, relative to the cgroup root.
	workers []*worker        // Workers in the order the replica declares them.
}

// Creates blueprint id on the instance from info, without starting it.
//
// The image of each service is put in the blueprint's store ([Client.serviceImage]),
// and each must have an entrypoint or a command. The blueprint is recorded,
// without its token, so [Client.Restore] creates it again after a restart. The
// package cache is trimmed afterwards ([Client.trimCache]). Fails with an error
// wrapping [agent.ErrBlueprintExists] when the instance has the blueprint, and
// [agent.ErrInvalidBlueprintInfo] when info is not valid.
func (c *Client) CreateBlueprint(ctx context.Context, id manifest.BlueprintID, info agent.BlueprintInfo) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	if err := info.Validate(); err != nil {
		return err
	}
	issuer, err := info.Issuer()
	if err != nil {
		return err
	}
	token := pullToken{issuer: issuer, token: info.Token}
	info.Token = ""
	info.TokenRegistry = ""

	c.blueprintOps.Lock()
	defer c.blueprintOps.Unlock()

	if _, err := c.blueprint(id); err == nil {
		return crex.Newf(agent.ErrBlueprintExists, "blueprint %q is on the instance", id)
	}
	b, err := c.newBlueprint(id, info, nil)
	if err != nil {
		return err
	}
	for _, s := range info.Services {
		if err := c.serviceImage(ctx, b, s, token); err != nil {
			_ = c.removeBlueprintNamespace(ctx, b.namespace)
			return err
		}
	}
	if err := writeBlueprintRecord(c.blueprintDir, b.record(false)); err != nil {
		_ = c.removeBlueprintNamespace(ctx, b.namespace)
		return err
	}
	c.mu.Lock()
	c.blueprints[id] = b
	c.mu.Unlock()
	c.trimCache()
	return nil
}

// Starts the workers of blueprint id.
//
// Each worker starts from its image with a fresh writable layer, in the
// cgroup of its slice, and starts again when it exits. The blueprint is
// recorded as started, so [Client.Restore] starts it again after a restart.
// When a worker fails to start, the workers already started are stopped and
// the error returned. Fails with an error wrapping [agent.ErrBlueprintStarted]
// when the blueprint is started.
func (c *Client) StartBlueprint(ctx context.Context, id manifest.BlueprintID) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	c.blueprintOps.Lock()
	defer c.blueprintOps.Unlock()

	b, err := c.blueprint(id)
	if err != nil {
		return err
	}
	if c.isStarted(b) {
		return crex.Newf(agent.ErrBlueprintStarted, "blueprint %q is started", id)
	}
	// Supervision outlives the request; it ends with StopBlueprint or Close.
	supervision, cancel := context.WithCancel(context.WithoutCancel(ctx))
	b.cancel = cancel
	for _, rp := range b.replicas {
		for _, w := range rp.workers {
			w.mu.Lock()
			w.restarts = 0
			w.mu.Unlock()
			if err := c.startWorker(ctx, b, rp, w); err != nil {
				_ = c.stopWorkers(ctx, b)
				return err
			}
		}
	}
	if err := writeBlueprintRecord(c.blueprintDir, b.record(true)); err != nil {
		_ = c.stopWorkers(ctx, b)
		return err
	}
	c.setStarted(b, true)
	c.supervise(supervision, b)
	return nil
}

// Stops the workers of blueprint id.
//
// Keeps its images and its record, which records the blueprint as not
// started. Fails with an error wrapping [agent.ErrBlueprintNotStarted] when
// the blueprint is not started.
func (c *Client) StopBlueprint(ctx context.Context, id manifest.BlueprintID) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	c.blueprintOps.Lock()
	defer c.blueprintOps.Unlock()

	b, err := c.blueprint(id)
	if err != nil {
		return err
	}
	if !c.isStarted(b) {
		return crex.Newf(agent.ErrBlueprintNotStarted, "blueprint %q is not started", id)
	}
	if err := writeBlueprintRecord(c.blueprintDir, b.record(false)); err != nil {
		return err
	}
	c.setStarted(b, false)
	return c.stopWorkers(ctx, b)
}

// Returns the state of blueprint id.
func (c *Client) ReadBlueprint(_ context.Context, id manifest.BlueprintID) (agent.Blueprint, error) {
	if err := c.checkOpen(); err != nil {
		return agent.Blueprint{}, err
	}
	b, err := c.blueprint(id)
	if err != nil {
		return agent.Blueprint{}, err
	}
	return b.state(c.isStarted(b)), nil
}

// Returns the blueprints on the instance, ordered by name and version.
func (c *Client) ListBlueprints(_ context.Context) ([]manifest.BlueprintID, error) {
	if err := c.checkOpen(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]manifest.BlueprintID, 0, len(c.blueprints))
	for id := range c.blueprints {
		out = append(out, id)
	}
	slices.SortFunc(out, manifest.BlueprintID.Compare)
	return out, nil
}

// Removes the record, namespace with its images, and cgroups of blueprint id.
//
// The record goes first, so a blueprint whose namespace fails to go away is
// not created again by [Client.Restore], which removes the namespace instead.
// Fails with an error wrapping [agent.ErrBlueprintStarted] when the blueprint
// is started.
func (c *Client) RemoveBlueprint(ctx context.Context, id manifest.BlueprintID) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	c.blueprintOps.Lock()
	defer c.blueprintOps.Unlock()

	b, err := c.blueprint(id)
	if err != nil {
		return err
	}
	if c.isStarted(b) {
		return crex.Newf(agent.ErrBlueprintStarted, "blueprint %q is started", id)
	}
	if err := removeBlueprintRecord(c.blueprintDir, id); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.blueprints, id)
	c.mu.Unlock()
	return c.removeBlueprintNamespace(ctx, b.namespace)
}

// Creates again every blueprint whose record is in the blueprint directory,
// and starts those recorded as started.
//
// Must run once when the agent starts, before any other blueprint operation.
// Containers, leases, and writable snapshots left in the namespace of each
// recorded blueprint are removed first, so every worker starts from its image
// with a fresh writable layer. Blueprint namespaces with no record are removed.
// An image missing from a blueprint's store is pulled again without a token. A
// worker that fails to start is retried like one that exits.
func (c *Client) Restore(ctx context.Context) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	c.blueprintOps.Lock()
	defer c.blueprintOps.Unlock()

	records, err := readBlueprintRecords(c.blueprintDir)
	if err != nil {
		return err
	}
	restored := make([]*blueprint, 0, len(records))
	kept := make(map[string]bool, len(records))
	for _, rec := range records {
		b, err := c.newBlueprint(rec.ID, rec.Info, rec.Images)
		if err != nil {
			return err
		}
		restored = append(restored, b)
		kept[b.namespace] = true
	}
	if err := c.clearBlueprintNamespaces(ctx, kept); err != nil {
		return err
	}

	for i, b := range restored {
		c.restoreBlueprint(ctx, b, records[i].Started)
	}
	return nil
}

// Puts the images of b back in its store, registers b, and starts it when
// started is true.
//
// Failures are logged rather than returned: a missing image is pulled again
// later, and a worker that fails to start is retried like one that exits.
func (c *Client) restoreBlueprint(ctx context.Context, b *blueprint, started bool) {
	for _, s := range b.info.Services {
		if err := c.serviceImage(ctx, b, s, pullToken{}); err != nil {
			slog.Error("image of restored service is missing", "blueprint", b.id, "service", s.ID, "error", err)
		}
	}
	c.mu.Lock()
	c.blueprints[b.id] = b
	c.mu.Unlock()
	if !started {
		return
	}
	supervision, cancel := context.WithCancel(context.WithoutCancel(ctx))
	b.cancel = cancel
	for _, rp := range b.replicas {
		for _, w := range rp.workers {
			if err := c.startWorker(ctx, b, rp, w); err != nil {
				slog.Error("worker of restored blueprint did not start", "blueprint", b.id, "service", rp.desc.Service, "replica", rp.desc.ID, "worker", w.desc.Name, "error", err)
			}
		}
	}
	c.setStarted(b, true)
	c.supervise(supervision, b)
}

// Returns blueprint id described by info, not started.
//
// imgs gives the image of each service already in the blueprint's store, and
// may be nil. Replicas are ordered by slice ID.
func (c *Client) newBlueprint(id manifest.BlueprintID, info agent.BlueprintInfo, imgs map[string]agent.ImageID) (*blueprint, error) {
	ns, err := c.blueprintNamespace(id)
	if err != nil {
		return nil, err
	}
	b := &blueprint{
		id:        id,
		info:      info,
		images:    make(map[string]agent.ImageID, len(info.Services)),
		namespace: ns,
	}
	maps.Copy(b.images, imgs)
	for _, sliceID := range slices.Sorted(maps.Keys(info.Slices)) {
		for _, desc := range info.Slices[sliceID].Replicas {
			rp := &replica{desc: desc, slice: sliceID, cgroup: path.Join("/", ns, sliceID)}
			env := info.Environments[desc.Environment].Variables
			for _, w := range desc.Workers {
				delays, err := retry.NewBackoff(c.restarts, restartReset)
				if err != nil {
					return nil, err
				}
				rp.workers = append(rp.workers, &worker{
					desc:   w,
					opts:   agent.ExecOptions{OCI: w.Spec.OCI, Env: env, HostNetwork: true},
					delays: delays,
				})
			}
			b.replicas = append(b.replicas, rp)
		}
	}
	return b, nil
}

// Returns the blueprint with identity id.
//
// Fails with an error wrapping [agent.ErrBlueprintNotFound] when the instance
// does not have it.
func (c *Client) blueprint(id manifest.BlueprintID) (*blueprint, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.blueprints[id]
	if !ok {
		return nil, crex.Newf(agent.ErrBlueprintNotFound, "blueprint %q is not on the instance", id)
	}
	return b, nil
}

// Whether b is started.
func (c *Client) isStarted(b *blueprint) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return b.started
}

// Records whether b is started.
func (c *Client) setStarted(b *blueprint, started bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b.started = started
}

// Returns the record of b, with started as whether it is started.
func (b *blueprint) record(started bool) blueprintRecord {
	return blueprintRecord{
		ID:      b.id,
		Info:    b.info,
		Images:  b.images,
		Started: started,
	}
}

// Returns the state of b, with started as whether it is started.
func (b *blueprint) state(started bool) agent.Blueprint {
	st := agent.Blueprint{
		ID:       b.id,
		Started:  started,
		Replicas: make([]agent.ReplicaState, 0, len(b.replicas)),
	}
	for _, rp := range b.replicas {
		rs := agent.ReplicaState{
			ID:      rp.desc.ID,
			Service: rp.desc.Service,
			Slice:   rp.slice,
			Workers: make([]agent.WorkerState, 0, len(rp.workers)),
		}
		for _, w := range rp.workers {
			w.mu.Lock()
			rs.Workers = append(rs.Workers, agent.WorkerState{
				Name:     w.desc.Name,
				Image:    b.images[rp.desc.Service],
				Running:  w.running,
				Restarts: w.restarts,
			})
			w.mu.Unlock()
		}
		st.Replicas = append(st.Replicas, rs)
	}
	return st
}
