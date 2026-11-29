package agent

import (
	"os"
	"testing"

	"github.com/cruciblehq/spec/manifest"
)

func TestBlueprintRecordRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := testRequest()
	if err := writeBlueprintRecord(dir, in); err != nil {
		t.Fatalf("writeBlueprintRecord() = %v", err)
	}

	records, err := readBlueprintRecords(dir)
	if err != nil {
		t.Fatalf("readBlueprintRecords() = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("readBlueprintRecords() returned %d records, want 1", len(records))
	}
	same, err := sameRequest(records[0], in)
	if err != nil || !same {
		t.Errorf("record = %+v, want %+v", records[0], in)
	}
}

func TestBlueprintRecordOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	a := testRequest()
	if err := writeBlueprintRecord(dir, a); err != nil {
		t.Fatalf("writeBlueprintRecord() = %v", err)
	}
	info, err := os.Stat(blueprintRecordPath(dir, a.Blueprint))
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
	if err != nil || len(records) != 0 {
		t.Errorf("readBlueprintRecords() = %v, %v, want no records", records, err)
	}
}

func TestRemoveBlueprintRecordMissing(t *testing.T) {
	if err := removeBlueprintRecord(t.TempDir(), manifest.BlueprintID{Name: "acme/shop", Version: "1.0.0"}); err != nil {
		t.Errorf("removeBlueprintRecord() = %v, want nil", err)
	}
}
