package agent

import (
	"archive/tar"
	"context"
	"io"
	"path"
	"strings"

	"github.com/containerd/containerd/v2/core/content"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/cruciblehq/utils-go/crex"
)

// OCI whiteout markers.
const (
	whiteoutPrefix = ".wh."         // Prefix used by OCI whiteout tar entries to mark deleted paths.
	whiteoutOpaque = ".wh..wh..opq" // Name of the opaque whiteout entry that deletes all siblings in a directory.
)

// Iterates layers in order and records the winning layer for each path under src.
//
// The last layer to write a path wins. Whiteout entries are applied as they
// are found. No file data is read. Returns an error if any layer cannot be
// read, but not if src is not found.
func collectLayerEntries(ctx context.Context, cs content.Store, layers []ocispec.Descriptor, src string) (map[string]ocispec.Descriptor, error) {
	srcClean := path.Clean(src)
	entries := make(map[string]ocispec.Descriptor)
	for _, layer := range layers {
		if err := scanLayerRefs(ctx, cs, layer, srcClean, entries); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// Scans a single layer's tar headers and records the winning layer for each
// matching path under srcClean.
//
// Whiteout entries are applied. File data is always discarded without buffering.
func scanLayerRefs(ctx context.Context, cs content.Store, layer ocispec.Descriptor, srcClean string, entries map[string]ocispec.Descriptor) error {
	lr, err := openLayerReader(ctx, cs, layer)
	if err != nil {
		return err
	}
	defer lr.Close()

	tr := tar.NewReader(lr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return crex.Wrapf(ErrContainer, err, "could not read tar entry")
		}
		if err := recordTarRef(hdr, tr, layer, srcClean, entries); err != nil {
			return err
		}
	}
	return nil
}

// Records a single tar header in entries or applies a whiteout, then discards
// the entry data.
//
// Entries matching srcClean are stored with their source layer. Whiteout entries
// are applied to entries. Data is always discarded without buffering.
func recordTarRef(hdr *tar.Header, tr *tar.Reader, layer ocispec.Descriptor, srcClean string, entries map[string]ocispec.Descriptor) error {
	name := path.Join("/", hdr.Name)
	base := path.Base(name)
	if strings.HasPrefix(base, whiteoutPrefix) {
		applyWhiteout(entries, name, base)
	} else if pathUnder(name, srcClean) {
		entries[name] = layer
	}
	if _, err := io.Copy(io.Discard, tr); err != nil {
		return err
	}
	return nil
}

// Whether name equals dir or is directly or indirectly contained within it.
func pathUnder(name, dir string) bool {
	for {
		if name == dir {
			return true
		}
		parent := path.Dir(name)
		if parent == name { // reached filesystem root
			return false
		}
		name = parent
	}
}

// Applies a whiteout tar entry to entries.
//
// An opaque whiteout (.wh..wh..opq) removes all entries under the same
// directory. A regular whiteout (.wh.<name>) removes the named entry.
func applyWhiteout(entries map[string]ocispec.Descriptor, name, base string) {
	if base == whiteoutOpaque {
		dir := path.Dir(name)
		for k := range entries {
			if pathUnder(k, dir) {
				delete(entries, k)
			}
		}
	} else {
		whTarget := path.Join(path.Dir(name), strings.TrimPrefix(base, whiteoutPrefix))
		delete(entries, whTarget)
	}
}

// Streams winning entries from their source layers to w as an uncompressed tar
// stream.
//
// Layers are visited in their original order. Only the winning entry per path
// is streamed; no file data is buffered.
func streamEntries(ctx context.Context, cs content.Store, layers []ocispec.Descriptor, entries map[string]ocispec.Descriptor, w io.Writer) error {
	tw := tar.NewWriter(w)
	for _, layer := range layers {
		names := make(map[string]struct{})
		for name, winningLayer := range entries {
			if winningLayer.Digest == layer.Digest {
				names[name] = struct{}{}
			}
		}
		if len(names) == 0 {
			continue
		}
		if err := streamLayerMatches(ctx, cs, layer, names, tw); err != nil {
			return err
		}
	}
	return tw.Close()
}

// Reads layer again and streams the entries named in names to tw.
//
// Entries not in names are discarded. Data flows directly from the layer
// decompressor to the tar writer without buffering.
func streamLayerMatches(ctx context.Context, cs content.Store, layer ocispec.Descriptor, names map[string]struct{}, tw *tar.Writer) error {
	lr, err := openLayerReader(ctx, cs, layer)
	if err != nil {
		return err
	}
	defer lr.Close()

	tr := tar.NewReader(lr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return crex.Wrapf(ErrContainer, err, "could not read tar entry")
		}
		if err := streamTarEntry(hdr, tr, names, tw); err != nil {
			return err
		}
	}
	return nil
}

// Streams a single tar entry to tw if its normalized path is in names,
// otherwise discards the data. Always advances tr past the entry data.
func streamTarEntry(hdr *tar.Header, tr *tar.Reader, names map[string]struct{}, tw *tar.Writer) error {
	name := path.Join("/", hdr.Name)
	if _, ok := names[name]; !ok {
		_, err := io.Copy(io.Discard, tr)
		return err
	}
	hdr.Name = name
	if err := tw.WriteHeader(hdr); err != nil {
		return crex.Wrapf(ErrContainer, err, "could not write tar header for %q", name)
	}
	if _, err := io.Copy(tw, tr); err != nil {
		return crex.Wrapf(ErrContainer, err, "could not write tar data for %q", name)
	}
	return nil
}
