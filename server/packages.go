package server

import (
	"net/http"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

// Imports the package archive in the request body.
//
// Answers 201 with the path of the archive in the Location header, built from
// the digest the agent keeps it under.
func (s *Server) importPackage(w http.ResponseWriter, r *http.Request) {
	if err := httpx.CheckContentType(r.Header.Get(httpx.HeaderContentType), agent.MediaTypePackageArchive.String()); err != nil {
		fail(w, err)
		return
	}
	digest, err := s.agent.ImportPackage(r.Context(), r.Body)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set(httpx.HeaderLocation, agent.PackagePath(digest))
	w.WriteHeader(http.StatusCreated)
}
