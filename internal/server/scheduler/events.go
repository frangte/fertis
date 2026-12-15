package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"ferti/internal/server/alert"
	"ferti/internal/server/store"
	"ferti/pkg/protocol"
)

var jobResults = map[protocol.JobResult]bool{protocol.JobDone: true, protocol.JobFailed: true, protocol.JobCancelled: true, protocol.JobInterrupted: true}

// HandleEvent is an ingest event hook that moves job state from device events.
// Updates are scoped to the sending device's cluster; terminal jobs never move
// back, but a missed job may move forward (the device ran it offline).
func (s *Scheduler) HandleEvent(ctx context.Context, deviceID string, ev protocol.Event, _ time.Time) {
	switch ev.Type {
	case protocol.EvJobStep:
		var d protocol.JobStepData
		if ev.JobID == "" || json.Unmarshal(ev.Data, &d) != nil || d.Step == "" {
			return
		}
		_, err := s.Q.JobStep(ctx, store.JobStepParams{Step: string(d.Step), Ts: ev.TS.Time, JobID: ev.JobID, DeviceID: deviceID})
		s.after(ctx, ev.JobID, err)
	case protocol.EvJobDone:
		var d protocol.JobDoneData
		if ev.JobID == "" || json.Unmarshal(ev.Data, &d) != nil || !jobResults[d.Result] {
			s.Log.Warn("bad job_done", "device", deviceID, "job", ev.JobID)
			return
		}
		ended := d.EndedAt.Time
		if ended.IsZero() {
			ended = ev.TS.Time
		}
		var started *time.Time
		if d.StartedAt != nil {
			started = &d.StartedAt.Time
		}
		j, err := s.Q.JobDone(ctx, store.JobDoneParams{State: string(d.Result), EndedAt: ended, FaultCode: d.FaultCode,
			StartedAt: started, JobID: ev.JobID, DeviceID: deviceID})
		s.after(ctx, ev.JobID, err)
		// Failing mid-run comes with the device's own fault alarm; failing to start
		// (busy past the grace, manual mode, greenhouse off…) has none, so raise one.
		if err == nil && d.Result == protocol.JobFailed && started == nil {
			if _, _, err := s.Alerts.Raise(ctx, alert.Alert{ClusterID: &j.ClusterID, DeviceID: deviceID, JobID: j.ID,
				Code: protocol.AlarmJobMissed, Source: "server", Message: "job did not start: " + d.FaultCode}); err != nil {
				s.Log.Error("raise job_missed", "job", j.ID, "err", err)
			}
		}
	case protocol.EvBoot:
		var d protocol.BootData
		if json.Unmarshal(ev.Data, &d) != nil || d.InterruptedJobID == "" {
			return
		}
		_, err := s.Q.JobDone(ctx, store.JobDoneParams{State: string(protocol.JobInterrupted), EndedAt: ev.TS.Time,
			FaultCode: string(d.Reason), JobID: d.InterruptedJobID, DeviceID: deviceID})
		s.after(ctx, d.InterruptedJobID, err)
		if _, _, err := s.Alerts.Raise(ctx, alert.Alert{DeviceID: deviceID, JobID: d.InterruptedJobID, Code: protocol.AlarmJobInterrupted,
			Source: "device", Message: "job interrupted by " + string(d.Reason)}); err != nil {
			s.Log.Error("raise job_interrupted", "device", deviceID, "err", err)
		}
	}
}

// after pushes job_update when a row changed; no row = unknown job, another device's job, or already terminal.
func (s *Scheduler) after(ctx context.Context, jobID string, err error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		s.Log.Debug("job event ignored", "job", jobID)
	case err != nil:
		s.Log.Error("job event", "job", jobID, "err", err)
	default:
		s.pushJob(ctx, jobID)
	}
}
