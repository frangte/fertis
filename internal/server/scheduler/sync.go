// Package scheduler generates jobs and keeps device schedules in sync.
// It also tracks job state from device events and flags missed jobs.
package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"ferti/internal/server/command"
	"ferti/internal/server/model"
	"ferti/internal/server/store"
	"ferti/pkg/protocol"
)

type Syncer struct {
	Q   *store.Queries
	Bus *command.Bus
	Log *slog.Logger
}

// SendConfig sends the cluster's current config (set_config) to its device.
func (s *Syncer) SendConfig(ctx context.Context, deviceID string, wait time.Duration) (model.CommandResult, error) {
	c, err := s.Q.GetClusterByDevice(ctx, deviceID)
	if err != nil {
		return model.CommandResult{}, fmt.Errorf("cluster for %s: %w", deviceID, err)
	}
	var cfg protocol.DeviceConfig
	if err := json.Unmarshal(c.Config, &cfg); err != nil {
		return model.CommandResult{}, fmt.Errorf("cluster %d config: %w", c.ID, err)
	}
	cfg.ConfigVersion = c.ConfigVersion
	if ci := &cfg.Circulation; ci.Enabled {
		rc, err := s.Q.GetRecipe(ctx, ci.RecipeID)
		if err != nil {
			return model.CommandResult{}, fmt.Errorf("cluster %d circulation recipe %d: %w", c.ID, ci.RecipeID, err)
		}
		ci.Job = &protocol.ScheduleJob{DosingPair: int(rc.DosingPair), PreS: int(rc.PreS), DoseS: int(rc.DoseS), FlushS: int(rc.FlushS),
			ECMin: rc.EcMin, ECMax: rc.EcMax, PHMin: rc.PhMin, PHMax: rc.PhMax, StopOnEC: rc.StopOnEc}
		farm, err := s.Q.GetFarm(ctx, c.FarmID)
		if err != nil {
			return model.CommandResult{}, err
		}
		loc, err := time.LoadLocation(farm.Timezone)
		if err != nil {
			return model.CommandResult{}, err
		}
		// shortcut: in a DST zone the device keeps the old offset until the next set_config.
		_, ci.UTCOffsetS = time.Now().In(loc).Zone()
	}
	return s.Bus.Send(ctx, deviceID, protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: &cfg}, wait)
}

// SendSchedule sends the next 48 h of planned/synced schedule jobs
// (sync_schedule, full replacement).
func (s *Syncer) SendSchedule(ctx context.Context, deviceID string, wait time.Duration) (model.CommandResult, error) {
	c, err := s.Q.GetClusterByDevice(ctx, deviceID)
	if err != nil {
		return model.CommandResult{}, fmt.Errorf("cluster for %s: %w", deviceID, err)
	}
	rows, err := s.Q.ListJobsForSync(ctx, c.ID)
	if err != nil {
		return model.CommandResult{}, err
	}
	jobs := make([]protocol.ScheduleJob, 0, len(rows))
	for _, r := range rows {
		j := protocol.ScheduleJob{
			JobID: r.ID, StartAt: protocol.TP(r.StartAt), Greenhouse: int(r.GreenhouseNo), DosingPair: int(r.DosingPair),
			PreS: int(r.PreS), DoseS: int(r.DoseS), FlushS: int(r.FlushS),
			ECMin: r.EcMin, ECMax: r.EcMax, PHMin: r.PhMin, PHMax: r.PhMax, StopOnEC: r.StopOnEc,
		}
		// Pushed back behind a sibling greenhouse or another job: start_at is only an estimate,
		// so the device starts it as soon as the pump frees up, never before its planned time.
		if r.PlannedStartAt.Before(r.StartAt) {
			j.EarliestAt = protocol.TP(r.PlannedStartAt)
		}
		jobs = append(jobs, j)
	}
	// Jobs become `synced` in Scheduler.OnAck, which also catches acks that arrive after wait.
	return s.Bus.Send(ctx, deviceID, protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: c.ScheduleVersion, Jobs: jobs}, wait)
}
