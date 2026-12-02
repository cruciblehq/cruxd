package agent

import (
	"context"
	"encoding/json"
	"io"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	imgarchive "github.com/containerd/containerd/v2/core/images/archive"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/errdefs"
	"github.com/containerd/platforms"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/crex"
)

// Imports an OCI image archive into the agent's image store.
//
// The archive must be in OCI tar format, as [Client.ExportImage] writes it.
// When the archive holds several images, only the first is kept. The image is
// named by the digest of its manifest and unpacked so all layer snapshots
// exist.
func (c *Client) ImportImage(ctx context.Context, r io.Reader) (agent.ImageID, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	ctx = namespaces.WithNamespace(ctx, c.namespace)
	img, err := c.importArchive(ctx, r)
	if err != nil {
		return "", err
	}
	if err := img.Unpack(ctx, overlayfsSnapshotter); err != nil {
		return "", crex.Wrap(ErrImport, err)
	}
	return agent.ImageID(img.Name()), nil
}

// Writes the image as an OCI tar archive to w.
//
// The archive holds all layer blobs, manifests, and config descriptors, and
// can be imported again with [Client.ImportImage]. Fails with an error
// wrapping [agent.ErrImageNotFound] when the store has no such image.
func (c *Client) ExportImage(ctx context.Context, image agent.ImageID, w io.Writer) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctx = namespaces.WithNamespace(ctx, c.namespace)
	if _, err := c.image(ctx, image); err != nil {
		return err
	}

	// The Docker manifest needs image names that are references, which a
	// digest is not.
	err := c.conn.Export(ctx, w,
		imgarchive.WithImage(c.conn.ImageService(), string(image)),
		imgarchive.WithSkipDockerManifest(),
	)
	if err != nil {
		return crex.Wrap(ErrContainer, err)
	}
	return nil
}

// Returns the directory at path in the image as an uncompressed tar stream.
//
// path is passed through [path.Clean] and matched against the merged view of
// all image layers. Fails with an error wrapping [agent.ErrImageNotFound] when
// the store has no such image, and [agent.ErrPathNotFound] when no layer holds
// path. The caller must close the returned [io.ReadCloser].
func (c *Client) ExportImageFiles(ctx context.Context, image agent.ImageID, path string) (io.ReadCloser, error) {
	if err := c.checkOpen(); err != nil {
		return nil, err
	}
	ctx = namespaces.WithNamespace(ctx, c.namespace)
	img, err := c.image(ctx, image)
	if err != nil {
		return nil, err
	}
	cs := c.conn.ContentStore()
	mfst, err := images.Manifest(ctx, cs, img.Target(), nil)
	if err != nil {
		return nil, crex.Wrap(ErrContainer, err)
	}
	entries, err := collectLayerEntries(ctx, cs, mfst.Layers, path)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, crex.Newf(agent.ErrPathNotFound, "no layer of image %q holds path %q", image, path)
	}
	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(streamEntries(ctx, cs, mfst.Layers, entries, pw))
	}()
	return pr, nil
}

// Returns the config of the image.
//
// The config holds the execution defaults baked into the image, which
// [agent.ExecOptions] can override. Fails with an error wrapping
// [agent.ErrImageNotFound] when the store has no such image.
func (c *Client) ReadImageConfig(ctx context.Context, image agent.ImageID) (agent.ImageConfig, error) {
	if err := c.checkOpen(); err != nil {
		return agent.ImageConfig{}, err
	}
	ctx = namespaces.WithNamespace(ctx, c.namespace)
	img, err := c.image(ctx, image)
	if err != nil {
		return agent.ImageConfig{}, err
	}
	_, cfg, err := readImageConfig(ctx, c.conn.ContentStore(), img.Target())
	if err != nil {
		return agent.ImageConfig{}, err
	}
	return cfg.Config, nil
}

// Removes the image from the store.
//
// The caller makes sure no container uses the image. Fails with an error
// wrapping [agent.ErrImageNotFound] when the store has no such image.
func (c *Client) RemoveImage(ctx context.Context, image agent.ImageID) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	ctx = namespaces.WithNamespace(ctx, c.namespace)
	err := c.conn.ImageService().Delete(ctx, string(image))
	if errdefs.IsNotFound(err) {
		return crex.Newf(agent.ErrImageNotFound, "image %q is not in the store", image)
	}
	if err != nil {
		return crex.Wrap(ErrContainer, err)
	}
	return nil
}

// Returns the image named id in the namespace of ctx.
//
// Fails with an error wrapping [agent.ErrImageNotFound] when the namespace
// has no such image.
func (c *Client) image(ctx context.Context, id agent.ImageID) (containerd.Image, error) {
	img, err := c.conn.GetImage(ctx, string(id))
	if errdefs.IsNotFound(err) {
		return nil, crex.Newf(agent.ErrImageNotFound, "image %q is not in the store", id)
	}
	if err != nil {
		return nil, crex.Wrap(ErrContainer, err)
	}
	return img, nil
}

// Imports the OCI image archive r into the namespace of ctx and returns its
// first image, named by the digest of its manifest.
//
// When the archive names its image by an index, the manifest for the
// platform of the instance is used. The names the archive gives its images
// are removed, so the digest is the only name. The image is not unpacked.
func (c *Client) importArchive(ctx context.Context, r io.Reader) (containerd.Image, error) {
	imgs, err := c.conn.Import(ctx, r, containerd.WithDigestRef(digest.Digest.String))
	if err != nil {
		return nil, crex.Wrap(ErrImport, err)
	}
	if len(imgs) == 0 {
		return nil, crex.Newf(ErrMissingImage, "image archive holds no image")
	}
	target, err := manifestDescriptor(ctx, c.conn.ContentStore(), imgs[0].Target)
	if err != nil {
		return nil, err
	}
	rec, err := registerImage(ctx, c.conn, target)
	if err != nil {
		return nil, err
	}
	is := c.conn.ImageService()
	for _, img := range imgs {
		if img.Name == rec.Name {
			continue
		}
		if err := is.Delete(ctx, img.Name); err != nil && !errdefs.IsNotFound(err) {
			return nil, crex.Wrap(ErrImport, err)
		}
	}
	return containerd.NewImage(c.conn, rec), nil
}

// Returns the descriptor of the image manifest desc names.
//
// desc is returned when it is a manifest. For an index, the first manifest
// for the platform of the instance is resolved in turn.
func manifestDescriptor(ctx context.Context, cs content.Store, desc ocispec.Descriptor) (ocispec.Descriptor, error) {
	if !images.IsIndexType(desc.MediaType) {
		return desc, nil
	}
	data, err := content.ReadBlob(ctx, cs, desc)
	if err != nil {
		return ocispec.Descriptor{}, crex.Wrap(ErrImport, err)
	}
	var idx ocispec.Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return ocispec.Descriptor{}, crex.Wrapf(ErrImport, err, "index %s cannot be decoded", desc.Digest)
	}
	platform := platforms.Default()
	for _, m := range idx.Manifests {
		if m.Platform == nil || platform.Match(*m.Platform) {
			return manifestDescriptor(ctx, cs, m)
		}
	}
	return ocispec.Descriptor{}, crex.Newf(ErrMissingImage, "index %s has no manifest for platform %q", desc.Digest, platforms.DefaultString())
}

// Reads and decodes the OCI manifest and image config for target from cs.
func readImageConfig(ctx context.Context, cs content.Store, target ocispec.Descriptor) (ocispec.Manifest, ocispec.Image, error) {
	mfst, err := images.Manifest(ctx, cs, target, nil)
	if err != nil {
		return ocispec.Manifest{}, ocispec.Image{}, crex.Wrap(ErrContainer, err)
	}
	configData, err := content.ReadBlob(ctx, cs, mfst.Config)
	if err != nil {
		return ocispec.Manifest{}, ocispec.Image{}, crex.Wrapf(ErrContainer, err, "could not read image config")
	}
	var cfg ocispec.Image
	if err := json.Unmarshal(configData, &cfg); err != nil {
		return ocispec.Manifest{}, ocispec.Image{}, crex.Wrapf(ErrContainer, err, "could not decode image config")
	}
	return mfst, cfg, nil
}

// Registers the manifest descriptor in the containerd image service under its
// digest, and returns the record.
//
// An existing record with that name is updated in place, so the call is safe
// to repeat for the same manifest.
func registerImage(ctx context.Context, conn *containerd.Client, mfstDesc ocispec.Descriptor) (images.Image, error) {
	rec := images.Image{Name: mfstDesc.Digest.String(), Target: mfstDesc}
	created, err := conn.ImageService().Create(ctx, rec)
	if err == nil {
		return created, nil
	}
	if !errdefs.IsAlreadyExists(err) {
		return images.Image{}, crex.Wrapf(ErrContainer, err, "register image")
	}
	updated, err := conn.ImageService().Update(ctx, rec)
	if err != nil {
		return images.Image{}, crex.Wrapf(ErrContainer, err, "register image")
	}
	return updated, nil
}
