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

// What the agent keeps of a blueprint across restarts.
type blueprintRecord struct {
	ID      manifest.BlueprintID     `codec:"id"`      // Identity of the blueprint.
	Info    agent.BlueprintInfo      `codec:"info"`    // Description the blueprint was created from, without its token.
	Images  map[string]agent.ImageID `codec:"images"`  // Image of each service in the blueprint's store, by service ID.
	Started bool                     `codec:"started"` // Whether the blueprint is started.
}

// Writes rec into dir as the record of its blueprint.
//
// Only the current user can read the record, since environments can hold
// secrets.
func writeBlueprintRecord(dir string, rec blueprintRecord) error {
	data, err := codec.Encode(rec, blueprintFormat)
	if err != nil {
		return crex.Wrap(ErrBlueprint, err)
	}
	if err := file.WriteFile(blueprintRecordPath(dir, rec.ID), data, file.OwnerFileMode); err != nil {
		return crex.Wrap(ErrBlueprint, err)
	}
	return nil
}

// Reads every blueprint record in dir.
//
// A missing directory holds no records. A record that cannot be decoded is an
// error.
func readBlueprintRecords(dir string) ([]blueprintRecord, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, crex.Wrap(ErrBlueprint, err)
	}
	var records []blueprintRecord
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), blueprintRecordExt) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, crex.Wrap(ErrBlueprint, err)
		}
		var rec blueprintRecord
		if err := codec.Decode(data, &rec, blueprintFormat); err != nil {
			return nil, crex.Wrapf(ErrBlueprint, err, "blueprint record %q cannot be decoded", e.Name())
		}
		records = append(records, rec)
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
