package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// panel is a small view of a tab.
type panel struct {
	title string
	tab   string // that enter opens
	draw  func(w, h int) string
	wide  bool // only when there is room for two columns
}

// panels lays them out, and keeps which one is chosen.
type panels struct {
	base
	on   int
	list func() []panel
}

func (p *panels) title() string        { return "Dashboard" }
func (p *panels) every() time.Duration { return 5 * time.Second }

func (p *panels) shown(w int) []panel {
	return slices.DeleteFunc(p.list(), func(x panel) bool { return x.wide && w < sideFrom })
}

func (p *panels) update(m tea.Msg) (tea.Cmd, bool) {
	n := len(p.shown(p.w - 2))
	switch m := m.(type) {
	case tea.KeyPressMsg:
		switch m.String() {
		case "tab", "down", "j":
			p.on = (p.on + 1) % n
		case "shift+tab", "up", "k":
			p.on = (p.on + n - 1) % n
		default:
			return nil, false
		}
		return nil, true
	case tea.MouseClickMsg:
		for i := range n {
			if p.zones.Get(fmt.Sprintf("panel:%d", i)).InBounds(m) {
				if p.on == i {
					return p.openPanel(), true
				}
				p.on = i
				return nil, true
			}
		}
	}
	return nil, false
}

func (p *panels) openPanel() tea.Cmd {
	return p.tabNamed(p.shown(p.w - 2)[p.on].tab)
}

func (p *panels) view(w, h int) string {
	list := p.shown(w)
	p.on = min(p.on, len(list)-1)
	columns := 1
	if w >= sideFrom {
		columns = 2
	}
	rows := (len(list) + columns - 1) / columns
	var out []string
	for r := range rows {
		high := h / rows
		if r < h%rows {
			high++
		}
		var line []string
		for c := range columns {
			i := r*columns + c
			if i >= len(list) {
				break
			}
			wide := w / columns
			border, title := p.st.panel, p.st.dim.Render(list[i].title)
			if i == p.on {
				border, title = p.st.chosen, p.st.title.Render(list[i].title)
			}
			body := frame(title+"\n"+list[i].draw(wide-4, high-3), wide-4, high-2)
			line = append(line, p.zones.Mark(fmt.Sprintf("panel:%d", i), border.Padding(0, 1).Render(body)))
		}
		out = append(out, lipgloss.JoinHorizontal(lipgloss.Top, line...))
	}
	return strings.Join(out, "\n")
}

// part is something that could be read, or why not.
type part[T any] struct {
	V   T
	Err string
}

func section[T any](wg *sync.WaitGroup, into *part[T], read func() (T, error)) {
	wg.Go(func() {
		v, err := read()
		if err != nil {
			into.Err = ops.Why(err)
			return
		}
		into.V = v
	})
}

type dashData struct {
	Stages      part[stagesData]
	Series      part[[]cactus.Stat]
	Stats       part[[]cactus.Stat]
	Map         part[cactus.Map]
	Deployments part[[]cactus.Deployment]
}

// dashboard is the first page of a project.
type dashboard struct {
	panels
	logs *logsPage // its stream goes on below
	data dashData
}

func (a *app) newDashboard() page {
	p := &dashboard{panels: panels{base: base{app: a}}, logs: a.newLogs("").(*logsPage)}
	p.list = p.all
	return p
}

func (p *dashboard) start(ctx context.Context) tea.Cmd { return p.logs.start(ctx) }

func (p *dashboard) read() func(context.Context) (any, error) {
	cl, id, env := p.cl, p.project.ID, p.env
	return func(ctx context.Context) (any, error) {
		if _, err := cl.Status(ctx, id); err != nil {
			return nil, err // the rest would only repeat it
		}
		var d dashData
		var wg sync.WaitGroup
		past := cactus.Past{Project: id, Environment: env, Since: "1h"}
		series := past
		series.Step = "2m"
		section(&wg, &d.Stages, func() (stagesData, error) { return readStages(ctx, cl, id) })
		section(&wg, &d.Series, func() ([]cactus.Stat, error) { return cl.Stats(ctx, series) })
		section(&wg, &d.Stats, func() ([]cactus.Stat, error) { return cl.Stats(ctx, past) })
		section(&wg, &d.Map, func() (cactus.Map, error) { return cl.Map(ctx, past) })
		section(&wg, &d.Deployments, func() ([]cactus.Deployment, error) { return cl.Deployments(ctx, id, "", 20, 0) })
		wg.Wait()
		return d, ctx.Err()
	}
}

func (p *dashboard) take(v any) { p.data = v.(dashData) }

func (p *dashboard) all() []panel {
	d := p.data
	hour := func(w, h int, l line, unit func(float64) string, sum string) string {
		if d.Series.Err != "" {
			return p.st.dim.Render(d.Series.Err)
		}
		var marks []time.Time
		for _, x := range d.Deployments.V {
			if x.Environment == p.env && x.Status == "ready" && x.FinishedAt != nil {
				marks = append(marks, *x.FinishedAt)
			}
		}
		if h < 6 {
			unit = nil // no room for axes
		}
		return sum + "\n" + p.chart(graph{w: w, h: h - 1, from: p.now().Add(-time.Hour), to: p.now(), lines: []line{l}, marks: marks, unit: unit})
	}
	series := merge(d.Series.V)
	n, bad := sum(d.Stats.V)
	slowest, name := 0.0, ""
	for _, s := range d.Stats.V {
		if s.P95 > slowest {
			slowest, name = s.P95, s.Function
		}
	}
	stages := panel{title: "STAGES", tab: "Stages", draw: func(w, h int) string { return p.stageLines(d.Stages, w, h) }}
	problems := panel{title: "PROBLEMS", tab: "Stages", draw: func(w, h int) string { return p.problems(w, h) }}
	traffic := panel{title: "CALLS, last hour", tab: "Metrics", draw: func(w, h int) string {
		return hour(w, h, p.lineOf(series, 0, calls), number, plural(int(n), "call")+", "+p.errorRate(bad, n)+" errors")
	}}
	output := panel{title: "LOGS", tab: "Logs", draw: p.lastLines}
	if p.w-2 < sideFrom {
		return []panel{problems, stages, traffic, output}
	}
	return []panel{stages,
		{title: "MAP, last hour", tab: "Map", draw: func(w, h int) string {
			if d.Map.Err != "" {
				return p.st.dim.Render(d.Map.Err)
			}
			c := layOut(d.Map.V, p.project.ID, p.env)
			if len(c.nodes) == 0 {
				return p.st.dim.Render("nothing was called")
			}
			if s, ok := p.draw(&c, -1, 60, w, h); ok && len(c.nodes) <= mostDrawn {
				return s
			}
			return fmt.Sprintf("%s, %s", plural(len(c.nodes), "function"), plural(len(c.edges), "link"))
		}},
		traffic,
		{title: "P95, last hour", tab: "Metrics", draw: func(w, h int) string {
			s := "-"
			if name != "" {
				s = micros(slowest) + " for " + clean(name) + ", the slowest"
			}
			return hour(w, h, p.lineOf(series, 2, p95), micros, s)
		}},
		problems, output}
}

func (p *dashboard) lastLines(w, h int) string {
	if p.logs.err != nil {
		return p.st.dim.Render(p.explain(p.logs.err))
	}
	lines := p.logs.lines
	if len(lines) == 0 {
		return p.st.dim.Render("nothing was written yet")
	}
	var out []string
	for _, l := range lines[max(len(lines)-h, 0):] {
		out = append(out, p.line(l, w+2))
	}
	return strings.Join(out, "\n")
}

// stageLines draws the stages, as boxes when they fit and else in lines.
func (a *app) stageLines(d part[stagesData], w, h int) string {
	if d.Err != "" {
		return a.st.dim.Render(d.Err)
	}
	if len(d.V.List) == 0 {
		return a.st.dim.Render("nothing is deployed yet")
	}
	if s := a.pipeline(d.V, w, -1, false); lipgloss.Height(s) <= h {
		return s
	}
	names, ages := "", "" // in two lines
	for i, s := range d.V.List {
		arrow := "   "
		if i == 0 {
			arrow = ""
		} else if d.V.before(i) != nil {
			arrow = " --> "
		}
		live, age := "nothing", ""
		if s.Env != nil {
			if live = "not known"; s.Env.Deployment != nil {
				live, age = ops.Name(*s.Env.Deployment), a.ago(s.Env.Deployment.StartedAt)
			}
		}
		ages = pad(ages, ansi.StringWidth(names+arrow)) + age
		names += arrow + clean(s.Name) + " " + live
	}
	if ansi.StringWidth(names) <= w {
		return names + "\n" + a.st.dim.Render(ages)
	}
	var out []string
	for i, s := range d.V.List {
		live := "nothing yet"
		if s.Env != nil {
			live = serving(*s.Env)
			if x := s.Env.Deployment; x != nil {
				live += ", " + a.ago(x.StartedAt)
			}
		}
		arrow := "    "
		if d.V.before(i) != nil {
			arrow = "--> "
		}
		out = append(out, arrow+a.st.strong.Render(clean(s.Name))+"  "+live)
	}
	return strings.Join(out, "\n")
}

// problems says what is wrong, the worst first.
func (p *dashboard) problems(w, h int) string {
	var out []string
	add := func(style lipgloss.Style, s string) { out = append(out, style.Render("! ")+clean(s)) }
	seen := map[string]bool{}
	for _, x := range p.data.Deployments.V { // the last one of each environment
		if seen[x.Environment] {
			continue
		}
		if seen[x.Environment] = true; x.Status == "failed" || x.Status == "interrupted" {
			add(p.st.bad, fmt.Sprintf("deployment %s to %s %s: %s", ops.Name(x), cmp.Or(x.Environment, "an environment"), x.Status, x.Reason))
		}
	}
	for _, s := range p.data.Stats.V {
		if s.Errors*100 >= s.Calls*2 && s.Errors > 0 {
			add(p.st.bad, s.Function+": "+rate(s.Errors, s.Calls)+" errors in the last hour")
		}
	}
	list := p.data.Stages.V
	for i, s := range list.List {
		if from := list.before(i); from != nil {
			for _, v := range missing(*from, s) {
				add(p.st.warn, v+" is missing in "+s.Name)
			}
		}
	}
	for _, x := range [][2]string{{"deployments", p.data.Deployments.Err}, {"errors", p.data.Stats.Err}, {"variables", p.data.Stages.Err}} {
		if x[1] != "" {
			out = append(out, p.st.dim.Render("  "+x[0]+" are not known: "+x[1]))
		}
	}
	if len(out) == 0 {
		return p.st.good.Render("none") + p.st.dim.Render(" among deployments, errors and variables")
	}
	if len(out) > h && h > 1 {
		out = append(out[:h-1], p.st.dim.Render(fmt.Sprintf("  and %d more", len(out)-h+1)))
	}
	return strings.Join(out, "\n")
}

func (p *dashboard) actions() []action {
	d := p.data.Stages.V
	i := slices.IndexFunc(d.List, func(s stage) bool { return s.Name == p.env })
	off := "this environment is not a stage"
	if i >= 0 {
		off = d.whyNot(i)
	}
	return []action{
		{key: "enter", name: "open", run: p.openPanel},
		{key: "d", name: "deploy", need: "project.deploy", run: p.deploy},
		{key: "p", name: "promote", need: "project.deploy", off: off, run: func() tea.Cmd { return p.promote(d, i) }},
	}
}

type platformData struct {
	Stack    part[cactus.Stack]
	Projects part[[]projectLine]
}

// platformDashboard is the first page of all.
type platformDashboard struct {
	panels
	data platformData
}

func (a *app) newPlatformDashboard() page {
	p := &platformDashboard{panels: panels{base: base{app: a}}}
	p.list = p.all
	return p
}

func (p *platformDashboard) every() time.Duration { return 10 * time.Second }

func (p *platformDashboard) read() func(context.Context) (any, error) {
	cl := p.cl
	return func(ctx context.Context) (any, error) {
		var d platformData
		var wg sync.WaitGroup
		section(&wg, &d.Stack, func() (cactus.Stack, error) { return cl.Stack(ctx) })
		var err error
		if d.Projects.V, err = readProjects(ctx, cl); err != nil {
			return nil, err
		}
		wg.Wait()
		return d, ctx.Err()
	}
}

func (p *platformDashboard) take(v any) { p.data = v.(platformData) }

func (p *platformDashboard) all() []panel {
	d := p.data
	problems := panel{title: "PROBLEMS", tab: "Projects", draw: func(_, h int) string {
		var out []string
		for _, s := range d.Stack.V.Services {
			if s.State == "down" {
				out = append(out, p.st.bad.Render("! ")+clean(s.Name+" is down: no "+s.Needed))
			}
		}
		for _, l := range d.Projects.V {
			if l.Status == "failed" {
				out = append(out, p.st.bad.Render("! ")+clean(l.Name)+": the last build failed")
			}
			if l.Errors > 0 && l.Errors*100 >= l.Calls*2 {
				out = append(out, p.st.bad.Render("! ")+clean(l.Name)+": "+rate(l.Errors, l.Calls)+" errors in the last hour")
			}
		}
		if d.Stack.Err != "" {
			out = append(out, p.st.dim.Render("  the services are not known: "+d.Stack.Err))
		}
		if len(out) == 0 {
			return p.st.good.Render("none") + p.st.dim.Render(" among services, builds and errors")
		}
		if len(out) > h && h > 1 {
			out = append(out[:h-1], p.st.dim.Render(fmt.Sprintf("  and %d more", len(out)-h+1)))
		}
		return strings.Join(out, "\n")
	}}
	stack := panel{title: "STACK", tab: "Stack", draw: func(w, h int) string {
		if d.Stack.Err != "" {
			return p.st.dim.Render(d.Stack.Err)
		}
		var cells []string
		wide := 0
		for _, s := range d.Stack.V.Services {
			wide = max(wide, len(s.Name))
		}
		for _, s := range d.Stack.V.Services {
			cells = append(cells, pad(pad(clean(s.Name), wide+2)+p.service(s), wide+16))
		}
		return grid(cells, w, h)
	}}
	projects := panel{title: "PROJECTS", tab: "Projects", draw: func(w, h int) string {
		if len(d.Projects.V) == 0 {
			return p.st.dim.Render("there are none yet")
		}
		wide := 0
		for _, l := range d.Projects.V {
			wide = min(max(wide, len(clean(l.Name))), 30)
		}
		var cells []string
		for _, l := range d.Projects.V {
			cells = append(cells, pad(frame(clean(l.Name), wide, 1)+"  "+p.st.state(l.Status), wide+14))
		}
		return grid(cells, w, h)
	}}
	traffic := panel{title: "CALLS, last hour", tab: "Projects", draw: func(w, h int) string {
		list := slices.DeleteFunc(slices.Clone(d.Projects.V), func(l projectLine) bool { return l.Calls == 0 })
		if len(list) == 0 {
			if len(d.Projects.V) > 0 && !slices.ContainsFunc(d.Projects.V, func(l projectLine) bool { return l.Known }) {
				return p.st.dim.Render("not known: there is no history, or you may not read it")
			}
			return p.st.dim.Render("nothing was called")
		}
		slices.SortStableFunc(list, func(a, b projectLine) int { return cmp.Compare(b.Calls, a.Calls) })
		wide := 0
		for _, l := range list {
			wide = min(max(wide, len(clean(l.Name))), 20)
		}
		var out []string
		for _, l := range list[:min(len(list), h)] {
			bar := max(int(float64(w-wide-18)*float64(l.Calls)/float64(list[0].Calls)), 1)
			out = append(out, frame(clean(l.Name), wide, 1)+"  "+p.st.accent.Render(strings.Repeat("█", bar))+" "+count(l.Calls)+", "+p.errorRate(l.Errors, l.Calls))
		}
		return strings.Join(out, "\n")
	}}
	latest := panel{title: "LIVE SINCE", tab: "Projects", draw: func(_, h int) string {
		type live struct {
			project string
			cactus.Deployment
		}
		var list []live
		for _, l := range d.Projects.V {
			for _, e := range l.Envs {
				if e.Deployment != nil {
					list = append(list, live{l.Name, *e.Deployment})
				}
			}
		}
		if len(list) == 0 {
			return p.st.dim.Render("no deployment was recorded")
		}
		slices.SortStableFunc(list, func(a, b live) int { return b.StartedAt.Compare(a.StartedAt) })
		var out []string
		for _, l := range list[:min(len(list), h)] {
			out = append(out, fmt.Sprintf("%s  %s  %s  %s", pad(p.ago(l.StartedAt), 8), clean(l.project), clean(l.Environment), ops.Name(l.Deployment)))
		}
		return strings.Join(out, "\n")
	}}
	if p.w-2 < sideFrom {
		return []panel{problems, stack, traffic, latest}
	}
	return []panel{stack, projects, traffic, latest, problems}
}

// grid writes cells of one width in columns, as many as fit.
func grid(cells []string, w, h int) string {
	if len(cells) == 0 {
		return ""
	}
	wide := lipgloss.Width(cells[0]) + 1
	columns := max(w/wide, 1)
	rows := min((len(cells)+columns-1)/columns, max(h, 1))
	out := make([]string, rows)
	for i, c := range cells {
		if i/rows < columns {
			out[i%rows] += c + " "
		}
	}
	return strings.Join(out, "\n")
}

func (p *platformDashboard) actions() []action {
	return []action{{key: "enter", name: "open", run: p.openPanel}}
}
