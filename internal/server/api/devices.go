package api

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"ferti/internal/server/model"
	"ferti/internal/server/provision"
	"ferti/internal/server/store"
	"ferti/pkg/protocol"
)

func (s *Server) hello(w http.ResponseWriter, r *http.Request) {
	var req protocol.HelloRequest
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	resp, err := s.Prov.Hello(r.Context(), req)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	var rows []store.Device
	var err error
	if cs := r.URL.Query().Get("claim_state"); cs != "" {
		rows, err = s.Q.ListDevicesByClaim(r.Context(), cs)
	} else {
		rows, err = s.Q.ListDevices(r.Context())
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	out := model.Items[model.Device]{Items: make([]model.Device, 0, len(rows))}
	for _, d := range rows {
		out.Items = append(out.Items, model.DeviceFrom(d))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) assign(w http.ResponseWriter, r *http.Request) {
	var req provision.AssignReq
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	c, err := s.Prov.Assign(r.Context(), chi.URLParam(r, "id"), req)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

type serverState struct {
	DeviceID        string              `json:"device_id"`
	ClusterID       *int64              `json:"cluster_id"`
	Online          bool                `json:"online"`
	ClaimState      string              `json:"claim_state"`
	Status          *protocol.Status    `json:"status"`
	Telemetry       *protocol.Telemetry `json:"telemetry"`
	ReceivedAt      *time.Time          `json:"received_at"`
	LastPingRTTMs   *int64              `json:"last_ping_rtt_ms"`
	ConfigVersion   int64               `json:"config_version"`   // desired (cluster) version
	ScheduleVersion int64               `json:"schedule_version"` // desired (cluster) version
	ServerTime      time.Time           `json:"server_time"`
}

func (s *Server) serverState(w http.ResponseWriter, r *http.Request) {
	st, ok := s.Live.Get(chi.URLParam(r, "id"))
	if !ok {
		s.writeErr(w, model.Err(http.StatusNotFound, "not_found", "device not found"))
		return
	}
	writeJSON(w, http.StatusOK, serverState{
		DeviceID: st.DeviceID, ClusterID: st.ClusterID, Online: st.Online, ClaimState: st.ClaimState,
		Status: st.Status, Telemetry: st.Telemetry, ReceivedAt: st.ReceivedAt, LastPingRTTMs: st.LastPingRTT,
		ConfigVersion: st.DesiredConfig, ScheduleVersion: st.DesiredSchedule, ServerTime: time.Now(),
	})
}
