package server

import (
	"net/http"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

// Returns the agent's certificate request and token proof.
//
// The proof is bound to the TLS session the request arrived on, so the
// client can tell it came from the agent holding the key it sees in TLS.
func (s *Server) enroll(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		writeError(w, agent.ErrorCodeBadRequest, "enrollment requires TLS")
		return
	}
	proof, err := s.identity.proof(*r.TLS)
	if err != nil {
		writeError(w, agent.ErrorCodeInternalError, err.Error())
		return
	}
	request, err := s.identity.request()
	if err != nil {
		writeError(w, agent.ErrorCodeInternalError, err.Error())
		return
	}
	_ = httpx.Write(w, agent.MediaTypeEnrollResponse, agent.BodyFormat, http.StatusOK, agent.EnrollResponse{
		Request: request,
		Proof:   proof,
	})
}
