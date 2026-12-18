package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/store"
)

func pgCode(err error) string {
	var e *pgconn.PgError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func queryID(r *http.Request, key string) (*int64, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil, nil
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return nil, badReq("%s must be a number", key)
	}
	return &id, nil
}

func validateRecipe(rc *model.Recipe) error {
	rc.Name = strings.TrimSpace(rc.Name)
	switch {
	case rc.Name == "" || utf8.RuneCountInString(rc.Name) > 80:
		return badReq("name must be 1..80 chars")
	case rc.DosingPair < 0 || rc.DosingPair > 5:
		return badReq("dosing_pair must be 0..5 (0 = plain water)")
	case rc.DosingPair == 0: // plain water: only pre_s (the watering time) matters
		if rc.PreS < 1 || rc.PreS > 7200 {
			return badReq("pre_s must be 1..7200 for plain water")
		}
		rc.DoseS, rc.FlushS, rc.ECMin, rc.ECMax, rc.PHMin, rc.PHMax, rc.StopOnEC = 0, 0, nil, nil, nil, nil, false
		return nil
	case rc.PreS < 0 || rc.PreS > 3600 || rc.FlushS < 0 || rc.FlushS > 3600:
		return badReq("pre_s and flush_s must be 0..3600")
	case rc.DoseS < 1 || rc.DoseS > 7200:
		return badReq("dose_s must be 1..7200")
	}
	in := func(v *float64, lo, hi float64) bool { return v == nil || (*v >= lo && *v <= hi) }
	if !in(rc.ECMin, 0, 20) || !in(rc.ECMax, 0, 20) || !in(rc.PHMin, 0, 14) || !in(rc.PHMax, 0, 14) {
		return badReq("ec must be 0..20 mS/cm, ph 0..14")
	}
	if (rc.ECMin != nil && rc.ECMax != nil && *rc.ECMin > *rc.ECMax) || (rc.PHMin != nil && rc.PHMax != nil && *rc.PHMin > *rc.PHMax) {
		return badReq("min must be ≤ max")
	}
	return nil
}

// recipeParam loads the recipe from the URL; other farms' recipes are 404.
func (s *Server) recipeParam(r *http.Request) (store.Recipe, error) {
	id, err := idParam(r)
	if err != nil {
		return store.Recipe{}, err
	}
	rc, err := s.Q.GetRecipe(r.Context(), id)
	if err != nil {
		return rc, err
	}
	return rc, inFarm(r.Context(), rc.FarmID)
}

func (s *Server) listRecipes(w http.ResponseWriter, r *http.Request) {
	farm, err := queryID(r, "farm_id")
	if err == nil && farm != nil {
		err = inFarm(r.Context(), *farm)
	} else if err == nil && who(r.Context()).Role != roleSuper {
		err = badReq("farm_id required")
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	rows, err := s.Q.ListRecipes(r.Context(), farm)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	out := model.Items[model.Recipe]{Items: make([]model.Recipe, 0, len(rows))}
	for _, rc := range rows {
		out.Items = append(out.Items, model.RecipeFrom(rc))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getRecipe(w http.ResponseWriter, r *http.Request) {
	rc, err := s.recipeParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, model.RecipeFrom(rc))
}

func (s *Server) createRecipe(w http.ResponseWriter, r *http.Request) {
	var rc model.Recipe
	if err := decode(w, r, &rc); err != nil {
		s.writeErr(w, err)
		return
	}
	if err := validateRecipe(&rc); err != nil {
		s.writeErr(w, err)
		return
	}
	if inFarm(r.Context(), rc.FarmID) != nil {
		s.writeErr(w, badReq("farm not found"))
		return
	}
	row, err := s.Q.CreateRecipe(r.Context(), store.CreateRecipeParams{FarmID: rc.FarmID, Name: rc.Name, DosingPair: int16(rc.DosingPair),
		PreS: int32(rc.PreS), DoseS: int32(rc.DoseS), FlushS: int32(rc.FlushS), EcMin: rc.ECMin, EcMax: rc.ECMax,
		PhMin: rc.PHMin, PhMax: rc.PHMax, StopOnEc: rc.StopOnEC})
	if pgCode(err) == "23503" {
		s.writeErr(w, badReq("farm not found"))
		return
	} else if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, model.RecipeFrom(row))
}

// patchRecipe merges the body onto the current recipe (absent keys keep their value; null clears a bound).
func (s *Server) patchRecipe(w http.ResponseWriter, r *http.Request) {
	cur, err := s.recipeParam(r)
	id := cur.ID
	if err != nil {
		s.writeErr(w, err)
		return
	}
	rc := model.RecipeFrom(cur)
	if err := decode(w, r, &rc); err != nil {
		s.writeErr(w, err)
		return
	}
	rc.ID, rc.FarmID = cur.ID, cur.FarmID
	if err := validateRecipe(&rc); err != nil {
		s.writeErr(w, err)
		return
	}
	row, err := s.Q.UpdateRecipe(r.Context(), store.UpdateRecipeParams{ID: id, Name: rc.Name, DosingPair: int16(rc.DosingPair),
		PreS: int32(rc.PreS), DoseS: int32(rc.DoseS), FlushS: int32(rc.FlushS), EcMin: rc.ECMin, EcMax: rc.ECMax,
		PhMin: rc.PHMin, PhMax: rc.PHMax, StopOnEc: rc.StopOnEC})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.Sched.RecipeChanged(id)
	bumped, err := s.Q.BumpConfigForRecipe(r.Context(), id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	for _, b := range bumped { // the device's next status is behind, so the ingest re-sends set_config
		s.Live.Update(b.DeviceID, false, func(x *live.State) { x.DesiredConfig = b.ConfigVersion })
	}
	writeJSON(w, http.StatusOK, model.RecipeFrom(row))
}

func (s *Server) deleteRecipe(w http.ResponseWriter, r *http.Request) {
	cur, err := s.recipeParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	inUse, err := s.Q.RecipeInCirculation(r.Context(), cur.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if inUse {
		s.writeErr(w, model.Err(http.StatusConflict, "conflict", "recipe is used by a cluster's circulation"))
		return
	}
	n, err := s.Q.DeleteRecipe(r.Context(), cur.ID)
	switch {
	case pgCode(err) == "23503":
		s.writeErr(w, model.Err(http.StatusConflict, "conflict", "recipe is used by schedules or jobs"))
	case err != nil:
		s.writeErr(w, err)
	case n == 0:
		s.writeErr(w, model.Err(http.StatusNotFound, "not_found", "recipe not found"))
	default:
		s.Sched.Trigger()
		w.WriteHeader(http.StatusNoContent)
	}
}
