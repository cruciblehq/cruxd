package server

import (
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/trust"
	"github.com/cruciblehq/utils-go/codec"
)

func TestEnroll(t *testing.T) {
	id, _, instance := unenrolledIdentity(t)
	srv := httptest.NewTLSServer(New(&fakeAgent{}, id, Build{}))
	defer srv.Close()

	resp, err := srv.Client().Post(srv.URL+agent.EnrollPath(), "", nil)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var er agent.EnrollResponse
	if err := codec.Decode(data, &er, agent.BodyFormat); err != nil {
		t.Fatalf("decode: %v", err)
	}
	csr, err := x509.ParseCertificateRequest(er.Request)
	if err != nil {
		t.Fatalf("parse request: %v", err)
	}
	if len(csr.DNSNames) != 1 || csr.DNSNames[0] != instance.Name() {
		t.Errorf("DNSNames = %v, want [%s]", csr.DNSNames, instance.Name())
	}
	if er.Proof.Type != trust.ProofToken {
		t.Errorf("Proof.Type = %q, want %q", er.Proof.Type, trust.ProofToken)
	}
}

func TestEnrollWithoutTLS(t *testing.T) {
	id, _, _ := unenrolledIdentity(t)
	s := New(&fakeAgent{}, id, Build{})

	w := serve(s, http.MethodPost, agent.EnrollPath(), "", nil)
	checkError(t, w, agent.ErrorCodeBadRequest)
}
