package scheduler

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"ferti/pkg/protocol"
)

// DurationMargin pads the estimate for pump start/stop jitter and clock skew.
const DurationMargin = 30 * time.Second

// EstimateDuration is the worst-case pump-on time slot of a job:
// pre + dose + flush + t_valve + t_rise + t_stop + margin.
func EstimateDuration(preS, doseS, flushS int, th protocol.Thresholds) time.Duration {
	th = th.WithDefaults()
	return time.Duration(preS+doseS+flushS+th.TValveS+th.TRiseS+th.TStopS)*time.Second + DurationMargin
}

// Def is one enabled schedule, resolved for planning.
type Def struct {
	ScheduleID, ClusterID, GreenhouseID, RecipeID int64
	GreenhouseNo                                  int
	StartTime                                     time.Duration // since local midnight
	Days                                          []int         // ISO 1=Mon..7=Sun
	ValidFrom, ValidTo                            *time.Time    // calendar dates (Y/M/D only), inclusive
	Duration                                      time.Duration
}

// Busy is a pump slot that is already taken (running or about-to-start jobs).
type Busy struct {
	JobID      string
	ClusterID  int64
	Start, End time.Time
}

type Input struct {
	From, To time.Time // occurrences with planned time in (From, To]
	Loc      *time.Location
	MaxPumps int
	Defs     []Def
	Fixed    []Busy
}

const (
	ConflictPumpLimit = "pump_limit"   // farm max_concurrent_pumps reached
	ConflictCluster   = "cluster_busy" // the cluster's rig already has a job then
)

type Placement struct {
	JobID                                         string
	ScheduleID, ClusterID, GreenhouseID, RecipeID int64
	GreenhouseNo                                  int
	Planned, Start                                time.Time
	Duration                                      time.Duration
	Conflict                                      string // why it was shifted; "" if not
}

// JobID is stable for a schedule occurrence: planned local time + cluster + greenhouse + schedule.
func JobID(planned time.Time, loc *time.Location, clusterID int64, greenhouseNo int, scheduleID int64) string {
	return fmt.Sprintf("j-%s-c%02d-g%d-s%d", planned.In(loc).Format("20060102-1504"), clusterID, greenhouseNo, scheduleID)
}

func civil(t time.Time) int { return t.Year()*10000 + int(t.Month())*100 + t.Day() }

// Occurrences lists schedule occurrences in (From, To], ordered by planned time
// then cluster, greenhouse, schedule. Calendar math is done in Loc, so DST-free and DST zones both work.
func Occurrences(in Input) []Placement {
	var out []Placement
	from, to := in.From.In(in.Loc), in.To.In(in.Loc)
	for d := time.Date(from.Year(), from.Month(), from.Day()-1, 0, 0, 0, 0, in.Loc); !d.After(to); d = d.AddDate(0, 0, 1) {
		iso := (int(d.Weekday())+6)%7 + 1
		for _, def := range in.Defs {
			if !slices.Contains(def.Days, iso) ||
				(def.ValidFrom != nil && civil(d) < civil(*def.ValidFrom)) || (def.ValidTo != nil && civil(d) > civil(*def.ValidTo)) {
				continue
			}
			planned := time.Date(d.Year(), d.Month(), d.Day(), int(def.StartTime/time.Hour), int(def.StartTime%time.Hour/time.Minute), 0, 0, in.Loc)
			if !planned.After(in.From) || planned.After(in.To) {
				continue
			}
			out = append(out, Placement{JobID: JobID(planned, in.Loc, def.ClusterID, def.GreenhouseNo, def.ScheduleID),
				ScheduleID: def.ScheduleID, ClusterID: def.ClusterID, GreenhouseID: def.GreenhouseID, RecipeID: def.RecipeID,
				GreenhouseNo: def.GreenhouseNo, Planned: planned, Start: planned, Duration: def.Duration})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.Planned.Equal(b.Planned) {
			return a.Planned.Before(b.Planned)
		}
		if a.ClusterID != b.ClusterID {
			return a.ClusterID < b.ClusterID
		}
		if a.GreenhouseNo != b.GreenhouseNo {
			return a.GreenhouseNo < b.GreenhouseNo
		}
		return a.ScheduleID < b.ScheduleID
	})
	return out
}

// Plan places every occurrence greedily in planned order: at its planned time
// if the cluster is free and fewer than MaxPumps jobs run then, otherwise right
// after the earliest-ending overlapping job (repeated until it fits).
func Plan(in Input) []Placement {
	maxPumps := max(in.MaxPumps, 1)
	busy := slices.Clone(in.Fixed)
	out := Occurrences(in)
	for i := range out {
		p := &out[i]
		t := p.Planned
		for {
			ok, clusterBusy, next := fits(busy, t, p.Duration, p.ClusterID, maxPumps)
			if ok {
				break
			}
			if p.Conflict == "" {
				p.Conflict = ConflictPumpLimit
				if clusterBusy {
					p.Conflict = ConflictCluster
				}
			}
			t = next // strictly later: every overlapping slot ends after t
		}
		if p.Conflict != "" {
			t = ceilSecond(t)
		}
		p.Start = t
		busy = append(busy, Busy{JobID: p.JobID, ClusterID: p.ClusterID, Start: t, End: t.Add(p.Duration)})
	}
	return out
}

// fits reports whether [t, t+d) is free for the cluster and under the pump limit;
// if not, next is the earliest end among the overlapping slots.
func fits(busy []Busy, t time.Time, d time.Duration, cluster int64, maxPumps int) (ok, clusterBusy bool, next time.Time) {
	end := t.Add(d)
	var over []Busy
	for _, b := range busy {
		if b.Start.Before(end) && t.Before(b.End) {
			over = append(over, b)
			clusterBusy = clusterBusy || b.ClusterID == cluster
		}
	}
	if !clusterBusy && peak(over, t) < maxPumps {
		return true, false, time.Time{}
	}
	next = over[0].End
	for _, b := range over[1:] {
		if b.End.Before(next) {
			next = b.End
		}
	}
	return false, clusterBusy, next
}

// peak is the most slots of over active at once at or after t (over all overlap [t, end)).
func peak(over []Busy, t time.Time) int {
	points := []time.Time{t}
	for _, b := range over {
		if b.Start.After(t) {
			points = append(points, b.Start)
		}
	}
	best := 0
	for _, p := range points {
		n := 0
		for _, b := range over {
			if !b.Start.After(p) && p.Before(b.End) {
				n++
			}
		}
		best = max(best, n)
	}
	return best
}

func ceilSecond(t time.Time) time.Time {
	if r := t.Truncate(time.Second); !r.Equal(t) {
		return r.Add(time.Second)
	}
	return t
}
