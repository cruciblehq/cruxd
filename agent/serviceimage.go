package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/errdefs"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/spec/reference"
	"github.com/cruciblehq/spec/registry"
	"github.com/cruciblehq/spec/registry/cache"
	"github.com/cruciblehq/utils-go/crex"
)

// Prefix of the name each service's image gets in a blueprint's store.
const serviceImagePrefix = "crucible/service"

// Launch token of an apply request, with the registry that issued it.
//
// The zero value has no token.
type launchToken struct {
	issuer reference.Registry // Registry that issued the token, the only one it is sent to.
	token  string             // Token sent to the issuer.
}

// Returns the token when registry is its issuer, and no credential otherwise.
func (t launchToken) Credential(_ context.Context, registry reference.Registry) (string, error) {
	if registry != t.issuer {
		return "", nil
	}
	return t.token, nil
}

// Returns the name of the image of the service with ID id in a blueprint's
// store.
func serviceImageName(id string) agent.ImageID {
	return agent.ImageID(fmt.Sprintf("%s/%s", serviceImagePrefix, id))
}

// Puts the package archive r into the agent's archive cache, for the blueprint
// with identifier id.
//
// The archive is a local resource crux packed. [Client.Apply] finds it by
// its digest when a service names that local resource frozen to the digest,
// so the agent never reads the local file itself. Refused with an error
// tagged [agent.ErrLocalResource] when the agent does not accept local
// resources.
func (c *Client) ImportPackage(_ context.Context, id manifest.BlueprintID, r io.Reader) error {
	if !c.localResources {
		return crex.Tag(crex.Newf(ErrBlueprint, "the agent does not accept local resources for blueprint %q", id), agent.ErrLocalResource)
	}
	if err := id.Validate(); err != nil {
		return err
	}
	if _, err := c.cache.Put("", r); err != nil {
		return crex.Wrap(ErrImport, err)
	}
	return nil
}

// Puts the image of the service with ID id in namespace ns, under
// [serviceImageName].
//
// Does nothing when ns already has it. src is the frozen reference of the
// service, which is pulled through the agent's archive cache. A service in a
// registry is pulled with token, which only the registry that issued it
// receives. A local resource is found in the cache, where
// [Client.ImportPackage] put it, and is refused with an error tagged
// [agent.ErrLocalResource] when the agent does not accept local resources.
// The image must have an entrypoint or a command.
func (c *Client) serviceImage(ctx context.Context, ns, id, src string, token launchToken) error {
	ref, err := reference.Parse(src, string(manifest.TypeService))
	if err != nil {
		return crex.Wrapf(ErrBlueprint, err, "service %q", id)
	}
	if ref.IsLocal() && !c.localResources {
		return crex.Tag(crex.Newf(ErrBlueprint, "service %q is the local resource %q, which the agent does not accept", id, ref.LocalPath()), agent.ErrLocalResource)
	}
	ctx = namespaces.WithNamespace(ctx, ns)
	is := c.conn.ImageService()
	name := string(serviceImageName(id))

	img, err := is.Get(ctx, name)
	if errdefs.IsNotFound(err) {
		var target ocispec.Descriptor
		target, err = c.pullImage(ctx, ref, token)
		if err != nil {
			return err
		}
		img, err = is.Create(ctx, images.Image{Name: name, Target: target})
	}
	if err != nil {
		return wrapContainerd(err)
	}

	_, cfg, err := readImageConfig(ctx, c.conn.ContentStore(), img.Target)
	if err != nil {
		return err
	}
	if len(cfg.Config.Entrypoint) == 0 && len(cfg.Config.Cmd) == 0 {
		return crex.Newf(ErrBlueprint, "image of service %q has no entrypoint or command", id)
	}
	return nil
}

// Pulls the frozen reference ref and imports its image into the namespace of
// ctx.
//
// The archive goes through the agent's archive cache. For a registry, token
// is sent only if the registry issued it. An archive whose digest is not the
// digest of the reference is refused with an error tagged
// [agent.ErrDigestMismatch]. Returns the target of the imported image.
func (c *Client) pullImage(ctx context.Context, ref *reference.Reference, token launchToken) (ocispec.Descriptor, error) {
	var client *registry.Client
	if !ref.IsLocal() {
		var err error
		if client, err = registry.NewClient(ref.Registry(), token, nil); err != nil {
			return ocispec.Descriptor{}, crex.Wrap(ErrPull, err)
		}
	}
	result, err := registry.Pull(ctx, client, c.cache, ref)
	if errors.Is(err, cache.ErrDigestMismatch) {
		return ocispec.Descriptor{}, crex.Tag(crex.Wrap(ErrPull, err), agent.ErrDigestMismatch)
	}
	if err != nil {
		return ocispec.Descriptor{}, crex.Wrap(ErrPull, err)
	}
	pulled, err := reference.ParseDigest(result.Digest)
	if err != nil {
		return ocispec.Descriptor{}, crex.Wrap(ErrPull, err)
	}
	if !pulled.Equal(ref.Digest()) {
		return ocispec.Descriptor{}, crex.Tag(crex.Newf(ErrPull, "archive of %q has digest %q where %q is expected", ref, pulled, ref.Digest()), agent.ErrDigestMismatch)
	}
	return c.importImageFile(ctx, filepath.Join(result.Extracted, manifest.ImageFile))
}

// Imports the OCI image archive at path into the namespace of ctx and returns
// the target of its first image.
func (c *Client) importImageFile(ctx context.Context, path string) (ocispec.Descriptor, error) {
	f, err := os.Open(path)
	if err != nil {
		return ocispec.Descriptor{}, crex.Wrap(ErrImport, err)
	}
	defer f.Close()
	imgs, err := c.conn.Import(ctx, f)
	if err != nil {
		return ocispec.Descriptor{}, crex.Wrap(ErrImport, err)
	}
	if len(imgs) == 0 {
		return ocispec.Descriptor{}, crex.Wrap(ErrImport, ErrNoImages)
	}
	return imgs[0].Target, nil
}
