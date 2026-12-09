package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"ferti/internal/server/command"
	"ferti/internal/server/model"
	"ferti/internal/server/store"
	"ferti/internal/server/ws"
	"ferti/pkg/protocol"
)

// onlineCluster loads the cluster from the URL and refuses offline devices:
// MQTT sessions are clean, so a command to an offline device would be lost.
func (s *Server) onlineCluster(r *http.Request) (store.Cluster, error) {
	c, err := s.clusterParam(r)
	if err != nil {
		return c, err
	}
	if !s.liveFor(c.DeviceID).Online {
		return c, model.Err(http.StatusConflict, "device_offline", "device is offline")
	}
	return c, nil
}

func (s *Server) runNow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GreenhouseNo int   `json:"greenhouse_no"`
		RecipeID     int64 `json:"recipe_id"`
	}
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	c, err := s.onlineCluster(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	ctx := r.Context()
	gh, err := s.Q.GetGreenhouseByNo(ctx, store.GetGreenhouseByNoParams{ClusterID: c.ID, No: int16(req.GreenhouseNo)})
	if errors.Is(err, pgx.ErrNoRows) {
		s.writeErr(w, badReq("greenhouse %d does not exist in this cluster", req.GreenhouseNo))
		return
	} else if err != nil {
		s.writeErr(w, err)
		return
	}
	rec, err := s.Q.GetRecipe(ctx, req.RecipeID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && rec.FarmID != c.FarmID) {
		s.writeErr(w, badReq("recipe not found in this farm"))
		return
	} else if err != nil {
		s.writeErr(w, err)
		return
	}
	farm, err := s.Q.GetFarm(ctx, c.FarmID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	loc, err := time.LoadLocation(farm.Timezone)
	if err != nil {
		loc = time.UTC
	}
	now := time.Now()
	var rb [2]byte
	_, _ = rand.Read(rb[:])
	jobID := fmt.Sprintf("j-%s-c%02d-g%d-m%s", now.In(loc).Format("20060102-1504"), c.ID, req.GreenhouseNo, hex.EncodeToString(rb[:]))
	job, err := s.Q.InsertJob(ctx, store.InsertJobParams{ID: jobID, ClusterID: c.ID, GreenhouseID: gh.ID, RecipeID: rec.ID,
		StartAt: now, PlannedStartAt: now, State: "planned", Source: "manual"})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.Hub.Publish(ws.Msg{Type: ws.TypeJobUpdate, FarmID: &c.FarmID, ClusterID: &c.ID, DeviceID: c.DeviceID, Data: model.JobFrom(job, gh.No)})

	cmd := protocol.Cmd{Type: protocol.CmdRunNow, Job: &protocol.ScheduleJob{JobID: jobID, Greenhouse: req.GreenhouseNo,
		DosingPair: int(rec.DosingPair), PreS: int(rec.PreS), DoseS: int(rec.DoseS), FlushS: int(rec.FlushS),
		ECMin: rec.EcMin, ECMax: rec.EcMax, PHMin: rec.PhMin, PHMax: rec.PhMax, StopOnEC: rec.StopOnEc}}
	res, err := s.Bus.Send(ctx, c.DeviceID, cmd, command.DefaultWait)
	if err != nil {
		s.Sched.FailJob(ctx, jobID, "publish_failed")
		s.writeErr(w, err)
		return
	}
	// A refused ack (ok:false) fails the job in Scheduler.OnAck, late acks included.
	res.JobID = jobID
	s.Sched.Trigger() // the rig is now busy: later scheduled jobs may need shifting
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	c, err := s.onlineCluster(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	res, err := s.Bus.Send(r.Context(), c.DeviceID, protocol.Cmd{Type: protocol.CmdStop, JobID: s.liveFor(c.DeviceID).JobID}, command.DefaultWait)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) resetFault(w http.ResponseWriter, r *http.Request) {
	c, err := s.onlineCluster(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	// Latched alarms clear in alert.Service.OnAck when the ack is ok.
	res, err := s.Bus.Send(r.Context(), c.DeviceID, protocol.Cmd{Type: protocol.CmdResetFault}, command.DefaultWait)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
