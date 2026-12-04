package agent

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"path"
	"sync"
	"syscall"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/leases"
	"github.com/containerd/containerd/v2/pkg/cio"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/containerd/v2/pkg/oci"
	"github.com/containerd/errdefs"
	"github.com/opencontainers/image-spec/identity"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/opencontainers/runtime-spec/specs-go"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/crex"
)

// Suffixes appended to random IDs when naming container records, processes,
// and writable snapshots.
const (
	containerIDSuffix = "container" // Suffix appended to random IDs when naming container records.
	execIDSuffix      = "exec"      // Suffix appended to random IDs when naming exec processes.
	snapshotIDSuffix  = "snapshot"  // Suffix appended to random IDs when naming writable snapshots.
)

// Grace period for SIGTERM before SIGKILL is sent when a container stops.
const stopGraceTimeout = 10 * time.Second

// An isolation boundary with a persistent writable snapshot.
//
// A container holds a writable overlayfs snapshot over the image it was
// created from. [container.start] starts its main process, which can be
// stopped with [container.stop]; the snapshot persists across starts and
// stops. [container.exec] executes a command in the container, and
// [container.importFiles] applies a tar archive to the snapshot; both
// accumulate changes that persist in the snapshot. [container.commit]
// captures the snapshot as a new image. [container.remove] releases the
// snapshot.
type container struct {
	id           agent.ContainerID            // Identity of the container.
	lease        agent.LeaseID                // Lease that holds the container; empty for the workers of blueprints.
	namespace    string                       // Containerd namespace for all operations.
	cgroupParent string                       // Cgroup path the container's own cgroup is created under.
	leaseID      string                       // Lease protecting the snapshot and build content from GC.
	conn         *containerd.Client           // Containerd connection borrowed from the creating Client.
	img          containerd.Image             // Image the container was created from.
	config       *ocispec.ImageConfig         // Config of the image a commit creates; nil means use img's config.
	snapshotID   string                       // Key of the active writable snapshot in the store.
	snapshotter  string                       // Snapshotter name ("overlayfs").
	opts         agent.ExecOptions            // OCI runtime spec, process settings, and network the main process starts with.
	mu           sync.Mutex                   // Serializes operations on the container.
	ctr          containerd.Container         // Container record while started; nil when stopped.
	task         containerd.Task              // Main task (PID 1) while started; nil when stopped.
	exitCh       <-chan containerd.ExitStatus // Exit status channel from task.Wait; nil when stopped.
}

// Creates a container from the image in the agent's namespace, held by the
// lease.
//
// The container gets a persistent writable snapshot with the image as its
// parent. opts apply to its main process. The container is not started. The
// lease also holds the image, so the image stays while the container exists.
// Fails with an error wrapping [agent.ErrLeaseNotFound] when there is no such
// lease, and [agent.ErrImageNotFound] when the store has no such image.
func (c *Client) CreateContainer(ctx context.Context, lease agent.LeaseID, image agent.ImageID, opts agent.ExecOptions) (agent.ContainerID, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	release, err := c.useLease(lease)
	if err != nil {
		return "", err
	}
	defer release()
	ctr, err := c.createContainer(ctx, c.namespace, path.Join("/", c.namespace), image, opts)
	if err != nil {
		return "", err
	}
	ctr.lease = lease
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.leases[lease]
	if !ok {
		ctr.remove(context.WithoutCancel(ctx))
		return "", crex.Newf(agent.ErrLeaseNotFound, "lease %q was removed while the container was created", lease)
	}
	l.containers[ctr.id] = struct{}{}
	l.images[image] = struct{}{}
	c.containers[ctr.id] = ctr
	return ctr.id, nil
}

// Starts the main process of the container.
//
// Fails with an error wrapping [agent.ErrContainerStarted] when the container
// is started.
func (c *Client) StartContainer(ctx context.Context, id agent.ContainerID) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctr, release, err := c.container(id)
	if err != nil {
		return err
	}
	defer release()
	return ctr.start(ctx)
}

// Stops the main process of the container.
//
// Fails with an error wrapping [agent.ErrContainerNotStarted] when the
// container is not started.
func (c *Client) StopContainer(ctx context.Context, id agent.ContainerID) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctr, release, err := c.container(id)
	if err != nil {
		return err
	}
	defer release()
	return ctr.stop(ctx)
}

// Executes a command in the started container and returns its exit code.
//
// Fails with an error wrapping [agent.ErrContainerNotStarted] when the
// container is not started.
func (c *Client) ExecContainer(ctx context.Context, id agent.ContainerID, stdout, stderr io.Writer, command string, opts agent.ExecOptions) (int, error) {
	if err := c.checkOpen(); err != nil {
		return 0, err
	}
	ctr, release, err := c.container(id)
	if err != nil {
		return 0, err
	}
	defer release()
	return ctr.exec(ctx, stdout, stderr, command, opts)
}

// Applies an uncompressed tar archive to the writable snapshot of the
// container.
func (c *Client) ImportContainerFiles(ctx context.Context, id agent.ContainerID, r io.Reader) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctr, release, err := c.container(id)
	if err != nil {
		return err
	}
	defer release()
	return ctr.importFiles(ctx, r)
}

// Returns the config of the image [Client.CommitContainer] will create.
func (c *Client) ReadContainerImageConfig(ctx context.Context, id agent.ContainerID) (agent.ImageConfig, error) {
	if err := c.checkOpen(); err != nil {
		return agent.ImageConfig{}, err
	}
	ctr, release, err := c.container(id)
	if err != nil {
		return agent.ImageConfig{}, err
	}
	defer release()
	return ctr.imageConfig(ctx)
}

// Sets the config of the image [Client.CommitContainer] will create.
func (c *Client) UpdateContainerImageConfig(_ context.Context, id agent.ContainerID, cfg agent.ImageConfig) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctr, release, err := c.container(id)
	if err != nil {
		return err
	}
	defer release()
	ctr.setImageConfig(cfg)
	return nil
}

// Creates an image from the current state of the container, held by the
// lease of the container.
func (c *Client) CommitContainer(ctx context.Context, id agent.ContainerID, createdBy string) (agent.ImageID, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	ctr, release, err := c.container(id)
	if err != nil {
		return "", err
	}
	defer release()
	img, err := ctr.commit(ctx, createdBy)
	if err != nil {
		return "", err
	}
	c.holdImage(ctr.lease, img)
	return img, nil
}

// Removes the container and its writable snapshot.
//
// Fails with an error wrapping [agent.ErrContainerStarted] when the container
// is started.
func (c *Client) RemoveContainer(ctx context.Context, id agent.ContainerID) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctr, release, err := c.container(id)
	if err != nil {
		return err
	}
	defer release()
	if err := ctr.remove(ctx); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.containers, id)
	if l, ok := c.leases[ctr.lease]; ok {
		delete(l.containers, id)
	}
	c.mu.Unlock()
	return nil
}

// Removes every container, writable snapshot, image, and containerd lease an
// earlier run left in the agent's namespace.
//
// The Client keeps its leases and containers only in memory, so after cruxd
// restarts nothing can reach what an earlier run left behind. Every image in
// the agent's namespace belongs to a lease, so the images go too. Must run
// before any lease is created. Started containers are killed. Blueprints live
// in other namespaces and are not affected.
func (c *Client) Prune(ctx context.Context) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctx = namespaces.WithNamespace(ctx, c.namespace)
	if err := c.removeContainers(ctx); err != nil {
		return err
	}
	return c.removeImages(ctx)
}

// Returns the container created with [Client.CreateContainer] with identity
// id, with its lease marked in use until the returned function is called.
//
// Fails with an error wrapping [agent.ErrContainerNotFound] when there is no
// such container.
func (c *Client) container(id agent.ContainerID) (*container, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctr, ok := c.containers[id]
	if !ok {
		return nil, nil, crex.Newf(agent.ErrContainerNotFound, "container %q is not on the instance", id)
	}
	if l, ok := c.leases[ctr.lease]; ok {
		return ctr, c.use(l), nil
	}
	return ctr, func() {
		// The workers of blueprints belong to no lease, so there is nothing to release.
	}, nil
}

// Creates a container from the image in namespace.
//
// The container's cgroup is created under cgroupParent when it starts. See
// [Client.CreateContainer] for the rest.
func (c *Client) createContainer(ctx context.Context, namespace, cgroupParent string, image agent.ImageID, opts agent.ExecOptions) (*container, error) {
	ctx = namespaces.WithNamespace(ctx, namespace)
	img, err := c.image(ctx, image)
	if err != nil {
		return nil, err
	}

	// Unpack is idempotent; safe to call even when layers are already present.
	if err := img.Unpack(ctx, overlayfsSnapshotter); err != nil {
		return nil, crex.Wrap(ErrContainer, err)
	}

	// A lease keeps the writable snapshot and its content alive for the
	// container's lifetime. The active snapshot prepared below is not referenced
	// by any container record until the container starts, so without a lease
	// the garbage collector can remove it (and with it its directory on disk),
	// which later breaks layer application.
	lease, err := c.conn.LeasesService().Create(ctx, leases.WithRandomID())
	if err != nil {
		return nil, crex.Wrapf(ErrContainer, err, "could not create lease")
	}
	leaseCtx := leases.WithLease(ctx, lease.ID)

	snapshotID, err := c.prepareSnapshot(leaseCtx, img)
	if err != nil {
		_ = c.conn.LeasesService().Delete(ctx, lease)
		return nil, err
	}

	return &container{
		id:           agent.ContainerID(rand.Text()),
		conn:         c.conn,
		namespace:    namespace,
		cgroupParent: cgroupParent,
		leaseID:      lease.ID,
		img:          img,
		snapshotID:   snapshotID,
		snapshotter:  overlayfsSnapshotter,
		opts:         opts,
	}, nil
}

// Prepares a new writable snapshot for img and returns its key.
//
// Computes the chain ID from img's diff IDs, then calls Prepare on the
// overlayfs snapshotter with that chain ID as parent. The container keeps the
// returned key, and [container.remove] removes the snapshot.
func (c *Client) prepareSnapshot(ctx context.Context, img containerd.Image) (string, error) {
	diffIDs, err := img.RootFS(ctx)
	if err != nil {
		return "", crex.Wrapf(ErrContainer, err, "could not read image rootfs")
	}
	parent := identity.ChainID(diffIDs).String()

	snapshotID := fmt.Sprintf("%s-%s", rand.Text(), snapshotIDSuffix)
	if _, err := c.conn.SnapshotService(overlayfsSnapshotter).Prepare(ctx, snapshotID, parent); err != nil {
		return "", crex.Wrap(ErrContainer, err)
	}
	return snapshotID, nil
}

// Starts the container's main process.
//
// The process command is derived from the image's Entrypoint and Cmd fields.
// If the image has neither, a command that only keeps the container alive runs
// instead, so commands can still be executed with [container.exec]. The
// environment, working directory, and user from the container's options apply
// to the main process. Fails with an error wrapping [agent.ErrContainerStarted]
// when the container is started.
func (c *container) start(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.task != nil {
		return crex.Newf(agent.ErrContainerStarted, "container %q is started", c.id)
	}

	ctx = namespaces.WithNamespace(ctx, c.namespace)

	containerID := fmt.Sprintf("%s-%s", rand.Text(), containerIDSuffix)
	ctn, err := c.conn.NewContainer(ctx, containerID,
		containerd.WithImage(c.img),
		containerd.WithSnapshotter(c.snapshotter),
		containerd.WithSnapshot(c.snapshotID),
		containerd.WithNewSpec(c.specOpts(containerID)...),
	)
	if err != nil {
		return crex.Wrapf(ErrContainer, err, "could not create container")
	}

	task, exitCh, err := startTask(ctx, ctn)
	if err != nil {
		ctn.Delete(ctx)
		return err
	}

	c.ctr = ctn
	c.task = task
	c.exitCh = exitCh
	return nil
}

// Returns the options that build the OCI spec of the container record id.
//
// The spec has no policy by default: a restrictive baseline (isolated network
// from the default platform spec). Relaxations are applied only when the
// container was created with them, keeping container management independent
// of what the container is used for.
func (c *container) specOpts(id string) []oci.SpecOpts {
	opts := []oci.SpecOpts{
		baseSpecOpt(c.opts.OCI),
		oci.WithImageConfig(c.img),
		withContainerdFields(path.Join(c.cgroupParent, id)),
		withKeepAliveArgs(),
		withProcessOptions(c.opts),
	}
	if c.opts.HostNetwork {
		opts = append(opts, oci.WithHostNamespace(specs.NetworkNamespace), withResolvConf())
	}
	return opts
}

// Creates and starts the main task of ctn and returns it with its exit channel.
//
// The exit channel outlives ctx, because the task keeps running after the
// request that started it ends. The task is removed again when any step fails.
func startTask(ctx context.Context, ctn containerd.Container) (containerd.Task, <-chan containerd.ExitStatus, error) {
	task, err := ctn.NewTask(ctx, cio.NullIO)
	if err != nil {
		return nil, nil, crex.Wrapf(ErrContainer, err, "could not create task")
	}
	exitCh, err := task.Wait(context.WithoutCancel(ctx))
	if err != nil {
		task.Delete(ctx)
		return nil, nil, crex.Wrapf(ErrContainer, err, "could not wait for task")
	}
	if err := task.Start(ctx); err != nil {
		task.Delete(ctx)
		return nil, nil, crex.Wrapf(ErrContainer, err, "could not start task")
	}
	return task, exitCh, nil
}

// Stops the container's main process.
//
// Sends SIGTERM and waits up to [stopGraceTimeout] for a graceful exit before
// sending SIGKILL, then removes the task and the container record. The
// writable snapshot is not affected; changes from [container.importFiles] and
// [container.exec] are preserved. Fails with an error wrapping
// [agent.ErrContainerNotStarted] when the container is not started.
func (c *container) stop(ctx context.Context) error {
	c.mu.Lock()
	task, ctr, exitCh := c.task, c.ctr, c.exitCh
	c.task, c.ctr, c.exitCh = nil, nil, nil
	c.mu.Unlock()

	if task == nil {
		return crex.Newf(agent.ErrContainerNotStarted, "container %q is not started", c.id)
	}

	cleanupCtx := namespaces.WithNamespace(context.WithoutCancel(ctx), c.namespace)
	if err := terminate(cleanupCtx, task, exitCh); err != nil {
		return err
	}
	if err := ctr.Delete(cleanupCtx); err != nil && !errdefs.IsNotFound(err) {
		return crex.Wrap(ErrContainer, err)
	}
	return nil
}

// Stops task and removes it.
//
// Sends SIGTERM and waits up to [stopGraceTimeout] for exitCh to report the
// exit before sending SIGKILL. A task that has already exited is only
// removed. ctx should not be cancelled while the task stops.
func terminate(ctx context.Context, task containerd.Task, exitCh <-chan containerd.ExitStatus) error {
	_ = task.Kill(ctx, syscall.SIGTERM)

	stopCtx, cancel := context.WithTimeout(ctx, stopGraceTimeout)
	defer cancel()
	select {
	case <-exitCh:
	case <-stopCtx.Done():
		_ = task.Kill(ctx, syscall.SIGKILL)
		<-exitCh
	}

	if _, err := task.Delete(ctx); err != nil && !errdefs.IsNotFound(err) {
		return crex.Wrap(ErrContainer, err)
	}
	return nil
}

// Executes a command in the container and returns its exit code.
//
// Executes the command as a new process beside the main process, which must
// be started. The command is invoked as "shell -c command" with opts.Shell (or
// the default shell). Changes to the files accumulate in the writable
// snapshot. A nonzero exit code is a normal result. The error is reserved for
// a command that could not be executed or waited on, and wraps
// [agent.ErrContainerNotStarted] when the container is not started.
func (c *container) exec(ctx context.Context, stdout, stderr io.Writer, command string, opts agent.ExecOptions) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.task == nil {
		return 0, crex.Newf(agent.ErrContainerNotStarted, "container %q is not started", c.id)
	}

	ctx = namespaces.WithNamespace(ctx, c.namespace)

	return c.execProcess(ctx, stdout, stderr, command, &opts)
}

// Applies an uncompressed tar archive to the container's writable snapshot.
//
// r must be an uncompressed tar archive. Entries are applied as absolute paths
// within the container filesystem, preserving all permissions, ownership, and
// timestamps. OCI whiteout entries follow standard layer semantics. Changes
// accumulate in the snapshot. The container's main process is not affected.
//
// The tar is written to the content store and applied by the containerd diff
// service, which mounts the snapshot itself. The agent never mounts the
// snapshot.
func (c *container) importFiles(ctx context.Context, r io.Reader) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	ctx = namespaces.WithNamespace(ctx, c.namespace)

	leaseCtx, done, err := c.conn.WithLease(ctx)
	if err != nil {
		return crex.Wrapf(ErrContainer, err, "could not create lease")
	}
	defer done(ctx)

	mounts, err := c.conn.SnapshotService(c.snapshotter).Mounts(leaseCtx, c.snapshotID)
	if err != nil {
		return crex.Wrapf(ErrContainer, err, "could not get snapshot mounts")
	}

	desc, err := writeLayerBlob(leaseCtx, c.conn.ContentStore(), r)
	if err != nil {
		return err
	}

	if _, err := c.conn.DiffService().Apply(leaseCtx, desc, mounts); err != nil {
		return crex.Wrapf(ErrContainer, err, "could not apply layer tar")
	}

	return nil
}

// Writes an uncompressed tar stream into the content store and returns a layer
// descriptor referencing it.
//
// The digest and size are computed while the stream is written, so the caller
// need not know them in advance. The descriptor uses the uncompressed OCI layer
// media type, so the diff service can apply it. An existing blob with the
// same digest is treated as success.
func writeLayerBlob(ctx context.Context, cs content.Store, r io.Reader) (ocispec.Descriptor, error) {
	ref := fmt.Sprintf("copy-layer-%s", rand.Text())
	w, err := content.OpenWriter(ctx, cs, content.WithRef(ref))
	if err != nil {
		return ocispec.Descriptor{}, crex.Wrapf(ErrContainer, err, "could not open content writer")
	}
	defer w.Close()

	n, err := io.Copy(w, r)
	if err != nil {
		return ocispec.Descriptor{}, crex.Wrapf(ErrContainer, err, "could not write layer blob")
	}

	if err := w.Commit(ctx, n, ""); err != nil && !errdefs.IsAlreadyExists(err) {
		return ocispec.Descriptor{}, crex.Wrapf(ErrContainer, err, "could not commit layer blob")
	}

	return ocispec.Descriptor{
		MediaType: ocispec.MediaTypeImageLayer,
		Digest:    w.Digest(),
		Size:      n,
	}, nil
}

// Sets cfg as the config of the image [container.commit] creates.
//
// Does not create an image or affect the writable snapshot.
func (c *container) setImageConfig(cfg ocispec.ImageConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.config = &cfg
}

// Creates a new image from the container's current state.
//
// If the snapshot has no changes to its files and no config is set, returns
// the image the container was created from. If only a config is set, writes
// an image that changes only the config, with an empty layer history entry.
// Otherwise commits the snapshot diff with the config. The new image is named
// by the digest of its manifest. The container is not affected. Records a
// history entry with createdBy and the current time.
func (c *container) commit(ctx context.Context, createdBy string) (agent.ImageID, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ctx = namespaces.WithNamespace(ctx, c.namespace)

	// Ask containerd whether the snapshot has any content of its own to commit.
	// Usage reports the size of this snapshot's writable layer (the overlay
	// upperdir, or the whole filesystem for a snapshot without a parent), so
	// it detects changes regardless of how the snapshot is mounted and without
	// mounting it.
	usage, err := c.conn.SnapshotService(c.snapshotter).Usage(ctx, c.snapshotID)
	if err != nil {
		return "", crex.Wrapf(ErrContainer, err, "could not get snapshot usage")
	}
	if usage.Size == 0 {
		if c.config == nil {
			return agent.ImageID(c.img.Name()), nil
		}
		return configureImage(ctx, c.conn, c.img, *c.config, createdBy)
	}
	return commitSnapshotDiff(ctx, c.conn, c.img, c.snapshotID, c.snapshotter, c.config, createdBy)
}

// Removes the container's writable snapshot and its lease.
//
// A snapshot or lease that no longer exists is not an error. Fails with an
// error wrapping [agent.ErrContainerStarted] when the container is started.
func (c *container) remove(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.task != nil {
		return crex.Newf(agent.ErrContainerStarted, "container %q is started", c.id)
	}
	ctx = namespaces.WithNamespace(ctx, c.namespace)
	if err := c.conn.SnapshotService(c.snapshotter).Remove(ctx, c.snapshotID); err != nil && !errdefs.IsNotFound(err) {
		return crex.Wrap(ErrContainer, err)
	}
	if c.leaseID != "" {
		if err := c.conn.LeasesService().Delete(ctx, leases.Lease{ID: c.leaseID}); err != nil && !errdefs.IsNotFound(err) {
			return crex.Wrap(ErrContainer, err)
		}
	}
	return nil
}

// Returns the config of the image [container.commit] creates.
//
// That is the config set with [container.setImageConfig], or the config of
// the image the container was created from. The caller owns the returned
// struct.
func (c *container) imageConfig(ctx context.Context) (ocispec.ImageConfig, error) {
	c.mu.Lock()
	config := c.config
	img := c.img
	c.mu.Unlock()
	if config != nil {
		return *config, nil
	}
	ctx = namespaces.WithNamespace(ctx, c.namespace)
	_, cfg, err := readImageConfig(ctx, c.conn.ContentStore(), img.Target())
	if err != nil {
		return ocispec.ImageConfig{}, err
	}
	return cfg.Config, nil
}

// Executes command as a new process in the started task and returns its exit
// code.
//
// Output streams live to stdout and stderr. A nil writer discards its stream.
func (c *container) execProcess(ctx context.Context, stdout, stderr io.Writer, command string, opts *agent.ExecOptions) (int, error) {
	execID := fmt.Sprintf("%s-%s", rand.Text(), execIDSuffix)
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	creator := cio.NewCreator(cio.WithStreams(nil, stdout, stderr))

	spec, err := c.ctr.Spec(ctx)
	if err != nil {
		return 0, crex.Wrapf(ErrContainer, err, "could not get container spec")
	}

	proc, err := buildExecProcess(spec, command, opts)
	if err != nil {
		return 0, err
	}

	process, err := c.task.Exec(ctx, execID, proc, creator)
	if err != nil {
		return 0, crex.Wrapf(ErrContainer, err, "could not create exec process")
	}

	exitCh, err := process.Wait(ctx)
	if err != nil {
		process.Delete(ctx)
		return 0, crex.Wrapf(ErrContainer, err, "could not wait for exec process")
	}

	if err := process.Start(ctx); err != nil {
		process.Delete(ctx)
		return 0, crex.Wrapf(ErrContainer, err, "could not start exec process")
	}

	code, execErr := waitExec(ctx, process, exitCh)

	// All output must reach the writers before the process is removed.
	if pio := process.IO(); pio != nil {
		pio.Wait()
		pio.Close()
	}
	process.Delete(ctx)

	return code, execErr
}

// Waits for process to exit and returns its exit code.
//
// When ctx ends first, the process gets SIGTERM and the context error is
// returned.
func waitExec(ctx context.Context, process containerd.Process, exitCh <-chan containerd.ExitStatus) (int, error) {
	select {
	case status := <-exitCh:
		if err := status.Error(); err != nil {
			return 0, crex.Wrapf(ErrContainer, err, "exec process failed")
		}
		return int(status.ExitCode()), nil
	case <-ctx.Done():
		process.Kill(ctx, syscall.SIGTERM)
		return 0, ctx.Err()
	}
}
