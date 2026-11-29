package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
)

func TestImportPackage(t *testing.T) {
	fa := &fakeAgent{}
	srv := httptest.NewServer(New(fa, enrolled(), Build{}))
	defer srv.Close()

	blueprint := manifest.BlueprintID{Name: "acme/shop", Version: "2.0.0"}
	resp := postData(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointImportPackage), agent.MediaTypeImportPackageRequest, agent.ImportPackageRequest{Blueprint: blueprint}, agent.MediaTypePackageArchive, "package")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if fa.importedTo != blueprint || fa.packaged != "package" {
		t.Errorf("imported %q to %v, want %q to %v", fa.packaged, fa.importedTo, "package", blueprint)
	}
}

func TestImportPackageWrongDataType(t *testing.T) {
	srv := httptest.NewServer(New(&fakeAgent{}, enrolled(), Build{}))
	defer srv.Close()

	resp := postData(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointImportPackage), agent.MediaTypeImportPackageRequest, agent.ImportPackageRequest{}, agent.MediaTypeImageArchive, "x")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
}

func TestApply(t *testing.T) {
	fa := &fakeAgent{}
	srv := httptest.NewServer(New(fa, enrolled(), Build{}))
	defer srv.Close()

	req := agent.ApplyRequest{Blueprint: manifest.BlueprintID{Name: "acme/shop", Version: "3.0.0"}, Compute: "c1", Token: "token", TokenRegistry: "https://hub.example.com"}
	resp := post(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointApply), agent.MediaTypeApplyRequest, req)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if fa.applied.Blueprint != req.Blueprint || fa.applied.Compute != "c1" || fa.applied.Token != "token" || fa.applied.TokenRegistry != req.TokenRegistry {
		t.Errorf("applied = %+v, want blueprint acme.shop.3.0.0 on c1 with token", fa.applied)
	}
}

func TestApplyInvalid(t *testing.T) {
	srv := httptest.NewServer(New(&fakeAgent{err: agent.ErrInvalidApply}, enrolled(), Build{}))
	defer srv.Close()

	resp := post(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointApply), agent.MediaTypeApplyRequest, agent.ApplyRequest{})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
}

func TestApplyChanged(t *testing.T) {
	srv := httptest.NewServer(New(&fakeAgent{err: agent.ErrBlueprintChanged}, enrolled(), Build{}))
	defer srv.Close()

	resp := post(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointApply), agent.MediaTypeApplyRequest, agent.ApplyRequest{})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("status = %d, want 409", resp.StatusCode)
	}
}

func TestApplyWrongMediaType(t *testing.T) {
	srv := httptest.NewServer(New(&fakeAgent{}, enrolled(), Build{}))
	defer srv.Close()

	resp := post(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointApply), agent.MediaTypeLoadRequest, agent.ApplyRequest{})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
}

func TestInspectBlueprint(t *testing.T) {
	fa := &fakeAgent{}
	srv := httptest.NewServer(New(fa, enrolled(), Build{}))
	defer srv.Close()

	blueprint := manifest.BlueprintID{Name: "acme/shop", Version: "3.0.0"}
	resp := post(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointInspectBlueprint), agent.MediaTypeInspectBlueprintRequest, agent.InspectBlueprintRequest{Blueprint: blueprint})
	var ir agent.InspectBlueprintResponse
	decodeBody(t, resp, &ir)
	if fa.blueprint != blueprint {
		t.Errorf("inspected %v, want %v", fa.blueprint, blueprint)
	}
	if ir.Status.Blueprint != blueprint || len(ir.Status.Replicas) != 1 || !ir.Status.Replicas[0].Workers[0].Running {
		t.Errorf("status = %+v, want one running replica of %v", ir.Status, blueprint)
	}
}

func TestInspectBlueprintNotFound(t *testing.T) {
	srv := httptest.NewServer(New(&fakeAgent{err: agent.ErrNotFound}, enrolled(), Build{}))
	defer srv.Close()

	resp := post(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointInspectBlueprint), agent.MediaTypeInspectBlueprintRequest, agent.InspectBlueprintRequest{})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}

func TestListBlueprints(t *testing.T) {
	srv := httptest.NewServer(New(&fakeAgent{}, enrolled(), Build{}))
	defer srv.Close()

	resp := post(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointListBlueprints), agent.MediaTypeListBlueprintsRequest, agent.ListBlueprintsRequest{})
	var lr agent.ListBlueprintsResponse
	decodeBody(t, resp, &lr)
	if len(lr.Blueprints) != 2 || lr.Blueprints[1].Version != "2.0.0" {
		t.Errorf("blueprints = %v, want acme.shop.1.0.0 and acme.shop.2.0.0", lr.Blueprints)
	}
}

func TestDestroyBlueprint(t *testing.T) {
	fa := &fakeAgent{}
	srv := httptest.NewServer(New(fa, enrolled(), Build{}))
	defer srv.Close()

	blueprint := manifest.BlueprintID{Name: "acme/shop", Version: "3.0.0"}
	resp := post(t, fmt.Sprintf("%s%s", srv.URL, agent.EndpointDestroyBlueprint), agent.MediaTypeDestroyBlueprintRequest, agent.DestroyBlueprintRequest{Blueprint: blueprint})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if fa.blueprint != blueprint {
		t.Errorf("destroyed %v, want %v", fa.blueprint, blueprint)
	}
}
