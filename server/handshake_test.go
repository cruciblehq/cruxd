package server

import (
	"net/http"
	"testing"

	"github.com/cruciblehq/spec/agent"
)

func TestHandshake(t *testing.T) {
	id, _ := enrolledIdentity(t)
	s := New(&fakeAgent{}, id, Build{Version: "1.2.3", Commit: "abc123"})

	w := serveMessage(t, s, http.MethodPost, agent.HandshakePath(), agent.MediaTypeHandshakeRequest, agent.HandshakeRequest{Version: agent.Version})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	var resp agent.HandshakeResponse
	decode(t, w, agent.MediaTypeHandshakeResponse, &resp)
	if resp.Version != agent.Version {
		t.Errorf("Version = %q, want %q", resp.Version, agent.Version)
	}
	if resp.Build != "1.2.3" {
		t.Errorf("Build = %q, want %q", resp.Build, "1.2.3")
	}
	if resp.Commit != "abc123" {
		t.Errorf("Commit = %q, want %q", resp.Commit, "abc123")
	}
}

func TestHandshakeBadRequest(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodPost, agent.HandshakePath(), agent.MediaTypeHandshakeRequest.With(agent.BodyFormat), []byte("{bad"))
	checkError(t, w, agent.ErrorCodeBadRequest)
}

func TestHandshakeRevocations(t *testing.T) {
	id, ca := enrolledIdentity(t)
	s := New(&fakeAgent{}, id, Build{})

	w := serveMessage(t, s, http.MethodPost, agent.HandshakePath(), agent.MediaTypeHandshakeRequest, agent.HandshakeRequest{Version: agent.Version, Revocations: ca.revocations(t, 2)})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if n := id.revocations().Number.Int64(); n != 2 {
		t.Errorf("revocations().Number = %d, want 2", n)
	}
}

func TestHandshakeBadRevocations(t *testing.T) {
	id, _ := enrolledIdentity(t)
	s := New(&fakeAgent{}, id, Build{})

	w := serveMessage(t, s, http.MethodPost, agent.HandshakePath(), agent.MediaTypeHandshakeRequest, agent.HandshakeRequest{Version: agent.Version, Revocations: []byte("crl")})
	checkError(t, w, agent.ErrorCodeBadRequest)
}
