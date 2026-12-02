package agent

import (
	"context"
	"errors"
	"io"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/cruciblehq/utils-go/archive"
	"github.com/cruciblehq/utils-go/crex"
	"github.com/cruciblehq/utils-go/iox"
)

// Opens the content at desc from cs, decompressing gzip layers automatically.
//
// Closing the returned reader closes the decompressor and the content. The
// caller must close it when done.
func openLayerReader(ctx context.Context, cs content.Store, desc ocispec.Descriptor) (io.ReadCloser, error) {
	ra, err := cs.ReaderAt(ctx, desc)
	if err != nil {
		return nil, crex.Wrapf(ErrContainer, err, "could not read layer %s", desc.Digest)
	}
	format := archive.Tar
	switch desc.MediaType {
	case ocispec.MediaTypeImageLayerGzip, images.MediaTypeDockerSchema2LayerGzip:
		format = archive.Gzip
	}
	dr, err := archive.Decompress(content.NewReader(ra), format)
	if err != nil {
		ra.Close()
		return nil, crex.Wrapf(ErrContainer, err, "could not decompress layer")
	}
	return iox.NewReadCloser(dr, func() error {
		return errors.Join(dr.Close(), ra.Close())
	}), nil
}
