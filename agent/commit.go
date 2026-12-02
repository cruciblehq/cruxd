package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/pkg/rootfs"
	"github.com/opencontainers/go-digest"
	imgspecs "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/crex"
)

// Content store keys of the images a commit writes.
const (
	configBlobRefPrefix   = "config"                              // Content store ref key prefix for image config blobs.
	manifestBlobRefPrefix = "manifest"                            // Content store ref key prefix for image manifest blobs.
	gcLabelConfig         = "containerd.io/gc.ref.content.config" // Containerd GC label key that links a manifest to its config blob.
	gcLabelLayerFormat    = "containerd.io/gc.ref.content.l.%d"   // Format of the containerd GC label key that links a manifest to its layer at an index.
	ociSchemaVersion      = 2                                     // Schema version of OCI image manifests.
)

// Returns a new image identical to img but with cfg as its image configuration.
//
// cfg replaces the Config section of the OCI image. All remaining image fields
// are inherited from img. A history entry is appended with createdBy, the
// current time, and EmptyLayer set since no filesystem layer is added. The
// new image is named by the digest of its manifest. The original img is not
// modified.
func configureImage(ctx context.Context, conn *containerd.Client, img containerd.Image, cfg ocispec.ImageConfig, createdBy string) (agent.ImageID, error) {
	mfst, imgCfg, err := readImageConfig(ctx, conn.ContentStore(), img.Target())
	if err != nil {
		return "", err
	}
	imgCfg.Config = cfg
	now := time.Now()
	imgCfg.History = append(imgCfg.History, ocispec.History{
		Created:    &now,
		CreatedBy:  createdBy,
		EmptyLayer: true,
	})
	return writeNewImage(ctx, conn, mfst, imgCfg, nil)
}

// Commits the diff of snapshotID as a new image layer appended to img.
//
// Creates a temporary lease to protect the new blob from GC until the
// manifest's GC labels are written. When cfgOverride is not nil it replaces
// the image config. The history entry records createdBy. Returns the new
// image.
func commitSnapshotDiff(ctx context.Context, conn *containerd.Client, img containerd.Image, snapshotID, snapshotterName string, cfgOverride *ocispec.ImageConfig, createdBy string) (agent.ImageID, error) {
	leaseCtx, doneLease, err := conn.WithLease(ctx)
	if err != nil {
		return "", crex.Wrapf(ErrContainer, err, "create lease")
	}
	defer doneLease(ctx)

	snapshotter := conn.SnapshotService(snapshotterName)
	layerDesc, err := rootfs.CreateDiff(leaseCtx, snapshotID, snapshotter, conn.DiffService())
	if err != nil {
		return "", crex.Wrapf(ErrContainer, err, "create diff")
	}

	diffID, err := uncompressedDigest(leaseCtx, conn, layerDesc)
	if err != nil {
		return "", crex.Wrapf(ErrContainer, err, "compute diff ID")
	}

	return appendLayerToImage(leaseCtx, conn, img, layerDesc, diffID, cfgOverride, createdBy)
}

// Computes the digest of the uncompressed content behind desc.
//
// Reads the compressed blob from the content store, decompresses it, and
// returns the sha256 digest of the resulting stream.
func uncompressedDigest(ctx context.Context, conn *containerd.Client, desc ocispec.Descriptor) (digest.Digest, error) {
	lr, err := openLayerReader(ctx, conn.ContentStore(), desc)
	if err != nil {
		return "", err
	}
	defer lr.Close()

	digester := digest.SHA256.Digester()
	if _, err := io.Copy(digester.Hash(), lr); err != nil {
		return "", err
	}
	return digester.Digest(), nil
}

// Creates a new image by appending a layer to img's manifest.
//
// The new config includes diffID in its DiffIDs and a history entry stamped
// with the current time and createdBy. When cfgOverride is not nil it
// replaces the image config from img. Returns the new image.
func appendLayerToImage(ctx context.Context, conn *containerd.Client, img containerd.Image, layerDesc ocispec.Descriptor, diffID digest.Digest, cfgOverride *ocispec.ImageConfig, createdBy string) (agent.ImageID, error) {
	mfst, cfg, err := readImageConfig(ctx, conn.ContentStore(), img.Target())
	if err != nil {
		return "", err
	}
	if cfgOverride != nil {
		cfg.Config = *cfgOverride
	}
	now := time.Now()
	cfg.RootFS.DiffIDs = append(cfg.RootFS.DiffIDs, diffID)
	cfg.History = append(cfg.History, ocispec.History{
		Created:   &now,
		CreatedBy: createdBy,
	})
	return writeNewImage(ctx, conn, mfst, cfg, &layerDesc)
}

// Writes a new image to the content store and returns it, named by the digest
// of its manifest.
//
// Uses parentMfst and cfg to build the manifest. When extraLayer is not nil
// it is appended to the manifest's layer list.
func writeNewImage(ctx context.Context, conn *containerd.Client, parentMfst ocispec.Manifest, cfg ocispec.Image, extraLayer *ocispec.Descriptor) (agent.ImageID, error) {
	mfstDesc, err := writeImageManifest(ctx, conn, parentMfst, cfg, extraLayer)
	if err != nil {
		return "", err
	}
	rec, err := registerImage(ctx, conn, mfstDesc)
	if err != nil {
		return "", err
	}
	return agent.ImageID(rec.Name), nil
}

// Writes config and manifest blobs to the content store.
//
// GC reference labels are set on the manifest so the garbage collector can
// trace reachability to config and layer blobs. Returns the manifest descriptor.
func writeImageManifest(ctx context.Context, conn *containerd.Client, parentMfst ocispec.Manifest, cfg ocispec.Image, extraLayer *ocispec.Descriptor) (ocispec.Descriptor, error) {
	cs := conn.ContentStore()

	configDesc, err := writeConfigBlob(ctx, cs, cfg)
	if err != nil {
		return ocispec.Descriptor{}, err
	}

	layers := append([]ocispec.Descriptor{}, parentMfst.Layers...)
	if extraLayer != nil {
		layers = append(layers, *extraLayer)
	}

	// GC reference labels let the garbage collector trace reachability from
	// the manifest to its config and layer blobs. Without them the GC may
	// remove layer blobs before Unpack runs.
	gcLabels := map[string]string{
		gcLabelConfig: configDesc.Digest.String(),
	}
	for i, layer := range layers {
		gcLabels[fmt.Sprintf(gcLabelLayerFormat, i)] = layer.Digest.String()
	}

	newMfst := ocispec.Manifest{
		Versioned: imgspecs.Versioned{SchemaVersion: ociSchemaVersion},
		MediaType: ocispec.MediaTypeImageManifest,
		Config:    configDesc,
		Layers:    layers,
	}
	return writeManifestBlob(ctx, cs, newMfst, gcLabels)
}

// Writes the given image config to the content store as a blob.
//
// The descriptor is computed from the raw JSON bytes before writing, so the
// digest and size are always consistent with the stored content. The content
// store ref key is the encoded digest with a [configBlobRefPrefix]. WriteBlob
// is idempotent, so calling this with an identical config is safe. Returns the
// descriptor for the written blob.
func writeConfigBlob(ctx context.Context, cs content.Store, cfg ocispec.Image) (ocispec.Descriptor, error) {
	data, err := json.Marshal(cfg)
	if err != nil {
		return ocispec.Descriptor{}, crex.Wrapf(ErrContainer, err, "encode config")
	}
	desc := ocispec.Descriptor{
		MediaType: ocispec.MediaTypeImageConfig,
		Digest:    digest.FromBytes(data),
		Size:      int64(len(data)),
	}
	if err := content.WriteBlob(ctx, cs,
		fmt.Sprintf("%s-%s", configBlobRefPrefix, desc.Digest.Encoded()),
		bytes.NewReader(data), desc,
	); err != nil {
		return ocispec.Descriptor{}, crex.Wrapf(ErrContainer, err, "write config")
	}
	return desc, nil
}

// Writes the given manifest to the content store as a blob with gcLabels.
//
// gcLabels is applied both at write time and via a follow-up Update call, which
// ensures the labels are present even when the blob already existed in the
// store. The returned descriptor carries the media type, digest, and byte size
// needed to reference the manifest from an index or image service entry.
func writeManifestBlob(ctx context.Context, cs content.Store, mfst ocispec.Manifest, gcLabels map[string]string) (ocispec.Descriptor, error) {
	data, err := json.Marshal(mfst)
	if err != nil {
		return ocispec.Descriptor{}, crex.Wrapf(ErrContainer, err, "encode manifest")
	}
	desc := ocispec.Descriptor{
		MediaType: ocispec.MediaTypeImageManifest,
		Digest:    digest.FromBytes(data),
		Size:      int64(len(data)),
	}
	if err := content.WriteBlob(ctx, cs,
		fmt.Sprintf("%s-%s", manifestBlobRefPrefix, desc.Digest.Encoded()),
		bytes.NewReader(data), desc,
		content.WithLabels(gcLabels),
	); err != nil {
		return ocispec.Descriptor{}, crex.Wrapf(ErrContainer, err, "write manifest")
	}
	if _, err := cs.Update(ctx, content.Info{
		Digest: desc.Digest,
		Labels: gcLabels,
	}, "labels"); err != nil {
		return ocispec.Descriptor{}, crex.Wrapf(ErrContainer, err, "update manifest gc labels")
	}
	return desc, nil
}
