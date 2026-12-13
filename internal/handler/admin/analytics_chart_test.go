package admin

import (
	"strconv"
	"strings"
	"testing"
)

func TestNiceCeil(t *testing.T) {
	cases := map[int64]int64{1: 4, 4: 4, 5: 8, 7: 8, 13: 20, 99: 100, 150: 200, 1001: 2000}
	for in, want := range cases {
		got := niceCeil(in)
		if got != want {
			t.Errorf("niceCeil(%d) = %d, want %d", in, got, want)
		}
		if got%chartYTicks != 0 {
			t.Errorf("niceCeil(%d) = %d leaves fractional gridlines", in, got)
		}
	}
}

func TestBuildLineChartEmptyWithoutViews(t *testing.T) {
	c := buildLineChart("x", []string{"2026-12-01", "2026-12-02"}, []string{"a", "b"},
		[]chartSeries{{Name: "PV", Values: []int64{0, 0}}})
	if !c.Empty {
		t.Error("a window without views should render the empty hint, not a flat line")
	}
}

func TestBuildLineChartLayout(t *testing.T) {
	days := []string{"2026-12-01", "2026-12-02", "2026-12-03"}
	c := buildLineChart("x", days, []string{"t1", "t2", "t3"}, []chartSeries{
		{Name: "PV", Values: []int64{0, 10, 20}},
		{Name: "UV", Values: []int64{0, 5, 19}},
	})
	if c.Empty || len(c.Lines) != 2 || len(c.Bands) != 3 {
		t.Fatalf("chart = %+v", c)
	}
	if got := c.Lines[0].Points; got != "44.0,192.0 354.0,102.0 664.0,12.0" {
		t.Errorf("PV points = %q", got)
	}
	if c.Lines[0].Class != "s1" || c.Lines[1].Class != "s2" {
		t.Errorf("series classes = %s, %s; want s1, s2 in order", c.Lines[0].Class, c.Lines[1].Class)
	}
	if c.Bands[1].Title != "t2" {
		t.Errorf("band title = %q, want t2", c.Bands[1].Title)
	}
	if last := c.XTicks[len(c.XTicks)-1]; last.Label != "12-03" || last.X != "664.0" {
		t.Errorf("last x label = %+v, want 12-03 at the right edge", last)
	}
	// 20 and 19 end 4.5 units apart; the labels must still clear each other.
	if gap := parseF(t, c.Lines[1].EndY) - parseF(t, c.Lines[0].EndY); gap < chartLabelSpace-0.01 {
		t.Errorf("end labels %.1f apart, want at least %d", gap, chartLabelSpace)
	}
}

func TestBuildLineChartSingleDay(t *testing.T) {
	c := buildLineChart("x", []string{"2026-12-01"}, []string{"t"}, []chartSeries{{Name: "PV", Values: []int64{3}}})
	if c.Empty || !strings.HasPrefix(c.Lines[0].Points, "354.0,") {
		t.Errorf("single day chart = %+v, want one centred point", c.Lines)
	}
}

func parseF(t *testing.T, s string) float64 {
	t.Helper()
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatal(err)
	}
	return f
}
