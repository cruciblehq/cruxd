package server

import (
	"net/http"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/crex"
)

func TestHealth(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodGet, agent.HealthPath(), "", nil)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
}

func TestHealthUnavailable(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: crex.New("containerd is not serving")}), http.MethodGet, agent.HealthPath(), "", nil)
	checkError(t, w, agent.ErrorCodeUnavailable)
}
