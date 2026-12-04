package server

import (
	"net/http"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

// Creates a lease.
//
// Answers 201 with the lease and its path in the Location header.
func (s *Server) createLease(w http.ResponseWriter, r *http.Request) {
	id, err := s.agent.CreateLease(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set(httpx.HeaderLocation, agent.LeasePath(id))
	_ = httpx.Write(w, agent.MediaTypeLease, agent.BodyFormat, http.StatusCreated, agent.Lease{ID: id})
}

// Removes the lease with its containers and images.
func (s *Server) removeLease(w http.ResponseWriter, r *http.Request) {
	if err := s.agent.RemoveLease(r.Context(), leaseID(r)); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Returns the identity of the lease the request path names.
func leaseID(r *http.Request) agent.LeaseID {
	return agent.LeaseID(r.PathValue(agent.ParamLease))
}
