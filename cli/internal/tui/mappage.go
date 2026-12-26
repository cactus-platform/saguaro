package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// node is a function on the map.
type node struct {
	name        string // as shown
	function    string // empty for one of another project or environment
	layer, row  int
	calls, errs uint64
	x, y        int // where it was drawn
}

type edge struct {
	from, to    int
	calls, errs uint64
	loop        bool // it goes back to a caller
}

type chart struct {
	nodes []node
	edges []edge
}

// layOut puts callers left of what they call.
func layOut(m cactus.Map, project, env string) chart {
	var c chart
	at := map[string]int{}
	add := func(name, function string) int {
		i, ok := at[name]
		if !ok {
			i = len(c.nodes)
			at[name] = i
			c.nodes = append(c.nodes, node{name: name, function: function})
		}
		return i
	}
	end := func(e cactus.End) int {
		switch {
		case e.Hidden:
			return add("another project", "")
		case e.Project != project:
			return add(e.Function+" (another project)", "")
		case e.Environment != env:
			return add(e.Function+" in "+e.Environment, "")
		}
		return add(e.Function, e.Function)
	}
	functions := slices.Clone(m.Functions)
	slices.SortFunc(functions, func(a, b cactus.Stat) int { return cmp.Compare(a.Function, b.Function) })
	for _, f := range functions {
		if f.Environment != "" && f.Environment != env {
			continue
		}
		i := add(f.Function, f.Function)
		c.nodes[i].calls, c.nodes[i].errs = c.nodes[i].calls+f.Calls, c.nodes[i].errs+f.Errors
	}
	links := slices.Clone(m.Links)
	slices.SortFunc(links, func(a, b cactus.Link) int {
		return cmp.Or(cmp.Compare(a.From.Function, b.From.Function), cmp.Compare(a.To.Function, b.To.Function), cmp.Compare(a.From.Environment+a.To.Environment, b.From.Environment+b.To.Environment))
	})
	for _, l := range links {
		from, to := end(l.From), end(l.To)
		if i := slices.IndexFunc(c.edges, func(e edge) bool { return e.from == from && e.to == to }); i >= 0 {
			c.edges[i].calls, c.edges[i].errs = c.edges[i].calls+l.Calls, c.edges[i].errs+l.Errors
			continue
		}
		c.edges = append(c.edges, edge{from: from, to: to, calls: l.Calls, errs: l.Errors})
	}
	c.findLoops()
	for range c.nodes { // the longest way from a function that nobody calls
		moved := false
		for _, e := range c.edges {
			if !e.loop && c.nodes[e.to].layer <= c.nodes[e.from].layer {
				c.nodes[e.to].layer, moved = c.nodes[e.from].layer+1, true
			}
		}
		if !moved {
			break
		}
	}
	return c
}

// findLoops marks the edges that go back to a function that is on the way.
func (c *chart) findLoops() {
	const open, done = 1, 2
	state := make([]int, len(c.nodes))
	asked := make([]int64, len(c.nodes)) // calls that came in, without those that went out
	for _, e := range c.edges {
		asked[e.to] += int64(e.calls)
		asked[e.from] -= int64(e.calls)
	}
	var visit func(int)
	visit = func(n int) {
		state[n] = open
		for i := range c.edges {
			if e := &c.edges[i]; e.from == n {
				if state[e.to] == open {
					e.loop = true
				} else if state[e.to] == 0 {
					visit(e.to)
				}
			}
		}
		state[n] = done
	}
	order := make([]int, len(c.nodes))
	for i := range order {
		order[i] = i
	}
	// Begin where calls come from: at those that call more than they are called.
	slices.SortStableFunc(order, func(x, y int) int { return cmp.Compare(asked[x], asked[y]) })
	for _, n := range order {
		if state[n] == 0 {
			visit(n)
		}
	}
}

// mostDrawn is how many functions still make a drawing that can be read.
const mostDrawn = 30

// The sides of a cell that a line touches.
const (
	toUp = 1 << iota
	toDown
	toLeft
	toRight
)

var thin = map[int]rune{toLeft | toRight: '─', toLeft: '─', toRight: '─', toUp | toDown: '│', toUp: '│', toDown: '│', toDown | toRight: '┌', toDown | toLeft: '┐', toUp | toRight: '└', toUp | toLeft: '┘',
	toUp | toDown | toRight: '├', toUp | toDown | toLeft: '┤', toDown | toLeft | toRight: '┬', toUp | toLeft | toRight: '┴', toUp | toDown | toLeft | toRight: '┼'}

var thick = map[int]rune{toLeft | toRight: '━', toLeft: '━', toRight: '━', toUp | toDown: '┃', toUp: '┃', toDown: '┃', toDown | toRight: '┏', toDown | toLeft: '┓', toUp | toRight: '┗', toUp | toLeft: '┛',
	toUp | toDown | toRight: '┣', toUp | toDown | toLeft: '┫', toDown | toLeft | toRight: '┳', toUp | toLeft | toRight: '┻', toUp | toDown | toLeft | toRight: '╋'}

type cell struct {
	sides     int
	busy, bad bool
	r         rune
	style     *lipgloss.Style
}

// busyFrom is how many calls in a minute make a thick line.
const busyFrom = 10

// draw writes the map. chosen is the index of a node, or -1. It returns false
// when it does not fit.
func (a *app) draw(c *chart, chosen int, minutes float64, w, h int) (string, bool) {
	if len(c.nodes) == 0 {
		return "", true
	}
	// A line that passes layers gets a place in each of them.
	type place struct{ node, edge int } // node is -1 for a passing line
	layers := [][]place{}
	put := func(l int, p place) {
		for len(layers) <= l {
			layers = append(layers, nil)
		}
		layers[l] = append(layers[l], p)
	}
	for i, n := range c.nodes {
		put(n.layer, place{i, -1})
	}
	for i, e := range c.edges {
		if e.loop {
			continue
		}
		for l := c.nodes[e.from].layer + 1; l < c.nodes[e.to].layer; l++ {
			put(l, place{-1, i})
		}
	}
	// Each layer is in the order of what calls it, to cross few lines.
	rows := map[[2]int]int{} // of a place: {node, -1} or {layer, edge}
	key := func(l int, p place) [2]int {
		if p.node >= 0 {
			return [2]int{p.node, -1}
		}
		return [2]int{l, p.edge}
	}
	source := func(l, i int) int { // the row where the edge i leaves the layer before l
		e := c.edges[i]
		if c.nodes[e.from].layer == l-1 {
			return rows[[2]int{e.from, -1}]
		}
		return rows[[2]int{l - 1, i}]
	}
	tall := 0
	for l, list := range layers {
		weight := func(p place) float64 {
			if l == 0 {
				return 0
			}
			if p.node < 0 {
				return float64(source(l, p.edge))
			}
			sum, n := 0.0, 0.0
			for i, e := range c.edges {
				if e.to == p.node && !e.loop {
					sum += float64(source(l, i))
					n++
				}
			}
			if n == 0 {
				return 1e6
			}
			return sum / n
		}
		slices.SortStableFunc(list, func(p, q place) int { return cmp.Compare(weight(p), weight(q)) })
		for r, p := range list {
			rows[key(l, p)] = r * 2
			if p.node >= 0 {
				c.nodes[p.node].row = r * 2
			}
		}
		tall = max(tall, len(list)*2-1)
	}
	wide := make([]int, len(layers))
	label := func(n node) string {
		s := clean(n.name)
		if n.errs > 0 {
			s += " !" + rate(n.errs, n.calls)
		}
		return s
	}
	for l, list := range layers {
		for _, p := range list {
			if p.node >= 0 {
				wide[l] = max(wide[l], ansi.StringWidth(label(c.nodes[p.node]))+2)
			}
		}
	}
	// Between two layers, each function that calls has a channel of its own.
	left := make([]int, len(layers))
	channel := map[[2]int]int{}
	x := 0
	for l := range layers {
		left[l] = x
		x += wide[l]
		// goes says to which rows each row on the left leads.
		goes := map[int][]int{}
		var from []int
		for i, e := range c.edges {
			if e.loop || c.nodes[e.from].layer > l || c.nodes[e.to].layer <= l {
				continue
			}
			y1, y2 := source(l+1, i), rows[[2]int{l + 1, i}]
			if l+1 == c.nodes[e.to].layer {
				y2 = rows[[2]int{e.to, -1}]
			}
			if goes[y1] == nil {
				from = append(from, y1)
			}
			goes[y1] = append(goes[y1], y2)
		}
		// A line that arrives in a row must turn after the one that leaves from this
		// row, or they would lie on each other.
		slices.Sort(from)
		n := len(from)
		for k := range n {
			free := slices.IndexFunc(from, func(y int) bool {
				return !slices.ContainsFunc(from, func(other int) bool { return other != y && slices.Contains(goes[y], other) })
			})
			free = max(free, 0) // they cross each other: one has to be first
			channel[[2]int{l, from[free]}] = x + 2 + k*2
			from = slices.Delete(from, free, free+1)
		}
		if n > 0 {
			x += n*2 + 5
		}
	}
	if x > w || tall > h {
		return "", false
	}
	cells := make([][]cell, tall)
	for i := range cells {
		cells[i] = make([]cell, x+1)
	}
	touch := func(x, y, sides int, e edge) {
		c := &cells[y][x]
		c.sides |= sides
		c.busy = c.busy || float64(e.calls)/minutes >= busyFrom
		c.bad = c.bad || e.errs > 0
	}
	across := func(y, from, to int, e edge) {
		for x := from; x <= to; x++ {
			s := 0
			if x > from {
				s |= toLeft
			}
			if x < to {
				s |= toRight
			}
			touch(x, y, s, e)
		}
	}
	for i, e := range c.edges {
		if e.loop {
			continue
		}
		for l := c.nodes[e.from].layer; l < c.nodes[e.to].layer; l++ {
			y1 := source(l+1, i)
			y2, arrives := rows[[2]int{l + 1, i}], false
			if l+1 == c.nodes[e.to].layer {
				y2, arrives = rows[[2]int{e.to, -1}], true
			}
			from := left[l]
			if l == c.nodes[e.from].layer {
				from += ansi.StringWidth(label(c.nodes[e.from])) + 1
			}
			ch := channel[[2]int{l, y1}]
			across(y1, from, ch, e)
			for y := min(y1, y2); y <= max(y1, y2) && y1 != y2; y++ {
				s := 0
				if y > min(y1, y2) {
					s |= toUp
				}
				if y < max(y1, y2) {
					s |= toDown
				}
				touch(ch, y, s, e)
			}
			if arrives {
				across(y2, ch, left[l+1]-2, e)
				cells[y2][left[l+1]-2].r = '>'
			} else {
				across(y2, ch, left[l+1], e)
			}
		}
	}
	lines := make([]string, tall)
	for y := range cells {
		var b strings.Builder
		for x := 0; x < len(cells[y]); x++ {
			if i := slices.IndexFunc(c.nodes, func(n node) bool { return n.row == y && left[n.layer] == x }); i >= 0 {
				n := &c.nodes[i]
				n.x, n.y = x, y
				s := label(*n)
				x += ansi.StringWidth(s) - 1
				switch {
				case i == chosen:
					s = a.st.pick.Reverse(true).Render(s)
				case n.errs > 0:
					s = a.st.bad.Render(s)
				case n.function == "":
					s = a.st.dim.Render(s)
				default:
					s = a.st.strong.Render(s)
				}
				b.WriteString(a.zones.Mark(fmt.Sprintf("node:%d", i), s))
				continue
			}
			k := cells[y][x]
			r := k.r
			if r == 0 && k.sides == 0 {
				b.WriteByte(' ')
				continue
			}
			style := a.st.dim
			if k.busy {
				style = a.st.accent
			}
			if k.bad {
				style = a.st.bad
			}
			if r == 0 {
				if r = thin[k.sides]; k.busy {
					r = thick[k.sides]
				}
			}
			b.WriteString(style.Render(string(r)))
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return strings.Join(lines, "\n"), true
}

// loops are the calls that go back, which the drawing leaves out.
func (c *chart) loops() (out []string) {
	for _, e := range c.edges {
		if e.loop {
			out = append(out, clean(c.nodes[e.from].name)+" --> "+clean(c.nodes[e.to].name))
		}
	}
	return out
}

var mapPeriods = []period{{name: "15m", long: 15 * time.Minute}, {name: "1h", long: time.Hour}, {name: "24h", long: 24 * time.Hour}}

type mapPage struct {
	listPage // of links, when there are too many functions to draw
	chart    chart
	chosen   int // -1 for none
	period   int
	listed   bool
}

func (a *app) newMap() page {
	return &mapPage{listPage: listPage{base{app: a}, a.newList("No calls.", "FROM", "TO", "CALLS", "ERR", "P95")}, chosen: -1}
}

func (p *mapPage) title() string        { return "Map" }
func (p *mapPage) every() time.Duration { return 5 * time.Second }
func (p *mapPage) read() func(context.Context) (any, error) {
	cl, past := p.cl, cactus.Past{Project: p.project.ID, Environment: p.env, Since: mapPeriods[p.period].long.String()}
	return func(ctx context.Context) (any, error) { return cl.Map(ctx, past) }
}

func (p *mapPage) take(v any) {
	name := ""
	if p.chosen >= 0 {
		name = p.chart.nodes[p.chosen].name
	}
	m := v.(cactus.Map)
	p.chart = layOut(m, p.project.ID, p.env)
	p.chosen = slices.IndexFunc(p.chart.nodes, func(n node) bool { return n.name == name })
	p.rows = nil
	links := slices.Clone(m.Links)
	slices.SortStableFunc(links, func(a, b cactus.Link) int { return cmp.Compare(b.Calls, a.Calls) })
	show := func(e cactus.End) string {
		s := clean(e.Function)
		switch {
		case e.Hidden:
			return "another project"
		case e.Project != p.project.ID:
			s += " (another project)"
		case e.Environment != p.env:
			s += " in " + clean(e.Environment)
		}
		return s
	}
	for _, l := range links {
		r := row{id: fmt.Sprint(l.From, l.To), cells: []string{show(l.From), show(l.To), count(l.Calls), p.errorRate(l.Errors, l.Calls), micros(l.P95)}}
		if e := l.To; !e.Hidden && e.Project == p.project.ID && e.Environment == p.env {
			r.open = func() tea.Cmd { return p.openFunction(e.Function, "") }
		}
		p.rows = append(p.rows, r)
	}
}

func (p *mapPage) typing() bool { return p.listed && p.list.text }

// step goes to the nearest function in a direction.
func (p *mapPage) step(dx, dy int) {
	if len(p.chart.nodes) == 0 {
		return
	}
	if p.chosen < 0 {
		p.chosen = 0
		return
	}
	now, best, far := p.chart.nodes[p.chosen], p.chosen, 1<<30
	for i, n := range p.chart.nodes {
		x, y := n.layer-now.layer, n.row-now.row
		if dx != 0 && x*dx <= 0 || dy != 0 && (x != 0 || y*dy <= 0) {
			continue
		}
		if d := x*x*1000 + y*y; d < far {
			best, far = i, d
		}
	}
	p.chosen = best
}

func (p *mapPage) update(m tea.Msg) (tea.Cmd, bool) {
	if p.listed {
		return p.list.update(m)
	}
	switch m := m.(type) {
	case tea.KeyPressMsg:
		switch m.String() {
		case "up", "k":
			p.step(0, -1)
		case "down", "j":
			p.step(0, 1)
		case "left", "h":
			if p.chosen < 0 {
				return nil, false
			}
			p.step(-1, 0)
		case "right", "l":
			if p.chosen < 0 {
				return nil, false
			}
			p.step(1, 0)
		case "esc":
			if p.chosen < 0 {
				return nil, false
			}
			p.chosen = -1
		default:
			return nil, false
		}
		return nil, true
	case tea.MouseClickMsg:
		for i, n := range p.chart.nodes {
			if p.zones.Get(fmt.Sprintf("node:%d", i)).InBounds(m) {
				if p.chosen == i && n.function != "" {
					return p.openFunction(n.function, ""), true
				}
				p.chosen = i
				return nil, true
			}
		}
	}
	return nil, false
}

func (p *mapPage) view(w, h int) string {
	per := mapPeriods[p.period]
	head := ends(p.st.dim.Render("last "+per.name), p.st.dim.Render(fmt.Sprintf("━ %d calls a minute or more   ─ fewer   ! errors", busyFrom)), w)
	if len(p.chart.nodes) == 0 {
		return head + "\n\n" + p.st.dim.Render("Nothing was called in this time.")
	}
	left, about := w, ""
	if p.chosen >= 0 {
		about = p.node(p.chosen, 34)
		left = w - 38
	}
	loops := p.chart.loops()
	room := h - 2
	if len(loops) > 0 {
		room -= 2
	}
	s, ok := "", false
	if len(p.chart.nodes) <= mostDrawn {
		if s, ok = p.draw(&p.chart, p.chosen, per.long.Minutes(), left, room); !ok && about != "" { // without the panel it may fit
			s, ok = p.draw(&p.chart, p.chosen, per.long.Minutes(), w, room-lipgloss.Height(about)-1)
			if ok {
				s += "\n\n" + about
				about, left = "", w
			}
		}
	}
	if p.listed = !ok; p.listed {
		return head + "\n" + p.list.view(w, h-1)
	}
	if len(loops) > 0 {
		s += "\n\n" + p.st.warn.Render("back: "+strings.Join(loops, ", "))
	}
	if about == "" {
		return head + "\n\n" + s
	}
	return head + "\n\n" + lipgloss.JoinHorizontal(lipgloss.Top, frame(s, left, h-2), p.bar(h-2), frame(about, 34, h-2))
}

// node says what a function calls and what calls it.
func (p *mapPage) node(i, w int) string {
	n := p.chart.nodes[i]
	s := p.st.strong.Render(clean(n.name)) + "\n\n"
	if n.function != "" {
		s += p.facts(w, "calls", count(n.calls), "errors", p.errorRate(n.errs, n.calls)) + "\n"
	}
	for _, side := range []string{"called by", "calls"} {
		first := true
		for _, e := range p.chart.edges {
			other := e.from
			if side == "calls" {
				other = e.to
			}
			if e.from != i && side == "calls" || e.to != i && side != "calls" {
				continue
			}
			if first {
				s += "\n" + p.st.dim.Render(side) + "\n"
				first = false
			}
			s += "  " + clean(p.chart.nodes[other].name) + "  " + count(e.calls)
			if e.errs > 0 {
				s += " " + p.errorRate(e.errs, e.calls)
			}
			s += "\n"
		}
	}
	return strings.TrimRight(s, "\n")
}

func (p *mapPage) actions() []action {
	off, name := "choose a function with the arrows", ""
	if p.chosen >= 0 {
		if name, off = p.chart.nodes[p.chosen].function, ""; name == "" {
			off = "it belongs to another project or environment"
		}
	}
	to := func(tab string) func() tea.Cmd {
		return func() tea.Cmd { return p.openFunction(name, tab) }
	}
	return []action{
		{key: "enter", name: "open", off: off, run: to("")},
		{key: "C", name: "calls", need: "telemetry.read", off: off, run: to("Calls")},
		{key: "L", name: "logs", need: "log.read", off: off, run: to("Logs")},
		{key: "t", name: "last " + mapPeriods[(p.period+1)%len(mapPeriods)].name, run: func() tea.Cmd {
			p.period, p.have = (p.period+1)%len(mapPeriods), false
			return p.show()
		}},
	}
}
