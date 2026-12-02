package agent

import (
	"os"
	"reflect"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
)

func testRecord(started bool) blueprintRecord {
	return blueprintRecord{
		ID:      testBlueprintID,
		Info:    testInfo(),
		Images:  map[string]agent.ImageID{"api": "sha256:def"},
		Started: started,
	}
}

func TestBlueprintRecordRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := testRecord(true)
	if err := writeBlueprintRecord(dir, in); err != nil {
		t.Fatalf("writeBlueprintRecord() = %v", err)
	}
	records, err := readBlueprintRecords(dir)
	if err != nil {
		t.Fatalf("readBlueprintRecords() = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("readBlueprintRecords() = %d records, want 1", len(records))
	}
	if !reflect.DeepEqual(records[0], in) {
		t.Errorf("record = %+v, want %+v", records[0], in)
	}
}

func TestWriteBlueprintRecordReplacesStarted(t *testing.T) {
	dir := t.TempDir()
	if err := writeBlueprintRecord(dir, testRecord(true)); err != nil {
		t.Fatal(err)
	}
	if err := writeBlueprintRecord(dir, testRecord(false)); err != nil {
		t.Fatal(err)
	}
	records, err := readBlueprintRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("readBlueprintRecords() = %d records, want 1", len(records))
	}
	if records[0].Started {
		t.Error("Started = true, want false")
	}
}

func TestBlueprintRecordMode(t *testing.T) {
	dir := t.TempDir()
	if err := writeBlueprintRecord(dir, testRecord(false)); err != nil {
		t.Fatalf("writeBlueprintRecord() = %v", err)
	}
	info, err := os.Stat(blueprintRecordPath(dir, testBlueprintID))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("record mode = %o, want %o", mode, 0o600)
	}
}

func TestBlueprintRecordPath(t *testing.T) {
	got := blueprintRecordPath("/state", manifest.BlueprintID{Name: "acme/shop", Version: "1.2.3"})
	if got != "/state/acme.shop.1.2.3.json" {
		t.Errorf("blueprintRecordPath() = %q, want %q", got, "/state/acme.shop.1.2.3.json")
	}
}

func TestReadBlueprintRecordsMissingDirectory(t *testing.T) {
	records, err := readBlueprintRecords("/does/not/exist")
	if err != nil {
		t.Errorf("readBlueprintRecords() = %v, want nil", err)
	}
	if len(records) != 0 {
		t.Errorf("readBlueprintRecords() = %d records, want 0", len(records))
	}
}

func TestRemoveBlueprintRecord(t *testing.T) {
	dir := t.TempDir()
	if err := writeBlueprintRecord(dir, testRecord(false)); err != nil {
		t.Fatal(err)
	}
	if err := removeBlueprintRecord(dir, testBlueprintID); err != nil {
		t.Fatalf("removeBlueprintRecord() = %v", err)
	}
	records, err := readBlueprintRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Errorf("readBlueprintRecords() = %d records, want 0", len(records))
	}
}

func TestRemoveBlueprintRecordMissing(t *testing.T) {
	if err := removeBlueprintRecord(t.TempDir(), testBlueprintID); err != nil {
		t.Errorf("removeBlueprintRecord() = %v, want nil", err)
	}
}
