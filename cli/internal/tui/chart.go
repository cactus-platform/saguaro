package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/NimbleMarkets/ntcharts/v2/canvas"
	"github.com/NimbleMarkets/ntcharts/v2/linechart"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

type point struct {
	at time.Time
	v  float64
}

// line is one curve. Where points are further apart than step, it has a gap:
// nothing was measured there, which is not zero.
type line struct {
	name   string
	points []point
	style  int
	step   time.Duration
}

// graph is a chart over time.
type graph struct {
	w, h     int
	from, to time.Time
	lines    []line
	marks    []time.Time          // of deployments
	unit     func(float64) string // nil draws no axes
	none     string               // why there may be no data
}

func (a *app) chart(g graph) string {
	most, any := 0.0, false
	for _, l := range g.lines {
		for _, p := range l.points {
			most, any = max(most, p.v), true
		}
	}
	if !any {
		return "\n" + a.st.dim.Render(wrap(cmpOr(g.none, "no data in this time"), g.w))
	}
	if most == 0 {
		most = 1
	}
	x := func(t time.Time) float64 { return float64(t.Unix() - g.from.Unix()) }
	steps := []int{0, 0}
	if g.unit != nil {
		steps = []int{max(g.w/4, 8), max((g.h-2)/2, 1)}
	}
	span := g.to.Sub(g.from)
	c := linechart.New(g.w, g.h, 0, x(g.to), 0, most, linechart.WithXYSteps(steps[0], steps[1]),
		linechart.WithXLabelFormatter(func(_ int, v float64) string {
			t := g.from.Add(time.Duration(v) * time.Second).Local()
			if span > 48*time.Hour {
				return t.Format("Jan 2")
			}
			return t.Format("15:04")
		}),
		linechart.WithYLabelFormatter(func(_ int, v float64) string {
			if g.unit == nil {
				return ""
			}
			return g.unit(v)
		}))
	c.AxisStyle, c.LabelStyle = a.st.dim, a.st.dim
	if g.unit != nil {
		c.DrawXYAxisAndLabel()
	}
	for _, m := range g.marks {
		if m.Before(g.from) || m.After(g.to) {
			continue
		}
		rows := max(c.GraphHeight(), 1)
		for i := 0; i < rows; i += 2 {
			c.DrawRuneWithStyle(canvas.Float64Point{X: x(m), Y: most * (float64(i) + 0.5) / float64(rows)}, '¦', a.st.warn)
		}
	}
	for _, l := range g.lines {
		style := a.st.lines[l.style%len(a.st.lines)]
		for i, p := range l.points {
			at := canvas.Float64Point{X: min(max(x(p.at), 0), x(g.to)), Y: p.v}
			to := at
			if i+1 < len(l.points) {
				if next := l.points[i+1]; next.at.Sub(p.at) <= l.step*3/2 {
					to = canvas.Float64Point{X: min(max(x(next.at), 0), x(g.to)), Y: next.v}
				}
			}
			c.DrawBrailleLineWithStyle(at, to, style)
		}
	}
	return strings.TrimRight(c.View(), "\n")
}

// What a line can show of the calls.
func calls(s cactus.Stat) float64 { return float64(s.Calls) }
func errs(s cactus.Stat) float64  { return float64(s.Errors) }
func cold(s cactus.Stat) float64  { return float64(s.Cold) }
func p50(s cactus.Stat) float64   { return s.P50 }
func p95(s cactus.Stat) float64   { return s.P95 }

func (a *app) lineOf(series []cactus.Stat, style int, of func(cactus.Stat) float64) line {
	l := line{style: style, step: 2 * time.Minute}
	for _, s := range series {
		if s.Time != nil {
			l.points = append(l.points, point{*s.Time, of(s)})
		}
	}
	return l
}

// merge makes one series of those of several functions. Times cannot be added up:
// they are those of the slowest one.
func merge(series []cactus.Stat) []cactus.Stat {
	var out []cactus.Stat
	at := map[int64]int{}
	for _, s := range series {
		if s.Time == nil {
			continue
		}
		i, ok := at[s.Time.Unix()]
		if !ok {
			at[s.Time.Unix()] = len(out)
			out = append(out, s)
			continue
		}
		o := &out[i]
		o.Calls, o.Errors, o.Cold = o.Calls+s.Calls, o.Errors+s.Errors, o.Cold+s.Cold
		o.P50, o.P95 = math.Max(o.P50, s.P50), math.Max(o.P95, s.P95)
	}
	return out
}

func number(v float64) string {
	if v != math.Trunc(v) && v < 10 {
		return fmt.Sprintf("%.1f", v)
	}
	return count(uint64(v))
}
