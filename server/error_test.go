package server

import (
	"net/http/httptest"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/crex"
	"github.com/cruciblehq/utils-go/httpx"
)

func TestWriteError(t *testing.T) {
	w := httptest.NewRecorder()
	writeError(w, agent.ErrorCodeImageNotFound, "no image")

	checkError(t, w, agent.ErrorCodeImageNotFound)
}

func TestFail(t *testing.T) {
	w := httptest.NewRecorder()
	fail(w, crex.Newf(agent.ErrBlueprintExists, "blueprint %q", "acme.shop.1.0.0"))

	checkError(t, w, agent.ErrorCodeBlueprintExists)
}

func TestClassifyPathNotFound(t *testing.T) {
	if got := classify(crex.Newf(agent.ErrPathNotFound, "path %q", "/app")); got != agent.ErrorCodePathNotFound {
		t.Errorf("classify = %q, want %q", got, agent.ErrorCodePathNotFound)
	}
}

func TestClassifyUnsupportedLocalResource(t *testing.T) {
	if got := classify(agent.ErrUnsupportedLocalResource); got != agent.ErrorCodeLocalResource {
		t.Errorf("classify = %q, want %q", got, agent.ErrorCodeLocalResource)
	}
}

func TestClassifyInvalidDigest(t *testing.T) {
	if got := classify(agent.ErrInvalidDigest); got != agent.ErrorCodeDigestMismatch {
		t.Errorf("classify = %q, want %q", got, agent.ErrorCodeDigestMismatch)
	}
}

func TestClassifyClosed(t *testing.T) {
	if got := classify(agent.ErrClosed); got != agent.ErrorCodeUnavailable {
		t.Errorf("classify = %q, want %q", got, agent.ErrorCodeUnavailable)
	}
}

func TestClassifyInvalidBlueprintInfo(t *testing.T) {
	if got := classify(agent.ErrInvalidBlueprintInfo); got != agent.ErrorCodeBadRequest {
		t.Errorf("classify = %q, want %q", got, agent.ErrorCodeBadRequest)
	}
}

func TestClassifyInvalidExecMessage(t *testing.T) {
	if got := classify(agent.ErrInvalidExecMessage); got != agent.ErrorCodeBadRequest {
		t.Errorf("classify = %q, want %q", got, agent.ErrorCodeBadRequest)
	}
}

func TestClassifyInvalidBlueprintID(t *testing.T) {
	if got := classify(manifest.ErrInvalidBlueprintID); got != agent.ErrorCodeBadRequest {
		t.Errorf("classify = %q, want %q", got, agent.ErrorCodeBadRequest)
	}
}

func TestClassifyInvalidBody(t *testing.T) {
	if got := classify(httpx.ErrInvalidBody); got != agent.ErrorCodeBadRequest {
		t.Errorf("classify = %q, want %q", got, agent.ErrorCodeBadRequest)
	}
}

func TestClassifyUnknown(t *testing.T) {
	if got := classify(crex.New("boom")); got != agent.ErrorCodeInternalError {
		t.Errorf("classify = %q, want %q", got, agent.ErrorCodeInternalError)
	}
}
