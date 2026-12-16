package api

import (
	"time"

	"ferti/internal/server/model"
	"strings"
	"testing"
)

func TestPreviewRange(t *testing.T) {
	from := "2026-12-10T00:00:00Z"
	for _, c := range []struct{ from, to, bad string }{
		{from, "2026-12-12T00:00:00Z", ""},
		{from, "", ""}, // to defaults to from + 48 h
		{from, from, "from < to"},
		{from, "2026-12-30T00:00:00Z", "14 days"},
		{"nope", "", "from:"},
	} {
		_, _, err := previewRange(c.from, c.to)
		if (c.bad == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.bad)) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestResolveRepeat(t *testing.T) {
	s6 := time.Date(0, 1, 1, 6, 0, 0, 0, time.UTC)
	e := func(v string) *string { return &v }
	for _, c := range []struct {
		runs int
		end  *string
		bad  string
	}{
		{0, nil, ""},
		{1, e("09:00"), ""}, // ignored, stored NULL
		{5, e("16:00"), ""},
		{24, e("06:23"), ""},
		{25, e("16:00"), "1..24"},
		{-1, nil, "1..24"},
		{3, nil, "required"},
		{3, e("xx"), "HH:MM"},
		{3, e("06:00"), "after"},
		{3, e("05:00"), "after"},
		{5, e("06:03"), "1 minute"},
	} {
		sc := model.Schedule{Runs: c.runs, EndTime: c.end}
		end, runs, err := resolveRepeat(&sc, s6)
		if (c.bad == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.bad)) {
			t.Errorf("%+v: %v", c, err)
			continue
		}
		if err == nil && ((runs == 1) == end.Valid || (runs == 1) != (sc.EndTime == nil)) {
			t.Errorf("%+v: runs %d end %+v sc.EndTime %v", c, runs, end, sc.EndTime)
		}
	}
}
