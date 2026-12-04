package server

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/httpx"
)

// Writes an [agent.Error] with code and message as the response.
//
// The status follows the code (see [agent.ErrorCode.HTTPStatus]).
func writeError(w http.ResponseWriter, code agent.ErrorCode, message string) {
	_ = httpx.Write(w, agent.MediaTypeError, agent.BodyFormat, code.HTTPStatus(), agent.Error{
		Code:    code,
		Message: message,
	})
}

// Writes err as an [agent.Error], with the code [classify] gives it.
//
// Internal errors are also logged, since they are failures of the agent and
// not of the request.
func fail(w http.ResponseWriter, err error) {
	code := classify(err)
	if code == agent.ErrorCodeInternalError {
		slog.Error("request failed", "error", err.Error())
	}
	writeError(w, code, err.Error())
}

// Returns the error code of err.
//
// The agent tags the conditions a client can act on with the sentinels of
// spec/agent. A request the server cannot read is a bad request, and any
// other error is an internal error.
func classify(err error) agent.ErrorCode {
	switch {
	case errors.Is(err, agent.ErrLeaseNotFound):
		return agent.ErrorCodeLeaseNotFound
	case errors.Is(err, agent.ErrImageNotFound):
		return agent.ErrorCodeImageNotFound
	case errors.Is(err, agent.ErrPathNotFound):
		return agent.ErrorCodePathNotFound
	case errors.Is(err, agent.ErrContainerNotFound):
		return agent.ErrorCodeContainerNotFound
	case errors.Is(err, agent.ErrContainerStarted):
		return agent.ErrorCodeContainerStarted
	case errors.Is(err, agent.ErrContainerNotStarted):
		return agent.ErrorCodeContainerNotStarted
	case errors.Is(err, agent.ErrBlueprintNotFound):
		return agent.ErrorCodeBlueprintNotFound
	case errors.Is(err, agent.ErrBlueprintExists):
		return agent.ErrorCodeBlueprintExists
	case errors.Is(err, agent.ErrBlueprintStarted):
		return agent.ErrorCodeBlueprintStarted
	case errors.Is(err, agent.ErrBlueprintNotStarted):
		return agent.ErrorCodeBlueprintNotStarted
	case errors.Is(err, agent.ErrUnsupportedLocalResource):
		return agent.ErrorCodeLocalResource
	case errors.Is(err, agent.ErrInvalidDigest):
		return agent.ErrorCodeDigestMismatch
	case errors.Is(err, agent.ErrClosed):
		return agent.ErrorCodeUnavailable
	case errors.Is(err, agent.ErrInvalidBlueprintInfo),
		errors.Is(err, agent.ErrInvalidExecMessage),
		errors.Is(err, manifest.ErrInvalidBlueprintID),
		errors.Is(err, httpx.ErrUnexpectedContentType),
		errors.Is(err, httpx.ErrInvalidBody):
		return agent.ErrorCodeBadRequest
	}
	return agent.ErrorCodeInternalError
}
