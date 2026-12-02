package server

import (
	"net/http"
	"testing"

	"github.com/cruciblehq/spec/agent"
)

func TestCertify(t *testing.T) {
	id, ca, instance := unenrolledIdentity(t)
	s := New(&fakeAgent{}, id, Build{})

	w := serveMessage(t, s, http.MethodPost, agent.CertifyPath(), agent.MediaTypeCertifyRequest, agent.CertifyRequest{Certificate: ca.signRequest(t, id, instance)})
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if !id.Enrolled() {
		t.Error("Enrolled() = false, want true")
	}
}

func TestCertifyRejected(t *testing.T) {
	id, _, _ := unenrolledIdentity(t)
	s := New(&fakeAgent{}, id, Build{})

	w := serveMessage(t, s, http.MethodPost, agent.CertifyPath(), agent.MediaTypeCertifyRequest, agent.CertifyRequest{Certificate: []byte("cert")})
	checkError(t, w, agent.ErrorCodeBadRequest)
}

func TestCertifyBadRequest(t *testing.T) {
	id, _, _ := unenrolledIdentity(t)
	s := New(&fakeAgent{}, id, Build{})

	w := serve(s, http.MethodPost, agent.CertifyPath(), agent.MediaTypeCertifyRequest.With(agent.BodyFormat), []byte("{bad"))
	checkError(t, w, agent.ErrorCodeBadRequest)
}
