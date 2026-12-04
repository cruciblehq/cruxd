package agent

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"time"

	containerd "github.com/containerd/containerd/v2/client"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/spec/registry/cache"
	"github.com/cruciblehq/utils-go/crex"
	"github.com/cruciblehq/utils-go/file"
	"github.com/cruciblehq/utils-go/retry"
)

// Default containerd socket and namespace on the instance.
const (
	DefaultSocket    = "/run/containerd/containerd.sock" // Containerd socket on the instance.
	DefaultNamespace = "crux"                            // Containerd namespace for all agent operations.
)

// Containerd configuration.
const (
	runcV2Runtime        = "io.containerd.runc.v2" // OCI runtime used for containers.
	connectTimeout       = 10 * time.Second        // Timeout for establishing the initial containerd gRPC connection.
	healthTimeout        = 5 * time.Second         // Timeout for one containerd health check.
	overlayfsSnapshotter = "overlayfs"             // Snapshotter used for all container and image operations.
)

// Compile-time check that Client implements the agent interface of spec/agent.
var _ agent.Agent = (*Client)(nil)

// The agent, implemented on containerd.
//
// A Client works within the agent's containerd namespace, which holds the
// agent's image store and the containers created with [Client.CreateContainer].
// Every such image and container belongs to a lease ([Client.CreateLease]).
// The Client keeps leases and containers in memory by their identity. Each
// blueprint lives in a namespace of its own (see [Client.blueprintNamespace]).
// A Client is opened with [New] and must be closed when no longer needed. It
// keeps its own containerd connection. After [Client.Close], every method fails
// with an error wrapping [agent.ErrClosed].
type Client struct {
	conn           *containerd.Client                  // Containerd connection.
	namespace      string                              // Containerd namespace for images and the containers created with [Client.CreateContainer].
	blueprintDir   string                              // Directory holding the record of each blueprint.
	cacheDir       string                              // Directory of the archive cache.
	cache          *cache.Cache                        // Archive cache used when pulling services.
	localResources bool                                // Whether services may be local resources.
	restarts       retry.Strategy                      // Delay before each restart of a worker.
	blueprintOps   sync.Mutex                          // Serializes creating, starting, stopping, restoring, and removing blueprints.
	mu             sync.Mutex                          // Protects leases, containers, blueprints, and whether each blueprint is started.
	leases         map[agent.LeaseID]*lease            // Leases created with [Client.CreateLease].
	containers     map[agent.ContainerID]*container    // Containers created with [Client.CreateContainer].
	blueprints     map[manifest.BlueprintID]*blueprint // Blueprints on the instance.
	done           chan struct{}                       // Closed by [Client.Close] to stop the expiry of leases.
	closed         atomic.Bool                         // Whether Close was called.
}

// Connects to the containerd socket at path and returns the agent.
//
// The usual path on the instance is [DefaultSocket]. Images and containers
// live in namespace, and containers use runc v2 as the OCI runtime.
// blueprintDir holds the record of each blueprint so [Client.Restore] can
// create them again, and cacheDir holds the archives of pulled services. Both
// are created when missing, reachable only by the current user. The cache is
// locked until [Client.Close]. localResources says whether services may be
// local resources; an agent that serves untrusted clients refuses them, so no
// request can make it read its own files. Gives up connecting after
// [connectTimeout] and returns [ErrUnavailable] on failure.
func New(path, namespace, blueprintDir, cacheDir string, localResources bool) (*Client, error) {
	restarts, err := retry.NewExponential(minRestartDelay, 2, maxRestartDelay)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(blueprintDir, file.OwnerDirMode); err != nil {
		return nil, crex.Wrap(ErrBlueprint, err)
	}
	if err := os.MkdirAll(cacheDir, file.OwnerDirMode); err != nil {
		return nil, crex.Wrap(ErrPull, err)
	}
	conn, err := containerd.New(path,
		containerd.WithDefaultNamespace(namespace),
		containerd.WithDefaultRuntime(runcV2Runtime),
		containerd.WithTimeout(connectTimeout),
	)
	if err != nil {
		return nil, crex.Wrap(ErrUnavailable, err)
	}
	archives, err := cache.Open(cacheDir)
	if err != nil {
		conn.Close()
		return nil, crex.Wrap(ErrPull, err)
	}
	c := &Client{
		conn:           conn,
		namespace:      namespace,
		blueprintDir:   blueprintDir,
		cacheDir:       cacheDir,
		cache:          archives,
		localResources: localResources,
		restarts:       restarts,
		leases:         make(map[agent.LeaseID]*lease),
		containers:     make(map[agent.ContainerID]*container),
		blueprints:     make(map[manifest.BlueprintID]*blueprint),
		done:           make(chan struct{}),
	}
	go c.expireLeases(c.done)
	return c, nil
}

// Checks that containerd is serving requests.
//
// Gives up after [healthTimeout], since the containerd client otherwise waits
// for the connection to recover.
func (c *Client) Health(ctx context.Context) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()

	serving, err := c.conn.IsServing(ctx)
	if err != nil {
		return crex.Wrap(ErrUnavailable, err)
	}
	if !serving {
		return crex.Newf(ErrUnavailable, "containerd is not serving")
	}
	return nil
}

// Stops expiring leases and supervising blueprints, then closes the archive
// cache and the containerd connection.
//
// Does not affect images, containers, or blueprints. Workers keep running
// without supervision until [Client.Restore] starts them again from their
// images at the next start. After Close, every other method fails with an
// error wrapping [agent.ErrClosed], and closing again does nothing and
// returns nil.
func (c *Client) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	close(c.done)
	c.blueprintOps.Lock()
	defer c.blueprintOps.Unlock()
	c.mu.Lock()
	all := make([]*blueprint, 0, len(c.blueprints))
	for _, b := range c.blueprints {
		all = append(all, b)
	}
	c.mu.Unlock()
	for _, b := range all {
		if b.cancel != nil {
			b.cancel()
		}
		b.done.Wait()
	}
	if err := c.cache.Close(); err != nil {
		c.conn.Close()
		return crex.Wrap(ErrPull, err)
	}
	return c.conn.Close()
}

// Returns [agent.ErrClosed] once [Client.Close] has been called.
func (c *Client) checkOpen() error {
	if c.closed.Load() {
		return agent.ErrClosed
	}
	return nil
}
