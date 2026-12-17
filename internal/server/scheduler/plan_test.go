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
		defs   []Def
		fixed  []Busy
		starts []time.Time // first-day placements, in plan order
		confl  []string
	}{
		{
			name:   "different clusters run at the same time",
			defs:   []Def{def(1, 1, 1, six, dur), def(2, 2, 1, six, dur), def(3, 3, 1, six, dur)},
			starts: []time.Time{at(6, 0, 0), at(6, 0, 0), at(6, 0, 0)},
			confl:  []string{"", "", ""},
		},
		{
			name:   "same cluster is serialized",
			defs:   []Def{def(1, 1, 1, six, dur), def(2, 1, 2, six, dur), def(3, 1, 3, six, dur)},
			starts: []time.Time{at(6, 0, 0), at(6, 1, 53), at(6, 3, 46)},
			confl:  []string{"", ConflictCluster, ConflictCluster},
		},
		{
			name:   "a running job on the cluster pushes its occurrence back",
			defs:   []Def{def(1, 1, 1, six, dur)},
			fixed:  []Busy{{JobID: "manual", ClusterID: 1, Start: at(5, 59, 0), End: at(6, 0, 30).Add(400 * time.Millisecond)}},
			starts: []time.Time{at(6, 0, 31)},
			confl:  []string{ConflictCluster},
		},
		{
			name:   "a job ending exactly at the planned time does not overlap",
			defs:   []Def{def(1, 1, 1, six, dur)},
			fixed:  []Busy{{JobID: "x", ClusterID: 1, Start: at(5, 50, 0), End: at(6, 0, 0)}},
			starts: []time.Time{at(6, 0, 0)},
			confl:  []string{""},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := Input{From: now, To: now.Add(48 * time.Hour), Loc: hcm, Defs: c.defs, Fixed: c.fixed}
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
	a := Plan(Input{From: now, To: now.Add(48 * time.Hour), Loc: hcm, Defs: defs})
	b := Plan(Input{From: now.Add(30 * time.Minute), To: now.Add(48*time.Hour + 30*time.Minute), Loc: hcm, Defs: defs})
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

func TestRunStarts(t *testing.T) {
	h := time.Hour
	for _, c := range []struct {
		start, end time.Duration
		runs       int
		want       []time.Duration
	}{
		{6 * h, 16 * h, 5, []time.Duration{6 * h, 8*h + 30*time.Minute, 11 * h, 13*h + 30*time.Minute, 16 * h}},
		{6 * h, 0, 1, []time.Duration{6 * h}},
		{6 * h, 7 * h, 4, []time.Duration{6 * h, 6*h + 20*time.Minute, 6*h + 40*time.Minute, 7 * h}},
	} {
		if got := RunStarts(c.start, c.end, c.runs); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v-%v x%d: got %v", c.start, c.end, c.runs, got)
		}
	}
}

func TestRepeatingOccurrences(t *testing.T) {
	now := time.Date(2026, 12, 10, 5, 0, 0, 0, hcm)
	d := def(1, 1, 1, 6*time.Hour, 113*time.Second)
	d.EndTime, d.Runs = 16*time.Hour, 5
	got := Plan(Input{From: now, To: now.Add(24 * time.Hour), Loc: hcm, Defs: []Def{d}})
	if len(got) != 5 {
		t.Fatalf("got %d placements", len(got))
	}
	ids := map[string]bool{}
	for i, want := range []string{"06:00", "08:30", "11:00", "13:30", "16:00"} {
		if g := got[i].Start.In(hcm).Format("15:04"); g != want {
			t.Errorf("run %d at %s, want %s", i, g, want)
		}
		ids[got[i].JobID] = true
	}
	if len(ids) != 5 {
		t.Error("job ids not unique")
	}
	// an "all greenhouses" schedule is one def per greenhouse: they share the pump, back to back,
	// and waiting for a sibling is not a conflict; another schedule in the way still is
	d2 := d
	d2.GreenhouseNo, d2.GreenhouseID, d2.Runs, d2.EndTime = 2, 12, 1, 0
	d.Runs, d.EndTime = 1, 0
	p := Plan(Input{From: now, To: now.Add(24 * time.Hour), Loc: hcm, Defs: []Def{d, d2}})
	if len(p) != 2 || p[1].Conflict != "" || !p[1].Start.Equal(p[0].Start.Add(113*time.Second)) {
		t.Errorf("%+v", p)
	}
	d3 := d2
	d3.ScheduleID, d3.GreenhouseNo, d3.GreenhouseID = d.ScheduleID+1, 3, 13
	p = Plan(Input{From: now, To: now.Add(24 * time.Hour), Loc: hcm, Defs: []Def{d, d2, d3}})
	if len(p) != 3 || p[2].Conflict != ConflictCluster || !p[2].Start.Equal(p[0].Start.Add(2*113*time.Second)) {
		t.Errorf("%+v", p)
	}
}
