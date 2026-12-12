package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"ferti/internal/server/model"
	"ferti/internal/server/store"
)

const maxFirmwareBytes = 16 << 20

type component struct {
	Name string `json:"name"`
	Qty  int    `json:"qty"`
}

type productBody struct {
	Code        *string      `json:"code"`
	Name        *string      `json:"name"`
	Description *string      `json:"description"`
	FWVersion   *string      `json:"fw_version"`
	Components  *[]component `json:"components"`
}

// validate trims and checks the fields that are set; components come back as JSON (nil if unset).
func (b *productBody) validate() (json.RawMessage, error) {
	text := func(p *string, field string, min, max int) error {
		if p == nil {
			return nil
		}
		*p = strings.TrimSpace(*p)
		if n := utf8.RuneCountInString(*p); n < min || n > max {
			return badReq("%s must be %d..%d chars", field, min, max)
		}
		return nil
	}
	if err := errors.Join(text(b.Code, "code", 1, 64), text(b.Name, "name", 1, 120),
		text(b.Description, "description", 0, 2000), text(b.FWVersion, "fw_version", 0, 64)); err != nil {
		return nil, err
	}
	if b.Components == nil {
		return nil, nil
	}
	if len(*b.Components) > 100 {
		return nil, badReq("at most 100 components")
	}
	for i := range *b.Components {
		c := &(*b.Components)[i]
		c.Name = strings.TrimSpace(c.Name)
		if c.Name == "" || utf8.RuneCountInString(c.Name) > 120 || c.Qty < 1 || c.Qty > 10000 {
			return nil, badReq("component %d needs a name (≤ 120 chars) and qty 1..10000", i+1)
		}
	}
	return json.Marshal(*b.Components)
}

func (s *Server) listProducts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Q.ListProducts(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Items[store.ListProductsRow]{Items: rows})
}

func (s *Server) createProduct(w http.ResponseWriter, r *http.Request) {
	var b productBody
	if err := decode(w, r, &b); err != nil {
		s.writeErr(w, err)
		return
	}
	if b.Code == nil || b.Name == nil {
		s.writeErr(w, badReq("code and name are required"))
		return
	}
	comps, err := b.validate()
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if comps == nil {
		comps = json.RawMessage("[]")
	}
	p := store.CreateProductParams{Code: *b.Code, Name: *b.Name, Components: comps}
	if b.Description != nil {
		p.Description = *b.Description
	}
	if b.FWVersion != nil {
		p.FwVersion = *b.FWVersion
	}
	row, err := s.Q.CreateProduct(r.Context(), p)
	if err != nil {
		s.writeErr(w, err) // duplicate code → 409
		return
	}
	writeJSON(w, http.StatusCreated, row)
}

func (s *Server) patchProduct(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var b productBody
	if err := decode(w, r, &b); err != nil {
		s.writeErr(w, err)
		return
	}
	comps, err := b.validate()
	if err != nil {
		s.writeErr(w, err)
		return
	}
	row, err := s.Q.UpdateProduct(r.Context(), store.UpdateProductParams{ID: id, Code: b.Code, Name: b.Name,
		Description: b.Description, FwVersion: b.FWVersion, Components: comps})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) deleteProduct(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	n, err := s.Q.DeleteProduct(r.Context(), id)
	switch {
	case pgCode(err) == "23503":
		s.writeErr(w, model.Err(http.StatusConflict, "conflict", "product is used by registered devices"))
	case err != nil:
		s.writeErr(w, err)
	case n == 0:
		s.writeErr(w, model.Err(http.StatusNotFound, "not_found", "product not found"))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// putFirmware replaces the product's firmware file: raw bytes in the body, ?filename= for its name.
func (s *Server) putFirmware(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("filename"))
	if name == "" || len(name) > 200 || strings.ContainsAny(name, `/\`) {
		s.writeErr(w, badReq("filename required (≤ 200 chars, no path)"))
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFirmwareBytes))
	if err != nil {
		s.writeErr(w, badReq("firmware must be at most %d MiB", maxFirmwareBytes>>20))
		return
	}
	if len(data) == 0 {
		s.writeErr(w, badReq("empty firmware file"))
		return
	}
	sum := sha256.Sum256(data)
	p := store.UpsertFirmwareParams{ProductID: id, Filename: name, Sha256: hex.EncodeToString(sum[:]), Size: int32(len(data)), Data: data}
	if err := s.Q.UpsertFirmware(r.Context(), p); pgCode(err) == "23503" {
		s.writeErr(w, model.Err(http.StatusNotFound, "not_found", "product not found"))
		return
	} else if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"filename": p.Filename, "sha256": p.Sha256, "size": p.Size})
}

func (s *Server) getFirmware(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	f, err := s.Q.GetFirmware(r.Context(), id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Filename}))
	w.Header().Set("Content-Length", strconv.Itoa(len(f.Data)))
	_, _ = w.Write(f.Data)
}
