package agent

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/containerd/containerd/v2/core/containers"
	"github.com/containerd/containerd/v2/pkg/oci"
	"github.com/opencontainers/runtime-spec/specs-go"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/crex"
	"github.com/cruciblehq/utils-go/process"
)

// Defaults and limits of container specs.
const (
	defaultShell = "/bin/sh" // Shell used by default.
	rootfsPath   = "rootfs"  // Path of the rootfs directory within a containerd snapshot mount.

	// DNS resolver configuration shared from the instance into containers on
	// the network of the instance.
	resolvConfPath = "/etc/resolv.conf"

	// Maximum UID or GID accepted by runc. Runc requires values to fit in
	// int32 even though the OCI spec field type is uint32.
	runcMaxID = 1<<31 - 1
)

// Main process used for containers whose image defines no entrypoint or
// command. Commands are executed with exec, so the main process only needs to
// stay alive; this blocks indefinitely.
var defaultKeepAlive = []string{defaultShell, "-c", "exec sleep infinity"}

// Builds a process spec for exec from the container's base process.
//
// Overrides args, env, workdir, and user from command and opts. Returns an
// error when the user does not parse.
func buildExecProcess(base *specs.Spec, command string, opts *agent.ExecOptions) (*specs.Process, error) {
	proc := *base.Process
	proc.Terminal = false

	shell := defaultShell
	if opts.Shell != "" {
		shell = opts.Shell
	}
	proc.Args = []string{shell, "-c", command}

	if err := applyProcessOptions(&proc, opts); err != nil {
		return nil, err
	}
	return &proc, nil
}

// Applies the environment, working directory, and user of opts to proc.
//
// Environment entries from opts win over those in proc. An empty working
// directory or user leaves proc unchanged. Returns an error when the user does
// not parse.
func applyProcessOptions(proc *specs.Process, opts *agent.ExecOptions) error {
	if len(opts.Env) > 0 {
		proc.Env = process.MergeEnv(proc.Env, process.EnvList(opts.Env))
	}

	if opts.Workdir != "" {
		proc.Cwd = opts.Workdir
	}

	if opts.User != "" {
		uid, gid, err := parseUserSpec(opts.User)
		if err != nil {
			return err
		}
		proc.User.UID = uid
		if gid != nil {
			proc.User.GID = *gid
		}
	}
	return nil
}

// Applies the environment, working directory, and user of opts to the main
// process of the spec.
func withProcessOptions(opts agent.ExecOptions) oci.SpecOpts {
	return func(_ context.Context, _ oci.Client, _ *containers.Container, s *specs.Spec) error {
		return applyProcessOptions(s.Process, &opts)
	}
}

// Parses a user spec in "uid" or "uid:gid" format.
//
// The uid is required. The gid is optional; a nil gid indicates no colon was
// present. Both components must satisfy the [parseID] constraint.
func parseUserSpec(user string) (uid uint32, gid *uint32, err error) {
	parts := strings.SplitN(user, ":", 2)
	uid, err = parseID(parts[0])
	if err != nil {
		return 0, nil, crex.Wrapf(ErrInvalidUserID, err, "user %q has an invalid uid", user)
	}

	if len(parts) == 2 {
		g, err := parseID(parts[1])
		if err != nil {
			return 0, nil, crex.Wrapf(ErrInvalidUserID, err, "user %q has an invalid gid", user)
		}
		gid = &g
	}
	return uid, gid, nil
}

// Parses a decimal integer as a user or group ID.
//
// Values above MaxInt32 are rejected to match runc's requirement, even though
// they are valid uint32 values.
func parseID(s string) (uint32, error) {
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, err
	}
	if v > runcMaxID {
		return 0, crex.Newf(ErrInvalidUserID, "ID %d is above the runc maximum of %d", v, runcMaxID)
	}
	return uint32(v), nil
}

// Returns the OCI spec option the container spec starts from.
//
// Uses src when it has a Linux or Windows section, and the default platform
// spec otherwise.
func baseSpecOpt(src specs.Spec) oci.SpecOpts {
	if src.Linux == nil && src.Windows == nil {
		return oci.WithDefaultSpecForPlatform(fmt.Sprintf("linux/%s", runtime.GOARCH))
	}
	return applyOCISpec(src)
}

// Sets a blocking main process when the spec has no process args.
//
// An image with no entrypoint or command, such as one started from scratch,
// has no process args, which the OCI runtime rejects ("args must not be
// empty"). Since commands are executed with exec rather than by the main
// process, a keep-alive command is sufficient. When the image already defines
// args, they are left untouched.
func withKeepAliveArgs() oci.SpecOpts {
	return func(_ context.Context, _ oci.Client, _ *containers.Container, s *specs.Spec) error {
		if s.Process == nil {
			s.Process = &specs.Process{}
		}
		if len(s.Process.Args) == 0 {
			s.Process.Args = append([]string{}, defaultKeepAlive...)
		}
		return nil
	}
}

// Bind-mounts the instance's resolv.conf into the container so commands in it
// can resolve package mirrors and other hosts.
//
// Commands such as "apt-get update" need working DNS. A base image's
// /etc/resolv.conf is typically empty or points at a resolver that is not
// present in the container, so the instance's file is mounted over it. The
// container shares the network namespace of the instance (see
// [oci.WithHostNamespace]), so the instance's resolver is reachable.
func withResolvConf() oci.SpecOpts {
	return func(_ context.Context, _ oci.Client, _ *containers.Container, s *specs.Spec) error {
		s.Mounts = append(s.Mounts, specs.Mount{
			Destination: resolvConfPath,
			Type:        "bind",
			Source:      resolvConfPath,
			Options:     []string{"rbind", "ro"},
		})
		return nil
	}
}

// Copies src into the blank spec produced by [containerd.WithNewSpec] so the
// OCI runtime spec from [agent.ExecOptions] becomes the starting point for the
// full container spec.
//
// Top-level pointer fields (Root, Process, Linux) are shallow-copied into new
// structs so that subsequent SpecOpts can modify them without mutating src.
func applyOCISpec(src specs.Spec) oci.SpecOpts {
	return func(_ context.Context, _ oci.Client, _ *containers.Container, s *specs.Spec) error {
		*s = src
		if src.Root != nil {
			r := *src.Root
			s.Root = &r
		}
		if src.Process != nil {
			p := *src.Process
			s.Process = &p
		}
		if src.Linux != nil {
			l := *src.Linux
			s.Linux = &l
		}
		return nil
	}
}

// Sets the two spec fields only containerd knows: the rootfs path (always
// "rootfs" under containerd's overlayfs snapshotter) and the cgroup path.
func withContainerdFields(cgroupsPath string) oci.SpecOpts {
	return func(_ context.Context, _ oci.Client, _ *containers.Container, s *specs.Spec) error {
		s.Root.Path = rootfsPath
		s.Linux.CgroupsPath = cgroupsPath
		return nil
	}
}
