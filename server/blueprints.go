package server

import (
	"net/http"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

// Runs the slices of a blueprint on the instance.
func (s *Server) apply(w http.ResponseWriter, r *http.Request) {
	var req agent.ApplyRequest
	if err := httpx.DecodeRequest(r, agent.MediaTypeApplyRequest, agent.BodyFormat, &req); err != nil {
		_ = s.failOp(w, agent.ErrorCodeBadRequest, "invalid apply request")
		return
	}
	if err := s.agent.Apply(r.Context(), req); err != nil {
		_ = s.failErr(w, err)
		return
	}
	_ = httpx.Write(w, agent.MediaTypeApplyResponse, agent.BodyFormat, http.StatusOK, agent.ApplyResponse{})
}

// Imports the package archive in the data part of the request into the store
// of a blueprint.
func (s *Server) importPackage(w http.ResponseWriter, r *http.Request) {
	var req agent.ImportPackageRequest
	archive, err := httpx.ReadMultipart(r.Header.Get(httpx.HeaderContentType), r.Body, agent.MediaTypeImportPackageRequest, agent.BodyFormat, &req, agent.MediaTypePackageArchive)
	if err != nil {
		_ = s.failOp(w, agent.ErrorCodeBadRequest, "invalid import package request")
		return
	}
	if err := s.agent.ImportPackage(r.Context(), req.Blueprint, archive); err != nil {
		_ = s.failErr(w, err)
		return
	}
	_ = httpx.Write(w, agent.MediaTypeImportPackageResponse, agent.BodyFormat, http.StatusOK, agent.ImportPackageResponse{})
}

// Returns the state of a blueprint on the instance.
func (s *Server) inspectBlueprint(w http.ResponseWriter, r *http.Request) {
	var req agent.InspectBlueprintRequest
	if err := httpx.DecodeRequest(r, agent.MediaTypeInspectBlueprintRequest, agent.BodyFormat, &req); err != nil {
		_ = s.failOp(w, agent.ErrorCodeBadRequest, "invalid inspect blueprint request")
		return
	}
	status, err := s.agent.InspectBlueprint(r.Context(), req.Blueprint)
	if err != nil {
		_ = s.failErr(w, err)
		return
	}
	_ = httpx.Write(w, agent.MediaTypeInspectBlueprintResponse, agent.BodyFormat, http.StatusOK, agent.InspectBlueprintResponse{Status: status})
}

// Returns the blueprints the instance runs.
func (s *Server) listBlueprints(w http.ResponseWriter, r *http.Request) {
	var req agent.ListBlueprintsRequest
	if err := httpx.DecodeRequest(r, agent.MediaTypeListBlueprintsRequest, agent.BodyFormat, &req); err != nil {
		_ = s.failOp(w, agent.ErrorCodeBadRequest, "invalid list blueprints request")
		return
	}
	blueprints, err := s.agent.ListBlueprints(r.Context())
	if err != nil {
		_ = s.failErr(w, err)
		return
	}
	_ = httpx.Write(w, agent.MediaTypeListBlueprintsResponse, agent.BodyFormat, http.StatusOK, agent.ListBlueprintsResponse{Blueprints: blueprints})
}

// Destroys everything a blueprint has on the instance.
func (s *Server) destroyBlueprint(w http.ResponseWriter, r *http.Request) {
	var req agent.DestroyBlueprintRequest
	if err := httpx.DecodeRequest(r, agent.MediaTypeDestroyBlueprintRequest, agent.BodyFormat, &req); err != nil {
		_ = s.failOp(w, agent.ErrorCodeBadRequest, "invalid destroy blueprint request")
		return
	}
	if err := s.agent.DestroyBlueprint(r.Context(), req.Blueprint); err != nil {
		_ = s.failErr(w, err)
		return
	}
	_ = httpx.Write(w, agent.MediaTypeDestroyBlueprintResponse, agent.BodyFormat, http.StatusOK, agent.DestroyBlueprintResponse{})
}
