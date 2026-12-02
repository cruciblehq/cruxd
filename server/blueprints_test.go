package server

import (
	"net/http"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/httpx"
)

var shop = manifest.BlueprintID{Name: "acme/shop", Version: "1.0.0"}

func TestListBlueprints(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodGet, agent.BlueprintListPath(), "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	var list agent.BlueprintList
	decode(t, w, agent.MediaTypeBlueprintList, &list)
	if len(list.Blueprints) != 2 {
		t.Fatalf("len(Blueprints) = %d, want 2", len(list.Blueprints))
	}
	if list.Blueprints[1] != (manifest.BlueprintID{Name: "acme/shop", Version: "2.0.0"}) {
		t.Errorf("Blueprints[1] = %v, want acme/shop 2.0.0", list.Blueprints[1])
	}
}

func TestCreateBlueprint(t *testing.T) {
	a := &fakeAgent{}

	w := serveMessage(t, newServer(t, a), http.MethodPut, agent.BlueprintPath(shop), agent.MediaTypeBlueprintInfo, agent.BlueprintInfo{Compute: "main"})
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusCreated)
	}
	if loc := w.Header().Get(httpx.HeaderLocation); loc != agent.BlueprintPath(shop) {
		t.Errorf("Location = %q, want %q", loc, agent.BlueprintPath(shop))
	}
	if a.blueprint != shop {
		t.Errorf("blueprint = %v, want %v", a.blueprint, shop)
	}
	if a.info.Compute != "main" {
		t.Errorf("Compute = %q, want %q", a.info.Compute, "main")
	}
}

func TestCreateBlueprintExists(t *testing.T) {
	w := serveMessage(t, newServer(t, &fakeAgent{err: agent.ErrBlueprintExists}), http.MethodPut, agent.BlueprintPath(shop), agent.MediaTypeBlueprintInfo, agent.BlueprintInfo{Compute: "main"})
	checkError(t, w, agent.ErrorCodeBlueprintExists)
}

func TestCreateBlueprintInvalidID(t *testing.T) {
	a := &fakeAgent{}

	w := serveMessage(t, newServer(t, a), http.MethodPut, agent.BlueprintPath(manifest.BlueprintID{Name: "acme/shop", Version: "latest"}), agent.MediaTypeBlueprintInfo, agent.BlueprintInfo{Compute: "main"})
	checkError(t, w, agent.ErrorCodeBadRequest)
	if a.blueprint != (manifest.BlueprintID{}) {
		t.Errorf("blueprint = %v, want none", a.blueprint)
	}
}

func TestReadBlueprint(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodGet, agent.BlueprintPath(shop), "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	var b agent.Blueprint
	decode(t, w, agent.MediaTypeBlueprint, &b)
	if b.ID != shop {
		t.Errorf("ID = %v, want %v", b.ID, shop)
	}
	if !b.Started {
		t.Errorf("Started = false, want true")
	}
}

func TestReadBlueprintNotFound(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrBlueprintNotFound}), http.MethodGet, agent.BlueprintPath(shop), "", nil)
	checkError(t, w, agent.ErrorCodeBlueprintNotFound)
}

func TestStartBlueprint(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodPost, agent.BlueprintStartPath(shop), "", nil)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.called != "StartBlueprint" {
		t.Errorf("called = %q, want %q", a.called, "StartBlueprint")
	}
	if a.blueprint != shop {
		t.Errorf("blueprint = %v, want %v", a.blueprint, shop)
	}
}

func TestStartBlueprintStarted(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrBlueprintStarted}), http.MethodPost, agent.BlueprintStartPath(shop), "", nil)
	checkError(t, w, agent.ErrorCodeBlueprintStarted)
}

func TestStopBlueprint(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodPost, agent.BlueprintStopPath(shop), "", nil)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.called != "StopBlueprint" {
		t.Errorf("called = %q, want %q", a.called, "StopBlueprint")
	}
	if a.blueprint != shop {
		t.Errorf("blueprint = %v, want %v", a.blueprint, shop)
	}
}

func TestStopBlueprintNotStarted(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrBlueprintNotStarted}), http.MethodPost, agent.BlueprintStopPath(shop), "", nil)
	checkError(t, w, agent.ErrorCodeBlueprintNotStarted)
}

func TestRemoveBlueprint(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodDelete, agent.BlueprintPath(shop), "", nil)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.called != "RemoveBlueprint" {
		t.Errorf("called = %q, want %q", a.called, "RemoveBlueprint")
	}
	if a.blueprint != shop {
		t.Errorf("blueprint = %v, want %v", a.blueprint, shop)
	}
}

func TestRemoveBlueprintStarted(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrBlueprintStarted}), http.MethodDelete, agent.BlueprintPath(shop), "", nil)
	checkError(t, w, agent.ErrorCodeBlueprintStarted)
}

func TestRemoveBlueprintNotFound(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrBlueprintNotFound}), http.MethodDelete, agent.BlueprintPath(shop), "", nil)
	checkError(t, w, agent.ErrorCodeBlueprintNotFound)
}

func TestBlueprintClosed(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrClosed}), http.MethodGet, agent.BlueprintListPath(), "", nil)
	checkError(t, w, agent.ErrorCodeUnavailable)
}
