package server

import (
	"net/http"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

// Executes a command in the container and streams its output.
//
// Output chunks are [agent.ExecOutput] messages tagged with their channel. The
// stream ends with [agent.ExecExit] and the exit code of the command, or with
// [agent.ExecError] when the command could not be executed. Messages are
// framed by [agent.ExecWriter] and flushed as they are produced.
func (s *Server) execContainer(w http.ResponseWriter, r *http.Request) {
	var req agent.ExecRequest
	if err := httpx.DecodeRequest(r, agent.MediaTypeExecRequest, agent.BodyFormat, &req); err != nil {
		fail(w, err)
		return
	}

	w.Header().Set(httpx.HeaderContentType, agent.MediaTypeExecResponse.String())
	w.WriteHeader(http.StatusOK)

	stream := agent.NewExecWriter(w)
	code, err := s.agent.ExecContainer(r.Context(), containerID(r), stream.Channel(agent.ChannelStdout), stream.Channel(agent.ChannelStderr), req.Command, req.Options)
	_ = stream.Send(terminal(code, err))
}

// Returns the terminal exec message for the outcome of a command.
//
// A command that was executed gives its exit code. A command that could not
// be executed gives an error, with the code [classify] gives it.
func terminal(code int, err error) agent.ExecResponse {
	if err == nil {
		return agent.ExecResponse{Type: agent.ExecExit, Code: code}
	}
	return agent.ExecResponse{
		Type:  agent.ExecError,
		Error: &agent.Error{Code: classify(err), Message: err.Error()},
	}
}
