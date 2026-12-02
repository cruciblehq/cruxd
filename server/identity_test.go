package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/cruciblehq/spec/trust"
	"github.com/cruciblehq/utils-go/codec"
	"github.com/cruciblehq/utils-go/file"
)

type testCA struct {
	root      *x509.Certificate
	rootKey   ed25519.PrivateKey
	issuer    *x509.Certificate
	issuerKey ed25519.PrivateKey
}

func sign(t *testing.T, tmpl, parent *x509.Certificate, pub ed25519.PublicKey, key ed25519.PrivateKey) *x509.Certificate {
	t.Helper()
	cert, err := trust.Sign(tmpl, parent, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func newTestCA(t *testing.T) testCA {
	t.Helper()
	rootPub, rootKey, _ := ed25519.GenerateKey(rand.Reader)
	root := sign(t, trust.AuthorityTemplate("root", trust.ValidFor(trust.RootLifetime), false), nil, rootPub, rootKey)
	issuerPub, issuerKey, _ := ed25519.GenerateKey(rand.Reader)
	issuer := sign(t, trust.AuthorityTemplate("issuer", trust.ValidFor(trust.IssuerLifetime), true), root, issuerPub, rootKey)
	return testCA{root: root, rootKey: rootKey, issuer: issuer, issuerKey: issuerKey}
}

func (ca testCA) revocations(t *testing.T, number int64) []byte {
	t.Helper()
	crl, err := trust.SignRevocationList(number, trust.ValidFor(trust.IssuerLifetime), nil, ca.root, ca.rootKey)
	if err != nil {
		t.Fatal(err)
	}
	return crl.Raw
}

func (ca testCA) clientCert(t *testing.T) tls.Certificate {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	leaf := sign(t, trust.LeafTemplate("client", trust.ValidFor(trust.ClientLifetime), x509.ExtKeyUsageClientAuth), ca.issuer, pub, ca.issuerKey)
	return tls.Certificate{Certificate: [][]byte{leaf.Raw, ca.issuer.Raw}, PrivateKey: key}
}

func (ca testCA) signInstance(t *testing.T, csr *x509.CertificateRequest, id trust.InstanceID) []byte {
	t.Helper()
	tmpl := trust.LeafTemplate(id.Name(), trust.ValidFor(trust.RootLifetime), x509.ExtKeyUsageServerAuth, id.Name())
	return sign(t, tmpl, ca.root, csr.PublicKey.(ed25519.PublicKey), ca.rootKey).Raw
}

// Signs the certificate request of id directly, without the enrollment
// exchange.
func (ca testCA) signRequest(t *testing.T, id *Identity, instance trust.InstanceID) []byte {
	t.Helper()
	der, err := id.request()
	if err != nil {
		t.Fatal(err)
	}
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		t.Fatal(err)
	}
	return ca.signInstance(t, csr, instance)
}

func writeEnrollment(t *testing.T, ca testCA, token []byte) (string, string, trust.InstanceID) {
	t.Helper()
	dir := t.TempDir()
	id := trust.NewInstanceID()
	data, err := codec.Encode(trust.Enrollment{
		Instance:    id,
		Root:        ca.root.Raw,
		Revocations: ca.revocations(t, 1),
		Token:       token,
	}, codec.JSON)
	if err != nil {
		t.Fatal(err)
	}
	enrollment := filepath.Join(dir, "enrollment.json")
	if err := os.WriteFile(enrollment, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "state"), enrollment, id
}

func unenrolledIdentity(t *testing.T) (*Identity, testCA, trust.InstanceID) {
	t.Helper()
	ca := newTestCA(t)
	state, enrollment, instance := writeEnrollment(t, ca, trust.NewToken())
	id, err := LoadIdentity(state, enrollment)
	if err != nil {
		t.Fatal(err)
	}
	return id, ca, instance
}

func enrolledIdentity(t *testing.T) (*Identity, testCA) {
	t.Helper()
	id, ca, instance := unenrolledIdentity(t)
	if err := id.install(ca.signRequest(t, id, instance)); err != nil {
		t.Fatal(err)
	}
	return id, ca
}

func enrollSession(t *testing.T, ca testCA, id *Identity) (tls.ConnectionState, tls.ConnectionState) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var server tls.ConnectionState
	var serverErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			serverErr = err
			return
		}
		defer conn.Close()
		s := tls.Server(conn, id.tlsConfig())
		serverErr = s.Handshake()
		server = s.ConnectionState()
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c := tls.Client(conn, trust.EnrollConfig(ca.clientCert(t)))
	if err := c.Handshake(); err != nil {
		t.Fatal(err)
	}
	<-done
	if serverErr != nil {
		t.Fatal(serverErr)
	}
	return c.ConnectionState(), server
}

func enrollIdentity(t *testing.T, ca testCA, id *Identity, instance trust.InstanceID, token []byte) []byte {
	t.Helper()
	client, server := enrollSession(t, ca, id)
	proof, err := id.proof(server)
	if err != nil {
		t.Fatalf("proof() = %v", err)
	}
	request, err := id.request()
	if err != nil {
		t.Fatalf("request() = %v", err)
	}
	csr, err := trust.VerifyEnrollment(client, request, proof, token)
	if err != nil {
		t.Fatalf("VerifyEnrollment() = %v", err)
	}
	return ca.signInstance(t, csr, instance)
}

func TestLoadIdentityNoEnrollment(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadIdentity(filepath.Join(dir, "state"), filepath.Join(dir, "missing.json")); !errors.Is(err, ErrNoEnrollment) {
		t.Errorf("LoadIdentity() = %v, want %v", err, ErrNoEnrollment)
	}
}

func TestLoadIdentityNoEnrollmentPath(t *testing.T) {
	if _, err := LoadIdentity(filepath.Join(t.TempDir(), "state"), ""); !errors.Is(err, ErrNoEnrollment) {
		t.Errorf("LoadIdentity() = %v, want %v", err, ErrNoEnrollment)
	}
}

func TestLoadIdentityInvalidEnrollment(t *testing.T) {
	dir := t.TempDir()
	enrollment := filepath.Join(dir, "enrollment.json")
	if err := os.WriteFile(enrollment, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(filepath.Join(dir, "state"), enrollment); !errors.Is(err, trust.ErrInvalidEnrollment) {
		t.Errorf("LoadIdentity() = %v, want %v", err, trust.ErrInvalidEnrollment)
	}
}

func TestLoadIdentityPreparesEnrollment(t *testing.T) {
	ca := newTestCA(t)
	state, enrollment, instance := writeEnrollment(t, ca, trust.NewToken())

	id, err := LoadIdentity(state, enrollment)
	if err != nil {
		t.Fatalf("LoadIdentity() = %v, want nil", err)
	}
	if id.Enrolled() {
		t.Error("Enrolled() = true, want false")
	}
	if !id.root.Equal(ca.root) {
		t.Error("root does not match the enrollment root")
	}
	if id.revocations().Number.Int64() != 1 {
		t.Errorf("revocations().Number = %s, want 1", id.revocations().Number)
	}
	leaf, err := x509.ParseCertificate(id.certificate().Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature); err != nil {
		t.Errorf("certificate is not signed by itself: %v", err)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != instance.Name() {
		t.Errorf("DNSNames = %v, want [%s]", leaf.DNSNames, instance.Name())
	}
}

func TestEnrollment(t *testing.T) {
	ca := newTestCA(t)
	token := trust.NewToken()
	state, enrollment, instance := writeEnrollment(t, ca, token)
	id, err := LoadIdentity(state, enrollment)
	if err != nil {
		t.Fatal(err)
	}

	cert := enrollIdentity(t, ca, id, instance, token)
	if err := id.install(cert); err != nil {
		t.Fatalf("install() = %v, want nil", err)
	}

	if !id.Enrolled() {
		t.Error("Enrolled() = false, want true")
	}
	if _, err := os.Stat(enrollment); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("enrollment data still exists, stat = %v", err)
	}
	info, err := os.Stat(filepath.Join(state, "instance.key"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != file.OwnerFileMode {
		t.Errorf("key mode = %v, want %v", info.Mode().Perm(), file.OwnerFileMode)
	}
	if _, err := id.proof(tls.ConnectionState{}); !errors.Is(err, ErrAlreadyEnrolled) {
		t.Errorf("proof() = %v, want %v", err, ErrAlreadyEnrolled)
	}

	reloaded, err := LoadIdentity(state, enrollment)
	if err != nil {
		t.Fatalf("LoadIdentity() after enrollment = %v, want nil", err)
	}
	if !reloaded.Enrolled() {
		t.Error("reloaded Enrolled() = false, want true")
	}
	if string(reloaded.certificate().Certificate[0]) != string(cert) {
		t.Error("reloaded certificate does not match the installed certificate")
	}
}

func TestInstallTwice(t *testing.T) {
	id, ca, instance := unenrolledIdentity(t)
	cert := ca.signRequest(t, id, instance)
	if err := id.install(cert); err != nil {
		t.Fatal(err)
	}

	if err := id.install(cert); !errors.Is(err, ErrAlreadyEnrolled) {
		t.Errorf("install() = %v, want %v", err, ErrAlreadyEnrolled)
	}
}

func TestInstallOtherKey(t *testing.T) {
	id, ca, instance := unenrolledIdentity(t)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, other)
	if err != nil {
		t.Fatal(err)
	}
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		t.Fatal(err)
	}

	if err := id.install(ca.signInstance(t, csr, instance)); !errors.Is(err, ErrInvalidCertificate) {
		t.Errorf("install() = %v, want %v", err, ErrInvalidCertificate)
	}
}

func TestInstallOtherRoot(t *testing.T) {
	id, _, instance := unenrolledIdentity(t)

	if err := id.install(newTestCA(t).signRequest(t, id, instance)); !errors.Is(err, ErrInvalidCertificate) {
		t.Errorf("install() = %v, want %v", err, ErrInvalidCertificate)
	}
}

func TestUpdateRevocations(t *testing.T) {
	ca := newTestCA(t)
	state, enrollment, instance := writeEnrollment(t, ca, trust.NewToken())
	id, err := LoadIdentity(state, enrollment)
	if err != nil {
		t.Fatal(err)
	}
	if err := id.install(ca.signRequest(t, id, instance)); err != nil {
		t.Fatal(err)
	}

	if err := id.updateRevocations(ca.revocations(t, 3)); err != nil {
		t.Fatalf("updateRevocations(3) = %v, want nil", err)
	}
	if id.revocations().Number.Int64() != 3 {
		t.Errorf("Number = %s, want 3", id.revocations().Number)
	}
	if err := id.updateRevocations(ca.revocations(t, 2)); err != nil {
		t.Fatalf("updateRevocations(2) = %v, want nil", err)
	}
	if id.revocations().Number.Int64() != 3 {
		t.Errorf("Number after older list = %s, want 3", id.revocations().Number)
	}

	reloaded, err := LoadIdentity(state, enrollment)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.revocations().Number.Int64() != 3 {
		t.Errorf("reloaded Number = %s, want 3", reloaded.revocations().Number)
	}
}

func TestUpdateRevocationsOtherRoot(t *testing.T) {
	id, _, _ := unenrolledIdentity(t)

	if err := id.updateRevocations(newTestCA(t).revocations(t, 5)); !errors.Is(err, trust.ErrInvalidRevocations) {
		t.Errorf("updateRevocations() = %v, want %v", err, trust.ErrInvalidRevocations)
	}
}
