package server

import (
	"net/http"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

func TestImportPackage(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodPost, agent.PackageListPath(), agent.MediaTypePackageArchive.String(), []byte("package"))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusCreated)
	}
	if loc := w.Header().Get(httpx.HeaderLocation); loc != agent.PackagePath(fakePackageDigest) {
		t.Errorf("Location = %q, want %q", loc, agent.PackagePath(fakePackageDigest))
	}
	if a.body != "package" {
		t.Errorf("body = %q, want %q", a.body, "package")
	}
}

func TestImportPackageUnsupportedLocalResource(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrUnsupportedLocalResource}), http.MethodPost, agent.PackageListPath(), agent.MediaTypePackageArchive.String(), []byte("package"))
	checkError(t, w, agent.ErrorCodeLocalResource)
}

func TestImportPackageWrongMediaType(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodPost, agent.PackageListPath(), agent.MediaTypeImageArchive.String(), []byte("package"))
	checkError(t, w, agent.ErrorCodeBadRequest)
}
