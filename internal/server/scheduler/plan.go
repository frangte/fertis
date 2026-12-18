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
	EndTime                                       time.Duration // start of the last run; used only when Runs > 1
	Runs                                          int           // 0 or 1 = a single run at StartTime
	Days                                          []int         // ISO 1=Mon..7=Sun
	ValidFrom, ValidTo                            *time.Time    // calendar dates (Y/M/D only), inclusive
	Duration                                      time.Duration
}

// Busy is a pump slot that is already taken (running or about-to-start jobs).
type Busy struct {
	JobID      string
	ClusterID  int64
	Start, End time.Time
	Run        string // schedule + planned time; the greenhouses of one "all greenhouses" run share it
}

type Input struct {
	From, To time.Time // occurrences with planned time in (From, To]
	Loc      *time.Location
	Defs     []Def
	Fixed    []Busy
}

const ConflictCluster = "cluster_busy" // the cluster's rig already has a job then

type Placement struct {
	JobID                                         string
	ScheduleID, ClusterID, GreenhouseID, RecipeID int64
	GreenhouseNo                                  int
	Planned, Start                                time.Time
	Duration                                      time.Duration
	Conflict                                      string // why it was shifted; "" if not
}

// RunStarts lists the run start offsets (since local midnight) of a schedule: Runs starts spread
// evenly from start to end, both included, rounded to the minute.
func RunStarts(start, end time.Duration, runs int) []time.Duration {
	if runs <= 1 {
		return []time.Duration{start}
	}
	span, n := int64((end-start)/time.Minute), int64(runs-1)
	out := make([]time.Duration, runs)
	for i := range out {
		out[i] = start + time.Duration((2*span*int64(i)+n)/(2*n))*time.Minute
	}
	return out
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
			for _, at := range RunStarts(def.StartTime, def.EndTime, def.Runs) {
				planned := time.Date(d.Year(), d.Month(), d.Day(), int(at/time.Hour), int(at%time.Hour/time.Minute), 0, 0, in.Loc)
				if !planned.After(in.From) || planned.After(in.To) {
					continue
				}
				out = append(out, Placement{JobID: JobID(planned, in.Loc, def.ClusterID, def.GreenhouseNo, def.ScheduleID),
					ScheduleID: def.ScheduleID, ClusterID: def.ClusterID, GreenhouseID: def.GreenhouseID, RecipeID: def.RecipeID,
					GreenhouseNo: def.GreenhouseNo, Planned: planned, Start: planned, Duration: def.Duration})
			}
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
// if the cluster is free, otherwise right after the cluster's earliest-ending
// overlapping job (repeated until it fits).
func Plan(in Input) []Placement {
	busy := slices.Clone(in.Fixed)
	out := Occurrences(in)
	for i := range out {
		p := &out[i]
		t := p.Planned
		run := fmt.Sprintf("%d@%d", p.ScheduleID, p.Planned.Unix())
		for {
			next, ok, other := fits(busy, t, p.Duration, p.ClusterID, run)
			if ok {
				break
			}
			if other { // waiting for a sibling greenhouse of the same run is the plan, not a conflict
				p.Conflict = ConflictCluster
			}
			t = next // strictly later: every overlapping slot ends after t
		}
		if !t.Equal(p.Planned) {
			t = ceilSecond(t)
		}
		p.Start = t
		busy = append(busy, Busy{JobID: p.JobID, ClusterID: p.ClusterID, Start: t, End: t.Add(p.Duration), Run: run})
	}
	return out
}

// fits reports whether [t, t+d) is free on the cluster; if not, next is the
// earliest end among the cluster's overlapping slots, and other is true when
// one of them is not from the given run.
func fits(busy []Busy, t time.Time, d time.Duration, cluster int64, run string) (next time.Time, ok, other bool) {
	end := t.Add(d)
	ok = true
	for _, b := range busy {
		if b.ClusterID == cluster && b.Start.Before(end) && t.Before(b.End) {
			other = other || b.Run == "" || b.Run != run
			if ok || b.End.Before(next) {
				next, ok = b.End, false
			}
		}
	}
	return next, ok, other
}

func ceilSecond(t time.Time) time.Time {
	if r := t.Truncate(time.Second); !r.Equal(t) {
		return r.Add(time.Second)
	}
	return t
}
