package scheduler

import (
	"reflect"
	"testing"
	"time"

	"ferti/pkg/protocol"
)

var hcm, _ = time.LoadLocation("Asia/Ho_Chi_Minh")

func def(sched, cluster int64, gh int, at time.Duration, dur time.Duration) Def {
	return Def{ScheduleID: sched, ClusterID: cluster, GreenhouseID: cluster*10 + int64(gh), RecipeID: 3, GreenhouseNo: gh,
		StartTime: at, Days: []int{1, 2, 3, 4, 5, 6, 7}, Duration: dur}
}

func TestEstimateDuration(t *testing.T) {
	// demo recipe 5/40/15 + t_valve 3 + t_rise 10 + t_stop 10 + 30 s margin
	if d := EstimateDuration(5, 40, 15, protocol.Thresholds{}); d != 113*time.Second {
		t.Fatal(d)
	}
}

func TestPlanTable(t *testing.T) {
	now := time.Date(2026, 12, 10, 5, 0, 0, 0, hcm)
	six := 6 * time.Hour
	dur := 113 * time.Second
	at := func(h, m, s int) time.Time { return time.Date(2026, 12, 10, h, m, s, 0, hcm) }
	cases := []struct {
		name   string
		max    int
		defs   []Def
		fixed  []Busy
		starts []time.Time // first-day placements, in plan order
		confl  []string
	}{
		{
			name:   "limit 2 across 3 clusters shifts the third",
			max:    2,
			defs:   []Def{def(1, 1, 1, six, dur), def(2, 2, 1, six, dur), def(3, 3, 1, six, dur)},
			starts: []time.Time{at(6, 0, 0), at(6, 0, 0), at(6, 1, 53)},
			confl:  []string{"", "", ConflictPumpLimit},
		},
		{
			name:   "same cluster is serialized even under the pump limit",
			max:    5,
			defs:   []Def{def(1, 1, 1, six, dur), def(2, 1, 2, six, dur)},
			starts: []time.Time{at(6, 0, 0), at(6, 1, 53)},
			confl:  []string{"", ConflictCluster},
		},
		{
			name:   "limit 1 chains three jobs",
			max:    1,
			defs:   []Def{def(1, 1, 1, six, dur), def(2, 2, 1, six, dur), def(3, 3, 1, six, dur)},
			starts: []time.Time{at(6, 0, 0), at(6, 1, 53), at(6, 3, 46)},
			confl:  []string{"", ConflictPumpLimit, ConflictPumpLimit},
		},
		{
			name:   "a running job on the cluster pushes its occurrence back",
			max:    2,
			defs:   []Def{def(1, 1, 1, six, dur)},
			fixed:  []Busy{{JobID: "manual", ClusterID: 1, Start: at(5, 59, 0), End: at(6, 0, 30).Add(400 * time.Millisecond)}},
			starts: []time.Time{at(6, 0, 31)},
			confl:  []string{ConflictCluster},
		},
		{
			name:   "a job ending exactly at the planned time does not overlap",
			max:    1,
			defs:   []Def{def(1, 2, 1, six, dur)},
			fixed:  []Busy{{JobID: "x", ClusterID: 1, Start: at(5, 50, 0), End: at(6, 0, 0)}},
			starts: []time.Time{at(6, 0, 0)},
			confl:  []string{""},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := Input{From: now, To: now.Add(48 * time.Hour), Loc: hcm, MaxPumps: c.max, Defs: c.defs, Fixed: c.fixed}
			got := Plan(in)
			if len(got) != 2*len(c.defs) {
				t.Fatalf("want %d placements over 48 h, got %d", 2*len(c.defs), len(got))
			}
			for i, want := range c.starts {
				if !got[i].Start.Equal(want) || got[i].Conflict != c.confl[i] || !got[i].Planned.Equal(at(6, 0, 0)) {
					t.Errorf("#%d %s: start %s conflict %q planned %s; want %s %q", i, got[i].JobID,
						got[i].Start.In(hcm).Format(time.TimeOnly), got[i].Conflict, got[i].Planned.In(hcm).Format(time.TimeOnly),
						want.Format(time.TimeOnly), c.confl[i])
				}
			}
			if again := Plan(in); !reflect.DeepEqual(got, again) {
				t.Fatal("planning is not deterministic")
			}
		})
	}
}

func TestOccurrencesTimezoneDaysValidity(t *testing.T) {
	// 23:30 UTC on Dec 9 is 06:30 on Dec 10 in Ho Chi Minh (UTC+7, no DST):
	// today's 06:00 has passed, so the window holds Dec 11 and Dec 12.
	from := time.Date(2026, 12, 9, 23, 30, 0, 0, time.UTC)
	friday := []int{5}
	validTo := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC) // DATE columns arrive as UTC midnight
	d := def(7, 3, 2, 6*time.Hour, time.Minute)
	all := Occurrences(Input{From: from, To: from.Add(48 * time.Hour), Loc: hcm, Defs: []Def{d}})
	if len(all) != 2 || all[0].Planned.UTC() != time.Date(2026, 12, 10, 23, 0, 0, 0, time.UTC) {
		t.Fatalf("daily: %+v", all)
	}
	if all[0].JobID != "j-20261211-0600-c03-g2-s7" {
		t.Fatalf("job id %s", all[0].JobID)
	}

	d.Days = friday
	got := Occurrences(Input{From: from, To: from.Add(48 * time.Hour), Loc: hcm, Defs: []Def{d}})
	if len(got) != 1 || got[0].Planned.In(hcm).Weekday() != time.Friday {
		t.Fatalf("friday only: %+v", got)
	}

	d.Days = []int{1, 2, 3, 4, 5, 6, 7}
	d.ValidTo = &validTo
	got = Occurrences(Input{From: from, To: from.Add(48 * time.Hour), Loc: hcm, Defs: []Def{d}})
	if len(got) != 1 || got[0].Planned.In(hcm).Day() != 11 {
		t.Fatalf("valid_to inclusive: %+v", got)
	}
}

func TestRegenerationKeepsIDs(t *testing.T) {
	now := time.Date(2026, 12, 10, 5, 0, 0, 0, hcm)
	defs := []Def{def(1, 1, 1, 6*time.Hour, time.Minute), def(2, 2, 1, 18*time.Hour, time.Minute)}
	a := Plan(Input{From: now, To: now.Add(48 * time.Hour), Loc: hcm, MaxPumps: 2, Defs: defs})
	b := Plan(Input{From: now.Add(30 * time.Minute), To: now.Add(48*time.Hour + 30*time.Minute), Loc: hcm, MaxPumps: 2, Defs: defs})
	ids := map[string]time.Time{}
	for _, p := range a {
		ids[p.JobID] = p.Start
	}
	for _, p := range b {
		if s, ok := ids[p.JobID]; ok && !s.Equal(p.Start) {
			t.Fatalf("%s moved on regeneration", p.JobID)
		}
	}
	if len(a) != 4 || len(b) != 4 {
		t.Fatalf("got %d and %d", len(a), len(b))
	}
}
