package server

import (
	"net/http"

	"github.com/cruciblehq/spec/agent"
)

// Answers 204 when the agent can serve requests.
//
// Answers with [agent.ErrorCodeUnavailable] and the failure otherwise.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.agent.Health(r.Context()); err != nil {
		writeError(w, agent.ErrorCodeUnavailable, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
