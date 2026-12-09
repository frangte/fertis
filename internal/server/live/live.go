// Package live is the in-memory realtime state per device, updated by ingest
// on the hot path and read by the API and WS. Values are replaced, never
// mutated in place, so a shallow copy is a safe snapshot.
package live

import (
	"sync"
	"time"

	"ferti/pkg/protocol"
)

// State serializes as LiveState (docs/api.md).
type State struct {
	DeviceID        string              `json:"device_id"`
	ClusterID       *int64              `json:"cluster_id"`
	Online          bool                `json:"online"`
	ClaimState      string              `json:"claim_state"`
	Mode            string              `json:"mode"`
	State           string              `json:"state"`
	JobID           string              `json:"job_id"`
	Fault           *protocol.Fault     `json:"fault"`
	ConfigVersion   int64               `json:"config_version"`
	ScheduleVersion int64               `json:"schedule_version"`
	BufferLen       int                 `json:"buffer_len"`
	FWVersion       string              `json:"fw_version"`
	Telemetry       *protocol.Telemetry `json:"telemetry"`
	LastSeen        *time.Time          `json:"last_seen"`
	ReceivedAt      *time.Time          `json:"received_at"`
	LatencyMS       *int64              `json:"latency_ms"`

	// Server-side bookkeeping, not part of LiveState.
	FarmID          *int64           `json:"-"`
	Status          *protocol.Status `json:"-"` // last status as received
	DesiredConfig   int64            `json:"-"` // cluster.config_version
	DesiredSchedule int64            `json:"-"` // cluster.schedule_version
	LastPingRTT     *int64           `json:"-"`
}

type Store struct {
	mu sync.RWMutex
	m  map[string]*State
}

func New() *Store { return &Store{m: map[string]*State{}} }

func (s *Store) Get(id string) (State, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, ok := s.m[id]
	if !ok {
		return State{}, false
	}
	return *st, true
}

// Update applies fn to the device's state. create=false ignores unknown devices.
func (s *Store) Update(id string, create bool, fn func(*State)) (State, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.m[id]
	if !ok {
		if !create {
			return State{}, false
		}
		st = &State{DeviceID: id}
		s.m[id] = st
	}
	fn(st)
	return *st, true
}

// LatencyMS is received − device ts in milliseconds.
func LatencyMS(received time.Time, deviceTS time.Time) *int64 {
	v := received.Sub(deviceTS).Milliseconds()
	return &v
}

// All returns a snapshot of every device's state.
func (s *Store) All() []State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]State, 0, len(s.m))
	for _, st := range s.m {
		out = append(out, *st)
	}
	return out
}
