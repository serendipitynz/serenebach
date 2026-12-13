package admin

import (
	"math"
	"strconv"
	"strings"
)

// The dashboard's line charts are drawn as inline SVG on the server, so
// they need no chart library and no script: the hover readout is a native
// <title> on a full-height band per day.

const (
	chartWidth      = 720
	chartHeight     = 220
	chartLeft       = 44
	chartRight      = 664
	chartTop        = 12
	chartBottom     = 192
	chartXLabels    = 6
	chartYTicks     = 4
	chartLabelSpace = 12
)

type chartSeries struct {
	Name   string
	Values []int64
}

type chartTick struct {
	X, Y  string
	Label string
}

type chartLine struct {
	Name   string
	Class  string
	Points string
	EndX   string
	EndY   string
}

type chartBand struct {
	X, Width string
	Title    string
}

type lineChart struct {
	Width, Height int
	Left, Right   int
	Top, Bottom   int
	PlotHeight    int
	Label         string
	Lines         []chartLine
	YTicks        []chartTick
	XTicks        []chartTick
	Bands         []chartBand
	Empty         bool
}

// buildLineChart lays out series over days (YYYY-MM-DD, evenly spaced). titles
// holds the hover text per day. All series share one y axis, so callers pass
// only measures of the same unit.
func buildLineChart(label string, days, titles []string, series []chartSeries) lineChart {
	c := lineChart{
		Width: chartWidth, Height: chartHeight,
		Left: chartLeft, Right: chartRight, Top: chartTop, Bottom: chartBottom,
		PlotHeight: chartBottom - chartTop,
		Label:      label,
	}
	maxV := int64(0)
	for _, s := range series {
		for _, v := range s.Values {
			maxV = max(maxV, v)
		}
	}
	if len(days) == 0 || maxV == 0 {
		c.Empty = true
		return c
	}
	top := niceCeil(maxV)
	step := xStep(len(days))
	x := func(i int) float64 {
		if len(days) == 1 {
			return (chartLeft + chartRight) / 2
		}
		return chartLeft + float64(i)*step
	}
	y := func(v int64) float64 {
		return chartBottom - float64(v)/float64(top)*(chartBottom-chartTop)
	}

	for i := 0; i <= chartYTicks; i++ {
		v := top * int64(i) / chartYTicks
		c.YTicks = append(c.YTicks, chartTick{Y: fmtCoord(y(v)), Label: strconv.FormatInt(v, 10)})
	}
	// Counted back from the last day, so today always carries a label.
	every := (len(days) + chartXLabels - 1) / chartXLabels
	for i := (len(days) - 1) % every; i < len(days); i += every {
		c.XTicks = append(c.XTicks, chartTick{X: fmtCoord(x(i)), Label: shortDay(days[i])})
	}

	ends := make([]float64, len(series))
	for si, s := range series {
		pts := make([]string, 0, len(s.Values))
		for i, v := range s.Values {
			pts = append(pts, fmtCoord(x(i))+","+fmtCoord(y(v)))
		}
		last := len(s.Values) - 1
		ends[si] = y(s.Values[last])
		c.Lines = append(c.Lines, chartLine{
			Name: s.Name, Class: "s" + strconv.Itoa(si+1),
			Points: strings.Join(pts, " "), EndX: fmtCoord(x(last) + 6),
		})
	}
	separateLabels(ends)
	for i := range c.Lines {
		c.Lines[i].EndY = fmtCoord(ends[i])
	}

	bandW := step
	if len(days) == 1 {
		bandW = chartRight - chartLeft
	}
	for i := range days {
		c.Bands = append(c.Bands, chartBand{
			X: fmtCoord(x(i) - bandW/2), Width: fmtCoord(bandW), Title: titles[i],
		})
	}
	return c
}

func xStep(n int) float64 {
	if n <= 1 {
		return 0
	}
	return float64(chartRight-chartLeft) / float64(n-1)
}

// separateLabels pushes end-of-line labels apart so two lines ending at
// nearly the same value do not print their names over each other.
func separateLabels(ys []float64) {
	if len(ys) != 2 {
		return
	}
	if gap := math.Abs(ys[0] - ys[1]); gap < chartLabelSpace {
		shift := (chartLabelSpace - gap) / 2
		if ys[0] <= ys[1] {
			ys[0], ys[1] = ys[0]-shift, ys[1]+shift
		} else {
			ys[0], ys[1] = ys[0]+shift, ys[1]-shift
		}
	}
}

// niceCeil rounds v up to 1, 2 or 5 times a power of ten, with a floor that
// keeps every one of the chartYTicks gridlines on a whole number.
func niceCeil(v int64) int64 {
	if v <= chartYTicks {
		return chartYTicks
	}
	mag := int64(1)
	for mag*10 <= v {
		mag *= 10
	}
	for _, m := range []int64{1, 2, 5, 10} {
		if c := m * mag; c >= v && c%chartYTicks == 0 {
			return c
		}
	}
	return ((v + chartYTicks - 1) / chartYTicks) * chartYTicks
}

func shortDay(day string) string {
	if len(day) == len("2006-01-02") {
		return day[5:]
	}
	return day
}

func fmtCoord(f float64) string {
	return strconv.FormatFloat(f, 'f', 1, 64)
}
