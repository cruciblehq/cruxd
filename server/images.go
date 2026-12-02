package server

import (
	"io"
	"net/http"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
	"github.com/cruciblehq/utils-go/iox"
)

// Imports the OCI image archive in the request body into the agent's image
// store.
//
// Answers 201 with the image and its path in the Location header.
func (s *Server) importImage(w http.ResponseWriter, r *http.Request) {
	if err := httpx.CheckContentType(r.Header.Get(httpx.HeaderContentType), agent.MediaTypeImageArchive.String()); err != nil {
		fail(w, err)
		return
	}
	id, err := s.agent.ImportImage(r.Context(), r.Body)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set(httpx.HeaderLocation, agent.ImagePath(id))
	_ = httpx.Write(w, agent.MediaTypeImage, agent.BodyFormat, http.StatusCreated, agent.Image{ID: id})
}

// Writes the image as an OCI image archive in the response body.
//
// A failure before the first byte of the archive is answered with an error.
// A later failure ends the response early, since the status is already sent.
func (s *Server) exportImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(httpx.HeaderContentType, agent.MediaTypeImageArchive.String())
	body := iox.NewTrackingWriter(w)
	if err := s.agent.ExportImage(r.Context(), imageID(r), body); err != nil && !body.Written() {
		fail(w, err)
	}
}

// Writes the directory at the path in the query as a tar of files in the
// response body.
func (s *Server) exportImageFiles(w http.ResponseWriter, r *http.Request) {
	files, err := s.agent.ExportImageFiles(r.Context(), imageID(r), r.URL.Query().Get(agent.QueryPath))
	if err != nil {
		fail(w, err)
		return
	}
	defer files.Close()
	w.Header().Set(httpx.HeaderContentType, agent.MediaTypeFileTree.String())
	_, _ = io.Copy(w, files)
}

// Answers with the config of the image.
func (s *Server) readImageConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.agent.ReadImageConfig(r.Context(), imageID(r))
	if err != nil {
		fail(w, err)
		return
	}
	_ = httpx.Write(w, agent.MediaTypeImageConfig, agent.BodyFormat, http.StatusOK, cfg)
}

// Removes the image from the agent's image store.
func (s *Server) removeImage(w http.ResponseWriter, r *http.Request) {
	if err := s.agent.RemoveImage(r.Context(), imageID(r)); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Returns the identity of the image the request path names.
func imageID(r *http.Request) agent.ImageID {
	return agent.ImageID(r.PathValue(agent.ParamImage))
}
