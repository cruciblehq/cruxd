package server

import (
	"net/http"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

func TestCreateContainer(t *testing.T) {
	a := &fakeAgent{}

	w := serveMessage(t, newServer(t, a), http.MethodPost, agent.LeaseContainerListPath("l1"), agent.MediaTypeContainerInfo, agent.ContainerInfo{Image: "sha256:aaa", Options: agent.ExecOptions{Workdir: "/app"}})
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusCreated)
	}
	if loc := w.Header().Get(httpx.HeaderLocation); loc != agent.ContainerPath("c1") {
		t.Errorf("Location = %q, want %q", loc, agent.ContainerPath("c1"))
	}
	var c agent.Container
	decode(t, w, agent.MediaTypeContainer, &c)
	if c.ID != "c1" {
		t.Errorf("ID = %q, want %q", c.ID, "c1")
	}
	if a.lease != "l1" {
		t.Errorf("lease = %q, want %q", a.lease, "l1")
	}
	if a.image != "sha256:aaa" {
		t.Errorf("image = %q, want %q", a.image, "sha256:aaa")
	}
	if a.opts.Workdir != "/app" {
		t.Errorf("Workdir = %q, want %q", a.opts.Workdir, "/app")
	}
}

func TestCreateContainerImageNotFound(t *testing.T) {
	w := serveMessage(t, newServer(t, &fakeAgent{err: agent.ErrImageNotFound}), http.MethodPost, agent.LeaseContainerListPath("l1"), agent.MediaTypeContainerInfo, agent.ContainerInfo{Image: "sha256:aaa"})
	checkError(t, w, agent.ErrorCodeImageNotFound)
}

func TestCreateContainerBadRequest(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodPost, agent.LeaseContainerListPath("l1"), agent.MediaTypeContainerInfo.With(agent.BodyFormat), []byte("{bad"))
	checkError(t, w, agent.ErrorCodeBadRequest)
}

func TestStartContainer(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodPost, agent.ContainerStartPath("c1"), "", nil)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.called != "StartContainer" {
		t.Errorf("called = %q, want %q", a.called, "StartContainer")
	}
	if a.container != "c1" {
		t.Errorf("container = %q, want %q", a.container, "c1")
	}
}

func TestStartContainerStarted(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrContainerStarted}), http.MethodPost, agent.ContainerStartPath("c1"), "", nil)
	checkError(t, w, agent.ErrorCodeContainerStarted)
}

func TestStartContainerNotFound(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrContainerNotFound}), http.MethodPost, agent.ContainerStartPath("c1"), "", nil)
	checkError(t, w, agent.ErrorCodeContainerNotFound)
}

func TestStopContainer(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodPost, agent.ContainerStopPath("c1"), "", nil)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.called != "StopContainer" {
		t.Errorf("called = %q, want %q", a.called, "StopContainer")
	}
	if a.container != "c1" {
		t.Errorf("container = %q, want %q", a.container, "c1")
	}
}

func TestStopContainerNotStarted(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrContainerNotStarted}), http.MethodPost, agent.ContainerStopPath("c1"), "", nil)
	checkError(t, w, agent.ErrorCodeContainerNotStarted)
}

func TestImportContainerFiles(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodPost, agent.ContainerFilesPath("c1"), agent.MediaTypeFileTree.String(), []byte("tar"))
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.container != "c1" {
		t.Errorf("container = %q, want %q", a.container, "c1")
	}
	if a.body != "tar" {
		t.Errorf("body = %q, want %q", a.body, "tar")
	}
}

func TestImportContainerFilesWrongMediaType(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodPost, agent.ContainerFilesPath("c1"), agent.MediaTypeImageArchive.String(), []byte("tar"))
	checkError(t, w, agent.ErrorCodeBadRequest)
}

func TestReadContainerImageConfig(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodGet, agent.ContainerImageConfigPath("c1"), "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	var cfg agent.ImageConfig
	decode(t, w, agent.MediaTypeImageConfig, &cfg)
	if cfg.User != "container" {
		t.Errorf("User = %q, want %q", cfg.User, "container")
	}
}

func TestUpdateContainerImageConfig(t *testing.T) {
	a := &fakeAgent{}

	w := serveMessage(t, newServer(t, a), http.MethodPatch, agent.ContainerImageConfigPath("c1"), agent.MediaTypeImageConfig, agent.ImageConfig{User: "app"})
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.config.User != "app" {
		t.Errorf("User = %q, want %q", a.config.User, "app")
	}
}

func TestCommitContainer(t *testing.T) {
	a := &fakeAgent{}

	w := serveMessage(t, newServer(t, a), http.MethodPost, agent.ContainerCommitPath("c1"), agent.MediaTypeCommitRequest, agent.CommitRequest{CreatedBy: "crux"})
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusCreated)
	}
	if loc := w.Header().Get(httpx.HeaderLocation); loc != agent.ImagePath("sha256:bbb") {
		t.Errorf("Location = %q, want %q", loc, agent.ImagePath("sha256:bbb"))
	}
	var img agent.Image
	decode(t, w, agent.MediaTypeImage, &img)
	if img.ID != "sha256:bbb" {
		t.Errorf("ID = %q, want %q", img.ID, "sha256:bbb")
	}
	if a.createdBy != "crux" {
		t.Errorf("createdBy = %q, want %q", a.createdBy, "crux")
	}
}

func TestRemoveContainer(t *testing.T) {
	a := &fakeAgent{}

	w := serve(newServer(t, a), http.MethodDelete, agent.ContainerPath("c1"), "", nil)
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if a.called != "RemoveContainer" {
		t.Errorf("called = %q, want %q", a.called, "RemoveContainer")
	}
	if a.container != "c1" {
		t.Errorf("container = %q, want %q", a.container, "c1")
	}
}

func TestRemoveContainerStarted(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrContainerStarted}), http.MethodDelete, agent.ContainerPath("c1"), "", nil)
	checkError(t, w, agent.ErrorCodeContainerStarted)
}

func TestRemoveContainerNotFound(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{err: agent.ErrContainerNotFound}), http.MethodDelete, agent.ContainerPath("c1"), "", nil)
	checkError(t, w, agent.ErrorCodeContainerNotFound)
}
