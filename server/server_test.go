package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/codec"
	"github.com/cruciblehq/utils-go/httpx"
	"github.com/cruciblehq/utils-go/mediatype"
)

const fakePackageDigest = "sha256:abc"

type fakeAgent struct {
	err       error
	lease     agent.LeaseID
	image     agent.ImageID
	container agent.ContainerID
	blueprint manifest.BlueprintID
	path      string
	body      string
	command   string
	opts      agent.ExecOptions
	createdBy string
	config    agent.ImageConfig
	info      agent.BlueprintInfo
	called    string
}

func (f *fakeAgent) CreateLease(context.Context) (agent.LeaseID, error) {
	if f.err != nil {
		return "", f.err
	}
	return "l1", nil
}

func (f *fakeAgent) RemoveLease(_ context.Context, id agent.LeaseID) error {
	f.lease = id
	return f.err
}

func (f *fakeAgent) ImportImage(_ context.Context, lease agent.LeaseID, r io.Reader) (agent.ImageID, error) {
	f.lease = lease
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	f.body = string(data)
	if f.err != nil {
		return "", f.err
	}
	return "sha256:aaa", nil
}

func (f *fakeAgent) ExportImage(_ context.Context, image agent.ImageID, w io.Writer) error {
	f.image = image
	if f.err != nil {
		return f.err
	}
	_, err := w.Write([]byte("archive"))
	return err
}

func (f *fakeAgent) ExportImageFiles(_ context.Context, image agent.ImageID, path string) (io.ReadCloser, error) {
	f.image = image
	f.path = path
	if f.err != nil {
		return nil, f.err
	}
	return io.NopCloser(bytes.NewReader([]byte("tar"))), nil
}

func (f *fakeAgent) ReadImageConfig(_ context.Context, image agent.ImageID) (agent.ImageConfig, error) {
	f.image = image
	if f.err != nil {
		return agent.ImageConfig{}, f.err
	}
	return agent.ImageConfig{User: "image"}, nil
}

func (f *fakeAgent) CreateContainer(_ context.Context, lease agent.LeaseID, image agent.ImageID, opts agent.ExecOptions) (agent.ContainerID, error) {
	f.lease = lease
	f.image = image
	f.opts = opts
	if f.err != nil {
		return "", f.err
	}
	return "c1", nil
}

func (f *fakeAgent) StartContainer(_ context.Context, id agent.ContainerID) error {
	f.called = "StartContainer"
	f.container = id
	return f.err
}

func (f *fakeAgent) StopContainer(_ context.Context, id agent.ContainerID) error {
	f.called = "StopContainer"
	f.container = id
	return f.err
}

func (f *fakeAgent) ExecContainer(_ context.Context, id agent.ContainerID, stdout, stderr io.Writer, command string, opts agent.ExecOptions) (int, error) {
	f.container = id
	f.command = command
	f.opts = opts
	if f.err != nil {
		return 0, f.err
	}
	if _, err := stdout.Write([]byte("out")); err != nil {
		return 0, err
	}
	if _, err := stderr.Write([]byte("err")); err != nil {
		return 0, err
	}
	return 3, nil
}

func (f *fakeAgent) ImportContainerFiles(_ context.Context, id agent.ContainerID, r io.Reader) error {
	f.container = id
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.body = string(data)
	return f.err
}

func (f *fakeAgent) ReadContainerImageConfig(_ context.Context, id agent.ContainerID) (agent.ImageConfig, error) {
	f.container = id
	if f.err != nil {
		return agent.ImageConfig{}, f.err
	}
	return agent.ImageConfig{User: "container"}, nil
}

func (f *fakeAgent) UpdateContainerImageConfig(_ context.Context, id agent.ContainerID, cfg agent.ImageConfig) error {
	f.container = id
	f.config = cfg
	return f.err
}

func (f *fakeAgent) CommitContainer(_ context.Context, id agent.ContainerID, createdBy string) (agent.ImageID, error) {
	f.container = id
	f.createdBy = createdBy
	if f.err != nil {
		return "", f.err
	}
	return "sha256:bbb", nil
}

func (f *fakeAgent) RemoveContainer(_ context.Context, id agent.ContainerID) error {
	f.called = "RemoveContainer"
	f.container = id
	return f.err
}

func (f *fakeAgent) CreateBlueprint(_ context.Context, id manifest.BlueprintID, info agent.BlueprintInfo) error {
	f.blueprint = id
	f.info = info
	return f.err
}

func (f *fakeAgent) StartBlueprint(_ context.Context, id manifest.BlueprintID) error {
	f.called = "StartBlueprint"
	f.blueprint = id
	return f.err
}

func (f *fakeAgent) StopBlueprint(_ context.Context, id manifest.BlueprintID) error {
	f.called = "StopBlueprint"
	f.blueprint = id
	return f.err
}

func (f *fakeAgent) ReadBlueprint(_ context.Context, id manifest.BlueprintID) (agent.Blueprint, error) {
	f.blueprint = id
	if f.err != nil {
		return agent.Blueprint{}, f.err
	}
	return agent.Blueprint{ID: id, Started: true}, nil
}

func (f *fakeAgent) ListBlueprints(context.Context) ([]manifest.BlueprintID, error) {
	if f.err != nil {
		return nil, f.err
	}
	return []manifest.BlueprintID{{Name: "acme/shop", Version: "1.0.0"}, {Name: "acme/shop", Version: "2.0.0"}}, nil
}

func (f *fakeAgent) RemoveBlueprint(_ context.Context, id manifest.BlueprintID) error {
	f.called = "RemoveBlueprint"
	f.blueprint = id
	return f.err
}

func (f *fakeAgent) ImportPackage(_ context.Context, r io.Reader) (string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	f.body = string(data)
	if f.err != nil {
		return "", f.err
	}
	return fakePackageDigest, nil
}

func (f *fakeAgent) Health(context.Context) error {
	return f.err
}

func (f *fakeAgent) Close() error {
	return nil
}

func newServer(t *testing.T, a *fakeAgent) *Server {
	t.Helper()
	id, _ := enrolledIdentity(t)
	return New(a, id, Build{})
}

func serve(h http.Handler, method, path, contentType string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		r.Header.Set(httpx.HeaderContentType, contentType)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func serveMessage(t *testing.T, h http.Handler, method, path string, mt mediatype.MediaType, v any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := codec.Encode(v, agent.BodyFormat)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return serve(h, method, path, mt.With(agent.BodyFormat), body)
}

func decode(t *testing.T, w *httptest.ResponseRecorder, mt mediatype.MediaType, v any) {
	t.Helper()
	if ct, want := w.Header().Get(httpx.HeaderContentType), mt.With(agent.BodyFormat); ct != want {
		t.Fatalf("Content-Type = %q, want %q", ct, want)
	}
	if err := codec.Decode(w.Body.Bytes(), v, agent.BodyFormat); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func checkError(t *testing.T, w *httptest.ResponseRecorder, code agent.ErrorCode) {
	t.Helper()
	if w.Code != code.HTTPStatus() {
		t.Errorf("status = %d, want %d", w.Code, code.HTTPStatus())
	}
	var e agent.Error
	decode(t, w, agent.MediaTypeError, &e)
	if e.Code != code {
		t.Errorf("code = %q, want %q", e.Code, code)
	}
}

func TestServeHTTPNotEnrolled(t *testing.T) {
	id, _, _ := unenrolledIdentity(t)
	s := New(&fakeAgent{}, id, Build{})

	w := serve(s, http.MethodGet, agent.HealthPath(), "", nil)
	checkError(t, w, agent.ErrorCodeAgentNotEnrolled)
}

func TestServeHTTPEnrolled(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodPost, agent.EnrollPath(), "", nil)
	checkError(t, w, agent.ErrorCodeAgentEnrolled)
}

func TestServeHTTPUnknownPath(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodGet, "/does-not-exist", "", nil)
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestServeHTTPWrongMethod(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodGet, agent.LeaseContainerListPath("l1"), "", nil)
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}
