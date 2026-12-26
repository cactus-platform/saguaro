package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

type period struct {
	name       string
	long, step time.Duration
}

var periods = []period{
	{"15m", 15 * time.Minute, time.Minute}, {"1h", time.Hour, 2 * time.Minute}, {"6h", 6 * time.Hour, 10 * time.Minute},
	{"24h", 24 * time.Hour, 30 * time.Minute}, {"7d", 7 * 24 * time.Hour, 4 * time.Hour},
}

func (p period) since() string { return p.long.String() }

type graphsData struct {
	Series []cactus.Stat
	Usage  []cactus.Usage
	Marks  []cactus.Deployment
}

// graphsPage draws the numbers of an environment, or of one function.
type graphsPage struct {
	base
	name     string
	function string
	fixed    bool
	period   int
	top      int // the first row of graphs shown
}

// newMetrics is the tab of a project, with the calls next to the graphs, or that
// of a function.
func (a *app) newMetrics(function string) page {
	g := &graphsPage{base: base{app: a}, name: "Metrics", function: function, fixed: function != "", period: 1}
	if function != "" {
		return g
	}
	g.name = "Graphs"
	return &parted{base: base{app: a}, name: "Metrics", parts: []page{g, a.newCalls("")}}
}

func (p *graphsPage) title() string        { return p.name }
func (p *graphsPage) every() time.Duration { return 5 * time.Second }

func (p *graphsPage) read() func(context.Context) (any, error) {
	cl, id, env, function, per := p.cl, p.project.ID, p.env, p.function, periods[p.period]
	return func(ctx context.Context) (any, error) {
		past := cactus.Past{Project: id, Environment: env, Function: function, Since: per.since()}
		series := past
		series.Step = per.step.String()
		var d graphsData
		var err error
		if d.Series, err = cl.Stats(ctx, series); err != nil {
			return nil, err
		}
		past.Limit = 1000
		if d.Usage, err = cl.Usage(ctx, past); err != nil {
			return nil, err
		}
		if list, err := cl.Deployments(ctx, id, env, 50, 0); err == nil { // only marks
			for _, x := range list {
				if x.Status == "ready" && x.FinishedAt != nil {
					d.Marks = append(d.Marks, x)
				}
			}
		}
		return d, nil
	}
}

func (p *graphsPage) update(m tea.Msg) (tea.Cmd, bool) {
	by := 0
	switch m := m.(type) {
	case tea.KeyPressMsg:
		switch m.String() {
		case "up", "k":
			by = -1
		case "down", "j":
			by = 1
		default:
			return nil, false
		}
	case tea.MouseWheelMsg:
		by = 1
		if m.Button == tea.MouseWheelUp {
			by = -1
		}
	default:
		return nil, false
	}
	p.top = max(p.top+by, 0)
	return nil, true
}

// perInstance adds up what the instances used at a time.
func perInstance(usage []cactus.Usage, step time.Duration, of func(cactus.Usage) float64) (out []point) {
	type key struct {
		at       int64
		instance string
	}
	sums, n := map[key]float64{}, map[key]int{}
	for _, u := range usage {
		k := key{u.Time.Truncate(step).Unix(), u.Instance}
		sums[k] += of(u)
		n[k]++
	}
	total := map[int64]float64{}
	for k, v := range sums {
		total[k.at] += v / float64(n[k])
	}
	for at, v := range total {
		out = append(out, point{time.Unix(at, 0), v})
	}
	slices.SortFunc(out, func(a, b point) int { return a.at.Compare(b.at) })
	return out
}

func (p *graphsPage) view(w, h int) string {
	d, per := p.last.(graphsData), periods[p.period]
	to := p.now()
	from := to.Add(-per.long)
	var marks []time.Time
	for _, m := range d.Marks {
		marks = append(marks, *m.FinishedAt)
	}
	series := merge(d.Series)
	of := func(style int, get func(cactus.Stat) float64) line {
		l := p.lineOf(series, style, get)
		l.step = per.step
		return l
	}
	slowest := ""
	if p.function == "" {
		slowest = ", slowest function"
	}
	use := func(get func(cactus.Usage) float64) line {
		return line{points: perInstance(d.Usage, per.step, get), step: per.step, style: 2}
	}
	every := " in " + strings.TrimSuffix(per.step.String(), "0s")
	panels := []struct {
		title string
		unit  func(float64) string
		lines []line
	}{
		{"Calls" + every, number, []line{of(0, calls)}},
		{"Errors" + every, number, []line{of(1, errs)}},
		{"p95 and p50" + slowest, micros, []line{of(1, p95), of(0, p50)}},
		{"Cold starts" + every, number, []line{of(2, cold)}},
		{"CPU, % of one core", number, []line{use(func(u cactus.Usage) float64 { return u.CPU })}},
		{"Memory", func(v float64) string { return output.Bytes(int64(v)) }, []line{use(func(u cactus.Usage) float64 { return float64(u.Memory) })}},
	}
	columns := 2
	if w >= sideFrom {
		columns = 3
	}
	rows := (len(panels) + columns - 1) / columns
	fits := min(max((h-1)/9, 1), rows)
	p.top = min(p.top, rows-fits)
	cw, ch := w/columns, (h-1)/fits
	head := cmpOr(clean(p.function), "all functions") + ", last " + per.name
	if len(marks) > 0 {
		head += p.st.warn.Render("   ¦ a deployment")
	}
	hint := ""
	if fits < rows {
		hint = "down for more"
	}
	out := []string{ends(p.st.dim.Render(head), p.st.dim.Render(hint), w)}
	for r := p.top; r < p.top+fits; r++ {
		var cells []string
		for c := r * columns; c < min((r+1)*columns, len(panels)); c++ {
			g := graph{w: cw - 2, h: ch - 1, from: from, to: to, lines: panels[c].lines, marks: marks, unit: panels[c].unit}
			if c >= 4 {
				g.none = "nothing was measured: the setting telemetry.usage_every says how often, and 0s never does"
			}
			cells = append(cells, lipgloss.NewStyle().MarginRight(1).Render(frame(p.st.strong.Render(panels[c].title)+"\n"+p.chart(g), cw-1, ch)))
		}
		out = append(out, lipgloss.JoinHorizontal(lipgloss.Top, cells...))
	}
	return strings.Join(out, "\n")
}

func (p *graphsPage) actions() []action {
	to := func(i int) func() tea.Cmd {
		return func() tea.Cmd { p.period, p.have, p.loading = i, false, false; return p.show() }
	}
	shorter, longer := "", ""
	if p.period == 0 {
		shorter = "this is the shortest time"
	}
	if p.period == len(periods)-1 {
		longer = "this is the longest time"
	}
	acts := []action{
		{key: "-", name: "shorter", off: shorter, run: to(p.period - 1)},
		{key: "+", name: "longer", off: longer, run: to(p.period + 1)},
	}
	if !p.fixed {
		acts = append(acts, action{key: "f", name: "function", run: func() tea.Cmd {
			return p.pickFunction(p.function, func(name string) tea.Cmd { p.function, p.have = name, false; return p.show() })
		}})
	}
	return acts
}

// callsPage lists past calls.
type callsPage struct {
	listPage
	function string
	fixed    bool
	outcome  string
}

func (a *app) newCalls(function string) page {
	head := []string{"TIME", "FUNCTION", "STATUS", "START", "TOOK", "ROUTE", "WHY"}
	return &callsPage{listPage{base{app: a}, a.newList("No call in the last 24 hours.", head...)}, function, function != "", ""}
}

func (p *callsPage) title() string        { return "Calls" }
func (p *callsPage) every() time.Duration { return 2 * time.Second }
func (p *callsPage) read() func(context.Context) (any, error) {
	cl := p.cl
	past := cactus.Past{Project: p.project.ID, Environment: p.env, Function: p.function, Outcome: p.outcome, Since: "24h", Limit: 200}
	return func(ctx context.Context) (any, error) { return cl.Calls(ctx, past) }
}

func (p *callsPage) take(v any) {
	p.rows = nil
	for _, c := range v.([]cactus.Call) {
		p.rows = append(p.rows, row{id: c.Invocation, open: func() tea.Cmd { return p.openTrace(c.Invocation) }, cells: []string{
			c.Time.Local().Format("15:04:05.000"), clean(c.Function), p.status(c.Status), clean(c.Start), micros(float64(c.Total)), clean(strings.TrimSpace(c.Method + " " + c.Route)), clean(whyCall(c))}})
	}
}

func whyCall(c cactus.Call) string {
	s := c.ErrorCode
	if c.Failed != "" {
		s = strings.TrimSpace(s + " at " + c.Failed)
	}
	return cmpOr(s, c.Why)
}

func (a *app) status(n int) string {
	s := fmt.Sprint(n)
	switch {
	case n >= 500:
		return a.st.bad.Render(s)
	case n >= 400:
		return a.st.warn.Render(s)
	}
	return s
}

func (p *callsPage) actions() []action {
	r, ok := p.current()
	acts := []action{
		{key: "enter", name: "trace", off: waiting(ok, "call"), run: func() tea.Cmd { return p.openTrace(r.id) }},
		{key: "o", name: cmpOr(p.outcome, "all") + " calls", run: func() tea.Cmd {
			var items []item
			for _, o := range []string{"", "error", "refused", "slow", "cold"} {
				items = append(items, item{name: cmpOr(o, "all"), run: func() tea.Cmd { p.outcome, p.have = o, false; return p.show() }})
			}
			p.choose("Which calls?", items)
			return nil
		}},
	}
	if !p.fixed {
		acts = append(acts, action{key: "f", name: "function", run: func() tea.Cmd {
			return p.pickFunction(p.function, func(name string) tea.Cmd { p.function, p.have = name, false; return p.show() })
		}})
	}
	return append(acts, p.search())
}

// openTrace shows what happened in a call, and in those it made.
func (a *app) openTrace(invocation string) tea.Cmd {
	short := invocation
	if len(short) > 8 {
		short = short[len(short)-8:]
	}
	return a.open("call "+short, &tracePage{base: base{app: a}, invocation: invocation}, &xrayPage{base: base{app: a}, invocation: invocation})
}

type traceData struct {
	Call  *cactus.Call
	Spans []cactus.Span
}

type tracePage struct {
	base
	invocation string
	at         int
}

func (p *tracePage) title() string        { return "Trace" }
func (p *tracePage) every() time.Duration { return 0 }
func (p *tracePage) read() func(context.Context) (any, error) {
	cl, id, project := p.cl, p.invocation, p.project.ID
	return func(ctx context.Context) (any, error) {
		var d traceData
		if list, err := cl.Calls(ctx, cactus.Past{Project: project, Invocation: id, Limit: 1}); err != nil {
			return nil, err
		} else if len(list) > 0 {
			d.Call = &list[0]
		}
		spans, err := cl.Trace(ctx, id)
		if err != nil && d.Call == nil {
			return nil, err
		}
		d.Spans = spans
		return d, nil
	}
}

// branch is a span and how deep it is.
type branch struct {
	cactus.Span
	depth int
}

// tree puts the spans below those that caused them.
func tree(spans []cactus.Span) (out []branch) {
	known := map[string]bool{}
	for _, s := range spans {
		if s.ID != "" {
			known[s.ID] = true
		}
	}
	children := map[string][]cactus.Span{}
	for _, s := range spans {
		parent := s.Parent
		if !known[parent] || parent == s.ID { // its parent may not be seen, or not be written yet
			parent = ""
		}
		children[parent] = append(children[parent], s)
	}
	var add func(parent string, depth int)
	add = func(parent string, depth int) {
		for _, s := range children[parent] {
			if len(out) > len(spans) {
				return
			}
			out = append(out, branch{s, depth})
			if s.ID != "" {
				add(s.ID, depth+1)
			}
		}
	}
	add("", 0)
	return out
}

func (p *tracePage) rows() []branch {
	d, _ := p.last.(traceData)
	return tree(d.Spans)
}

func (p *tracePage) update(m tea.Msg) (tea.Cmd, bool) {
	k, ok := m.(tea.KeyPressMsg)
	if !ok {
		return nil, false
	}
	switch k.String() {
	case "up", "k":
		p.at = max(p.at-1, 0)
	case "down", "j":
		p.at = min(p.at+1, max(len(p.rows())-1, 0))
	default:
		return nil, false
	}
	return nil, true
}

func (p *tracePage) view(w, h int) string {
	d := p.last.(traceData)
	top := ""
	if c := d.Call; c != nil {
		top = p.facts(w, "call", clean(c.Function+" in "+c.Environment+", "+strings.TrimSpace(c.Method+" "+c.Route)), "when", c.Time.Local().Format("2006-01-02 15:04:05.000"),
			"result", fmt.Sprintf("%s in %s", p.status(c.Status), micros(float64(c.Total))), "why", clean(whyCall(*c)), "start", clean(c.Start), "used", used(*c), "id", c.Invocation) + "\n\n"
	}
	rows := p.rows()
	if len(rows) == 0 {
		return top + p.st.dim.Render(wrap("This call has no trace. The setting telemetry.traces_sample says how many are kept, besides those of failed and slow calls. With 0%, the default, none is kept at all.", w))
	}
	return top + p.waterfall(rows, w, h-lipgloss.Height(top), p.at)
}

func used(c cactus.Call) string {
	if c.CPU == 0 && c.Memory == 0 {
		return ""
	}
	return fmt.Sprintf("%s of CPU, %s of memory", micros(float64(c.CPU)), output.Bytes(c.Memory))
}

// waterfall draws when each step began and how long it took.
func (a *app) waterfall(rows []branch, w, h, at int) string {
	begin, end := rows[0].Time, rows[0].Time
	name := 0
	for _, r := range rows {
		if r.Time.Before(begin) {
			begin = r.Time
		}
		if e := r.Time.Add(time.Duration(r.Took) * time.Microsecond); e.After(end) {
			end = e
		}
		name = max(name, 2+r.depth*2+len(r.Name))
	}
	name = min(name, w/3)
	whole := max(end.Sub(begin), time.Microsecond)
	bar := w - name - 14
	place := func(d time.Duration) int { return int(float64(bar) * float64(d) / float64(whole)) }
	from := max(min(at-h/2, len(rows)-h), 0)
	var out []string
	for i := from; i < min(len(rows), from+h); i++ {
		r := rows[i]
		start := min(place(r.Time.Sub(begin)), bar-1)
		long := min(max(place(time.Duration(r.Took)*time.Microsecond), 1), bar-start)
		style := a.st.accent
		if r.Name != r.Function { // a step of Cactus, not a call
			style = a.st.dim
		}
		if r.Error != "" {
			style = a.st.bad
		}
		label := frame(strings.Repeat("  ", r.depth+1)+clean(r.Name), name, 1)
		if i == at {
			label = a.st.pick.Render(">" + label[1:])
		}
		s := label + " " + strings.Repeat(" ", start) + style.Render(strings.Repeat("█", long)) + strings.Repeat(" ", bar-start-long) + " " + micros(float64(r.Took))
		if r.Error != "" {
			s += " " + a.st.bad.Render("!")
		}
		out = append(out, s)
	}
	if at < len(rows) && rows[at].Error != "" && len(out) < h {
		out = append(out, a.st.bad.Render("! "+clean(rows[at].Error)))
	}
	return strings.Join(out, "\n")
}

func (p *tracePage) actions() []action {
	return []action{{key: "x", name: "X-ray", run: func() tea.Cmd { return p.tab(1) }}}
}

// xrayPage is everything about a debug call.
type xrayPage struct {
	base
	invocation string
	pane       int
}

func (p *xrayPage) title() string { return "X-ray" }
func (p *xrayPage) read() func(context.Context) (any, error) {
	cl, id := p.cl, p.invocation
	return func(ctx context.Context) (any, error) {
		x, err := cl.Xray(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("%s. Only calls that asked for one have an X-ray, for as long as telemetry.debug_keep says", strings.TrimSuffix(p.explain(err), "."))
		}
		return x, nil
	}
}

func (p *xrayPage) update(m tea.Msg) (tea.Cmd, bool) {
	k, ok := m.(tea.KeyPressMsg)
	if !ok {
		return nil, false
	}
	switch k.String() {
	case "up", "k":
		p.pane--
	case "down", "j":
		p.pane++
	case "pgup":
		p.pane -= 15
	case "pgdown":
		p.pane += 15
	default:
		return nil, false
	}
	return nil, true
}

func (p *xrayPage) view(w, h int) string {
	lines := strings.Split(p.xray(p.last.(*cactus.Xray), w), "\n")
	p.pane = max(min(p.pane, len(lines)-h), 0)
	return strings.Join(lines[p.pane:min(len(lines), p.pane+h)], "\n")
}

func (a *app) xray(x *cactus.Xray, w int) string {
	s := a.facts(w, "call", clean(x.Function+" in "+x.Environment), "result", fmt.Sprintf("%s in %s", a.status(x.Status), micros(float64(x.Total))),
		"access", clean(x.Decision), "start", clean(strings.TrimSpace(x.Start+" "+x.Why)), "used", used(x.Call)) + "\n"
	for _, st := range x.Steps {
		name := clean(st.Stage)
		if st.Part {
			name = "  " + name
		}
		s += "\n  " + pad(name, 16) + pad(micros(float64(st.Took)), 10) + a.st.dim.Render("at "+micros(float64(st.At)))
	}
	if x.Error != "" {
		s += "\n\n" + a.st.bad.Render(wrap(output.Clean(x.Error), w))
	}
	if x.Stack != "" {
		s += "\n" + a.st.dim.Render(wrap(strings.TrimSpace(output.Clean(x.Stack)), w))
	}
	if len(x.Logs) > 0 {
		s += "\n\n" + a.st.title.Render("Logs")
		for _, l := range x.Logs {
			s += "\n" + a.line(l, w)
		}
	}
	var code any
	if json.Unmarshal(x.Code, &code) == nil && code != nil {
		if b, err := json.MarshalIndent(code, "", "  "); err == nil {
			s += "\n\n" + a.st.title.Render("Code") + "\n" + wrap(output.Clean(string(b)), w)
		}
	}
	for _, c := range x.Calls {
		s += "\n\n" + a.st.title.Render("It called "+clean(c.Function)) + "\n" + a.xray(c, w)
	}
	return s
}
