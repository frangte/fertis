// Package scheduler generates jobs and keeps device schedules in sync.
// Wave 1 holds only the config/schedule senders; job generation, pump limits
// and missed-job detection come in Wave 2 and reuse SendSchedule.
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
	return s.Bus.Send(ctx, deviceID, protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: &cfg}, wait)
}

// SendSchedule sends the next 48 h of planned/synced schedule jobs
// (sync_schedule, full replacement) and marks them synced on a positive ack.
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
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		jobs = append(jobs, protocol.ScheduleJob{
			JobID: r.ID, StartAt: protocol.TP(r.StartAt), Greenhouse: int(r.GreenhouseNo), DosingPair: int(r.DosingPair),
			PreS: int(r.PreS), DoseS: int(r.DoseS), FlushS: int(r.FlushS),
			ECMin: r.EcMin, ECMax: r.EcMax, PHMin: r.PhMin, PHMax: r.PhMax, StopOnEC: r.StopOnEc,
		})
		ids = append(ids, r.ID)
	}
	res, err := s.Bus.Send(ctx, deviceID, protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: c.ScheduleVersion, Jobs: jobs}, wait)
	if err == nil && res.Ack != nil && res.Ack.OK && len(ids) > 0 {
		if err := s.Q.MarkJobsSynced(ctx, ids); err != nil {
			s.Log.Error("mark jobs synced", "cluster", c.ID, "err", err)
		}
	}
	return res, err
}
