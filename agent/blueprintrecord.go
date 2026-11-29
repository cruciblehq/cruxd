package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/codec"
	"github.com/cruciblehq/utils-go/crex"
	"github.com/cruciblehq/utils-go/file"
)

// Storage of blueprint records.
const (
	blueprintRecordExt = ".json"    // Extension of a blueprint record.
	blueprintFormat    = codec.JSON // Encoding of a blueprint record.
)

// Writes req into dir as the record of its blueprint.
//
// Only the current user can read the record, since environments can hold
// secrets.
func writeBlueprintRecord(dir string, req agent.ApplyRequest) error {
	data, err := codec.Encode(req, blueprintFormat)
	if err != nil {
		return crex.Wrap(ErrBlueprint, err)
	}
	if err := file.WriteFile(blueprintRecordPath(dir, req.Blueprint), data, file.OwnerFileMode); err != nil {
		return crex.Wrap(ErrBlueprint, err)
	}
	return nil
}

// Reads the request of every blueprint recorded in dir.
//
// A missing directory holds no records. A record that cannot be decoded is an
// error.
func readBlueprintRecords(dir string) ([]agent.ApplyRequest, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, crex.Wrap(ErrBlueprint, err)
	}
	var records []agent.ApplyRequest
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), blueprintRecordExt) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, crex.Wrap(ErrBlueprint, err)
		}
		var req agent.ApplyRequest
		if err := codec.Decode(data, &req, blueprintFormat); err != nil {
			return nil, crex.Wrapf(ErrBlueprint, err, "blueprint record %q cannot be decoded", e.Name())
		}
		records = append(records, req)
	}
	return records, nil
}

// Removes the record of blueprint id from dir.
//
// A missing record is not an error.
func removeBlueprintRecord(dir string, id manifest.BlueprintID) error {
	if err := os.Remove(blueprintRecordPath(dir, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return crex.Wrap(ErrBlueprint, err)
	}
	return nil
}

// Returns the path of the record of blueprint id in dir.
func blueprintRecordPath(dir string, id manifest.BlueprintID) string {
	return filepath.Join(dir, fmt.Sprintf("%s%s", id, blueprintRecordExt))
}
