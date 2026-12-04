package server

import (
	"net/http"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

func TestCreateLease(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodPost, agent.LeaseListPath(), "", nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusCreated)
	}
	if loc := w.Header().Get(httpx.HeaderLocation); loc != agent.LeasePath("l1") {
		t.Errorf("Location = %q, want %q", loc, agent.LeasePath("l1"))
	}
	var l agent.Lease
	decode(t, w, agent.MediaTypeLease, &l)
	if l.ID != "l1" {
		t.Errorf("ID = %q, want %q", l.ID, "l1")
	}
}

func TestRemoveLease(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodDelete, agent.LeasePath("l1"), "", nil)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.lease != "l1" {
		t.Errorf("lease = %q, want %q", a.lease, "l1")
	}
}

func TestRemoveLeaseNotFound(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrLeaseNotFound}), http.MethodDelete, agent.LeasePath("l1"), "", nil)
	checkError(t, w, agent.ErrorCodeLeaseNotFound)
}
