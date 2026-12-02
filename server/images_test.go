package server

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

func TestImportImage(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodPost, agent.ImageListPath(), agent.MediaTypeImageArchive.String(), []byte("archive"))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusCreated)
	}
	if loc := w.Header().Get(httpx.HeaderLocation); loc != agent.ImagePath("sha256:aaa") {
		t.Errorf("Location = %q, want %q", loc, agent.ImagePath("sha256:aaa"))
	}
	var img agent.Image
	decode(t, w, agent.MediaTypeImage, &img)
	if img.ID != "sha256:aaa" {
		t.Errorf("ID = %q, want %q", img.ID, "sha256:aaa")
	}
	if a.body != "archive" {
		t.Errorf("body = %q, want %q", a.body, "archive")
	}
}

func TestImportImageWrongMediaType(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodPost, agent.ImageListPath(), agent.MediaTypeFileTree.String(), []byte("archive"))
	checkError(t, w, agent.ErrorCodeBadRequest)
}

func TestImportImageClosed(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrClosed}), http.MethodPost, agent.ImageListPath(), agent.MediaTypeImageArchive.String(), []byte("archive"))
	checkError(t, w, agent.ErrorCodeUnavailable)
}

func TestExportImage(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodGet, agent.ImageArchivePath("sha256:aaa"), "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if ct := w.Header().Get(httpx.HeaderContentType); ct != agent.MediaTypeImageArchive.String() {
		t.Errorf("Content-Type = %q, want %q", ct, agent.MediaTypeImageArchive)
	}
	if w.Body.String() != "archive" {
		t.Errorf("body = %q, want %q", w.Body.String(), "archive")
	}
	if a.image != "sha256:aaa" {
		t.Errorf("image = %q, want %q", a.image, "sha256:aaa")
	}
}

func TestExportImageNotFound(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrImageNotFound}), http.MethodGet, agent.ImageArchivePath("sha256:aaa"), "", nil)
	checkError(t, w, agent.ErrorCodeImageNotFound)
}

func TestExportImageFiles(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodGet, fmt.Sprintf("%s?%s=/app", agent.ImageFilesPath("sha256:aaa"), agent.QueryPath), "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if ct := w.Header().Get(httpx.HeaderContentType); ct != agent.MediaTypeFileTree.String() {
		t.Errorf("Content-Type = %q, want %q", ct, agent.MediaTypeFileTree)
	}
	if w.Body.String() != "tar" {
		t.Errorf("body = %q, want %q", w.Body.String(), "tar")
	}
	if a.path != "/app" {
		t.Errorf("path = %q, want %q", a.path, "/app")
	}
}

func TestExportImageFilesPathNotFound(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrPathNotFound}), http.MethodGet, agent.ImageFilesPath("sha256:aaa"), "", nil)
	checkError(t, w, agent.ErrorCodePathNotFound)
}

func TestReadImageConfig(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodGet, agent.ImageConfigPath("sha256:aaa"), "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	var cfg agent.ImageConfig
	decode(t, w, agent.MediaTypeImageConfig, &cfg)
	if cfg.User != "image" {
		t.Errorf("User = %q, want %q", cfg.User, "image")
	}
}

func TestRemoveImage(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodDelete, agent.ImagePath("sha256:aaa"), "", nil)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.image != "sha256:aaa" {
		t.Errorf("image = %q, want %q", a.image, "sha256:aaa")
	}
}

func TestRemoveImageNotFound(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrImageNotFound}), http.MethodDelete, agent.ImagePath("sha256:aaa"), "", nil)
	checkError(t, w, agent.ErrorCodeImageNotFound)
}
