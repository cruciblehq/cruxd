package server

import (
	"net/http"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

// Creates a container from the image the request names, held by the lease
// the request path names.
//
// Answers 201 with the container and its path in the Location header.
func (s *Server) createContainer(w http.ResponseWriter, r *http.Request) {
	var info agent.ContainerInfo
	if err := httpx.DecodeRequest(r, agent.MediaTypeContainerInfo, agent.BodyFormat, &info); err != nil {
		fail(w, err)
		return
	}
	id, err := s.agent.CreateContainer(r.Context(), leaseID(r), info.Image, info.Options)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set(httpx.HeaderLocation, agent.ContainerPath(id))
	_ = httpx.Write(w, agent.MediaTypeContainer, agent.BodyFormat, http.StatusCreated, agent.Container{ID: id})
}

// Starts the main process of the container.
func (s *Server) startContainer(w http.ResponseWriter, r *http.Request) {
	if err := s.agent.StartContainer(r.Context(), containerID(r)); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Stops the main process of the container.
func (s *Server) stopContainer(w http.ResponseWriter, r *http.Request) {
	if err := s.agent.StopContainer(r.Context(), containerID(r)); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Applies the tar of files in the request body to the writable snapshot of
// the container.
func (s *Server) importContainerFiles(w http.ResponseWriter, r *http.Request) {
	if err := httpx.CheckContentType(r.Header.Get(httpx.HeaderContentType), agent.MediaTypeFileTree.String()); err != nil {
		fail(w, err)
		return
	}
	if err := s.agent.ImportContainerFiles(r.Context(), containerID(r), r.Body); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Answers with the config of the image the container will commit.
func (s *Server) readContainerImageConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.agent.ReadContainerImageConfig(r.Context(), containerID(r))
	if err != nil {
		fail(w, err)
		return
	}
	_ = httpx.Write(w, agent.MediaTypeImageConfig, agent.BodyFormat, http.StatusOK, cfg)
}

// Sets the config of the image the container will commit.
func (s *Server) updateContainerImageConfig(w http.ResponseWriter, r *http.Request) {
	var cfg agent.ImageConfig
	if err := httpx.DecodeRequest(r, agent.MediaTypeImageConfig, agent.BodyFormat, &cfg); err != nil {
		fail(w, err)
		return
	}
	if err := s.agent.UpdateContainerImageConfig(r.Context(), containerID(r), cfg); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Creates an image from the current state of the container.
//
// Answers 201 with the image and its path in the Location header.
func (s *Server) commitContainer(w http.ResponseWriter, r *http.Request) {
	var req agent.CommitRequest
	if err := httpx.DecodeRequest(r, agent.MediaTypeCommitRequest, agent.BodyFormat, &req); err != nil {
		fail(w, err)
		return
	}
	id, err := s.agent.CommitContainer(r.Context(), containerID(r), req.CreatedBy)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set(httpx.HeaderLocation, agent.ImagePath(id))
	_ = httpx.Write(w, agent.MediaTypeImage, agent.BodyFormat, http.StatusCreated, agent.Image{ID: id})
}

// Removes the container and its writable snapshot.
func (s *Server) removeContainer(w http.ResponseWriter, r *http.Request) {
	if err := s.agent.RemoveContainer(r.Context(), containerID(r)); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Returns the identity of the container the request path names.
func containerID(r *http.Request) agent.ContainerID {
	return agent.ContainerID(r.PathValue(agent.ParamContainer))
}
