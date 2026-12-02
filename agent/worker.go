package agent

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/crex"
	"github.com/cruciblehq/utils-go/retry"
)

// Restart delays of a worker that exits.
const (
	minRestartDelay = time.Second // Delay before restarting a worker that exits for the first time.
	maxRestartDelay = time.Minute // Longest delay before restarting a worker.
	restartReset    = time.Minute // Time a worker stays started after which the delay starts over.
)

// One worker of a replica and the container it currently runs in.
//
// ctr, started, and delays belong to whoever starts and stops the worker: the
// supervisor while it runs, and the caller that starts or stops the blueprint
// otherwise. mu protects running and restarts, which are read from outside.
type worker struct {
	desc     manifest.Worker   // Worker as the description gives it.
	opts     agent.ExecOptions // Container spec and environment of the main process.
	delays   *retry.Backoff    // Delays before restarts.
	ctr      *container        // Container the worker runs in; nil when it has none.
	started  time.Time         // When the current container started.
	mu       sync.Mutex        // Protects running and restarts.
	running  bool              // Whether the worker's main process is running.
	restarts int               // Times the worker was restarted since the blueprint started.
}

// Starts w in a fresh container inside the cgroup of the slice of rp.
//
// Workers use the network of the instance until slices get a network of their
// own.
func (c *Client) startWorker(ctx context.Context, b *blueprint, rp *replica, w *worker) error {
	ctr, err := c.createContainer(ctx, b.namespace, rp.cgroup, b.images[rp.desc.Service], w.opts)
	if err != nil {
		return crex.Wrapf(ErrBlueprint, err, "container of worker %q of replica %q of service %q cannot be created", w.desc.Name, rp.desc.ID, rp.desc.Service)
	}
	if err := ctr.start(ctx); err != nil {
		_ = ctr.remove(context.WithoutCancel(ctx))
		return crex.Wrapf(ErrBlueprint, err, "worker %q of replica %q of service %q cannot be started", w.desc.Name, rp.desc.ID, rp.desc.Service)
	}
	w.ctr = ctr
	w.started = time.Now()
	w.mu.Lock()
	w.running = true
	w.mu.Unlock()
	return nil
}

// Stops the container of w, if it has one, and removes it.
func (c *Client) discardWorker(ctx context.Context, w *worker) error {
	if w.ctr == nil {
		return nil
	}
	w.mu.Lock()
	w.running = false
	w.mu.Unlock()
	if err := w.ctr.stop(ctx); err != nil && !errors.Is(err, agent.ErrContainerNotStarted) {
		return err
	}
	err := w.ctr.remove(ctx)
	w.ctr = nil
	return err
}

// Starts supervising each worker of b under ctx.
func (c *Client) supervise(ctx context.Context, b *blueprint) {
	for _, rp := range b.replicas {
		for _, w := range rp.workers {
			b.done.Go(func() {
				c.superviseWorker(ctx, b, rp, w)
			})
		}
	}
}

// Starts w again in a fresh container each time it exits, until ctx ends.
//
// The delay before each restart comes from the worker's backoff, fed with how
// long the worker stayed started. A worker without a container, because it
// failed to start, is started after the next delay. The last container is
// left to whoever ended the context.
func (c *Client) superviseWorker(ctx context.Context, b *blueprint, rp *replica, w *worker) {
	cleanup := context.WithoutCancel(ctx)
	for {
		var ran time.Duration
		if w.ctr != nil {
			select {
			case <-ctx.Done():
				return
			case <-w.ctr.exitCh:
			}
			ran = time.Since(w.started)
			if err := c.discardWorker(cleanup, w); err != nil {
				slog.Error("container of exited worker was not removed", "blueprint", b.id, "service", rp.desc.Service, "worker", w.desc.Name, "error", err)
			}
		}
		if !retry.Sleep(ctx, w.delays.Next(ran)) {
			return
		}
		if err := c.startWorker(ctx, b, rp, w); err != nil {
			slog.Error("worker did not start again", "blueprint", b.id, "service", rp.desc.Service, "worker", w.desc.Name, "error", err)
			continue
		}
		w.mu.Lock()
		w.restarts++
		w.mu.Unlock()
	}
}

// Stops supervising b, then stops and removes the containers of its workers
// and removes its cgroups.
//
// Cleanup goes on when ctx ends.
func (c *Client) stopWorkers(ctx context.Context, b *blueprint) error {
	b.cancel()
	b.done.Wait()
	ctx = context.WithoutCancel(ctx)
	for _, rp := range b.replicas {
		for _, w := range rp.workers {
			if err := c.discardWorker(ctx, w); err != nil {
				return err
			}
		}
	}
	return removeCgroup(filepath.Join(cgroupRoot, b.namespace))
}
