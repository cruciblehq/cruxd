package server

import (
	"crypto/tls"
	"fmt"
	"net/http"

	"github.com/cruciblehq/spec/agent"
)

// HTTP handler serving the agent protocol.
//
// Until the agent is enrolled, only enrollment and certification are served.
// After that, every other route goes to the agent, and build is reported
// during the handshake.
type Server struct {
	mux      *http.ServeMux // Routes requests to their handlers.
	agent    agent.Agent    // Agent that handles images, containers, blueprints, and packages.
	identity *Identity      // Agent identity enrolled through the server.
	build    Build          // Build identity reported during the handshake.
}

// Creates a server for the agent protocol backed by a.
//
// a backs the routes of leases, images, containers, blueprints, and packages,
// and identity backs enrollment, certification, and the handshake. Both must
// be non-nil. build is reported during the handshake.
func New(a agent.Agent, identity *Identity, build Build) *Server {
	s := &Server{
		mux:      http.NewServeMux(),
		agent:    a,
		identity: identity,
		build:    build,
	}

	s.handle(http.MethodGet, agent.PatternHealth, s.health)
	s.handle(http.MethodPost, agent.PatternHandshake, s.handshake)
	s.handle(http.MethodPost, agent.PatternEnroll, s.enroll)
	s.handle(http.MethodPost, agent.PatternCertify, s.certify)

	s.handle(http.MethodPost, agent.PatternLeaseList, s.createLease)
	s.handle(http.MethodDelete, agent.PatternLease, s.removeLease)
	s.handle(http.MethodPost, agent.PatternLeaseImageList, s.importImage)
	s.handle(http.MethodPost, agent.PatternLeaseContainerList, s.createContainer)

	s.handle(http.MethodGet, agent.PatternImageArchive, s.exportImage)
	s.handle(http.MethodGet, agent.PatternImageFiles, s.exportImageFiles)
	s.handle(http.MethodGet, agent.PatternImageConfig, s.readImageConfig)

	s.handle(http.MethodPost, agent.PatternContainerStart, s.startContainer)
	s.handle(http.MethodPost, agent.PatternContainerStop, s.stopContainer)
	s.handle(http.MethodPost, agent.PatternContainerExec, s.execContainer)
	s.handle(http.MethodPost, agent.PatternContainerFiles, s.importContainerFiles)
	s.handle(http.MethodGet, agent.PatternContainerImageConfig, s.readContainerImageConfig)
	s.handle(http.MethodPatch, agent.PatternContainerImageConfig, s.updateContainerImageConfig)
	s.handle(http.MethodPost, agent.PatternContainerCommit, s.commitContainer)
	s.handle(http.MethodDelete, agent.PatternContainer, s.removeContainer)

	s.handle(http.MethodGet, agent.PatternBlueprintList, s.listBlueprints)
	s.handle(http.MethodPut, agent.PatternBlueprint, s.createBlueprint)
	s.handle(http.MethodGet, agent.PatternBlueprint, s.readBlueprint)
	s.handle(http.MethodPost, agent.PatternBlueprintStart, s.startBlueprint)
	s.handle(http.MethodPost, agent.PatternBlueprintStop, s.stopBlueprint)
	s.handle(http.MethodDelete, agent.PatternBlueprint, s.removeBlueprint)

	s.handle(http.MethodPost, agent.PatternPackageList, s.importPackage)

	return s
}

// Routes requests with method on pattern to handler.
func (s *Server) handle(method, pattern string, handler http.HandlerFunc) {
	s.mux.HandleFunc(fmt.Sprintf("%s %s", method, pattern), handler)
}

// Returns the TLS config the server must be served with.
//
// The agent presents the certificate of its identity, and accepts clients
// whose certificates chain to its root and are not revoked.
func (s *Server) TLSConfig() *tls.Config {
	return s.identity.tlsConfig()
}

// Serves an HTTP request by routing it to the matching handler.
//
// Before enrollment, every route except enrollment and certification answers
// with [agent.ErrorCodeAgentNotEnrolled]. After enrollment, those two answer
// with [agent.ErrorCodeAgentEnrolled].
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	enrolled := s.identity.Enrolled()
	switch {
	case !enrolled && !enrollmentPath(r.URL.Path):
		writeError(w, agent.ErrorCodeAgentNotEnrolled, "agent is not enrolled")
	case enrolled && enrollmentPath(r.URL.Path):
		writeError(w, agent.ErrorCodeAgentEnrolled, "agent is already enrolled")
	default:
		s.mux.ServeHTTP(w, r)
	}
}

// Whether path is served before the agent is enrolled.
func enrollmentPath(path string) bool {
	return path == agent.PatternEnroll || path == agent.PatternCertify
}
