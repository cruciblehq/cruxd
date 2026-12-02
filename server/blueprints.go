package server

import (
	"fmt"
	"net/http"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/httpx"
)

// Answers with the blueprints on the instance.
func (s *Server) listBlueprints(w http.ResponseWriter, r *http.Request) {
	ids, err := s.agent.ListBlueprints(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	_ = httpx.Write(w, agent.MediaTypeBlueprintList, agent.BodyFormat, http.StatusOK, agent.BlueprintList{Blueprints: ids})
}

// Creates the blueprint the request path names from the description in the
// body, without starting it.
//
// Answers 201 with the path of the blueprint in the Location header.
func (s *Server) createBlueprint(w http.ResponseWriter, r *http.Request) {
	id, err := blueprintID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var info agent.BlueprintInfo
	if err := httpx.DecodeRequest(r, agent.MediaTypeBlueprintInfo, agent.BodyFormat, &info); err != nil {
		fail(w, err)
		return
	}
	if err := s.agent.CreateBlueprint(r.Context(), id, info); err != nil {
		fail(w, err)
		return
	}
	w.Header().Set(httpx.HeaderLocation, agent.BlueprintPath(id))
	w.WriteHeader(http.StatusCreated)
}

// Answers with the state of the blueprint.
func (s *Server) readBlueprint(w http.ResponseWriter, r *http.Request) {
	id, err := blueprintID(r)
	if err != nil {
		fail(w, err)
		return
	}
	b, err := s.agent.ReadBlueprint(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	_ = httpx.Write(w, agent.MediaTypeBlueprint, agent.BodyFormat, http.StatusOK, b)
}

// Starts the blueprint.
func (s *Server) startBlueprint(w http.ResponseWriter, r *http.Request) {
	id, err := blueprintID(r)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.agent.StartBlueprint(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Stops the workers of the blueprint.
func (s *Server) stopBlueprint(w http.ResponseWriter, r *http.Request) {
	id, err := blueprintID(r)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.agent.StopBlueprint(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Removes the blueprint from the instance.
func (s *Server) removeBlueprint(w http.ResponseWriter, r *http.Request) {
	id, err := blueprintID(r)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.agent.RemoveBlueprint(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Returns the identity of the blueprint the request path names.
//
// Returns an error wrapping [manifest.ErrInvalidBlueprintID] when the
// namespace, resource, and version do not form a valid identity.
func blueprintID(r *http.Request) (manifest.BlueprintID, error) {
	id := manifest.BlueprintID{
		Name:    fmt.Sprintf("%s/%s", r.PathValue(agent.ParamNamespace), r.PathValue(agent.ParamResource)),
		Version: r.PathValue(agent.ParamVersion),
	}
	if err := id.Validate(); err != nil {
		return manifest.BlueprintID{}, err
	}
	return id, nil
}
