package api

import (
	"net/http"

	"ferti/internal/server/store"
)

// labelParam loads the {id} label, 404 when it belongs to another farm.
func (s *Server) labelParam(r *http.Request) (store.Label, error) {
	id, err := idParam(r)
	if err != nil {
		return store.Label{}, err
	}
	l, err := s.Q.GetLabel(r.Context(), id)
	if err != nil {
		return l, err
	}
	return l, inFarm(r.Context(), l.FarmID)
}

func (s *Server) createLabel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FarmID int64  `json:"farm_id"`
		Name   string `json:"name"`
	}
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	if err := inFarm(r.Context(), req.FarmID); err != nil {
		s.writeErr(w, err)
		return
	}
	name, err := cleanName(&req.Name)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	l, err := s.Q.CreateLabel(r.Context(), store.CreateLabelParams{FarmID: req.FarmID, Name: name})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, l)
}

func (s *Server) renameLabel(w http.ResponseWriter, r *http.Request) {
	cur, err := s.labelParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	name, err := cleanName(&req.Name)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	l, err := s.Q.RenameLabel(r.Context(), store.RenameLabelParams{ID: cur.ID, Name: name})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// deleteLabel: its clusters fall back to "no label" (ON DELETE SET NULL).
func (s *Server) deleteLabel(w http.ResponseWriter, r *http.Request) {
	cur, err := s.labelParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.Q.DeleteLabel(r.Context(), cur.ID); err != nil {
		s.writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setClusterLabel: label_id null removes the label. The device never sees labels, so no config bump.
func (s *Server) setClusterLabel(w http.ResponseWriter, r *http.Request) {
	c, err := s.clusterParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var req struct {
		LabelID *int64 `json:"label_id"`
	}
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	if req.LabelID != nil {
		l, err := s.Q.GetLabel(r.Context(), *req.LabelID)
		if err != nil || l.FarmID != c.FarmID {
			s.writeErr(w, badReq("label not found in this farm"))
			return
		}
	}
	if _, err := s.Q.SetClusterLabel(r.Context(), store.SetClusterLabelParams{ID: c.ID, LabelID: req.LabelID}); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": c.ID, "label_id": req.LabelID})
}
