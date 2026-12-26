package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// functionsData is what the list of functions shows.
type functionsData struct {
	List   []cactus.FunctionDetail
	Stats  map[string]cactus.Stat
	Series map[string][]cactus.Stat
}

type functionsPage struct{ listPage }

func (a *app) newFunctions() page {
	p := &functionsPage{listPage{base{app: a}, a.newList("This environment serves no functions: D deploys the directory.", "FUNCTION", "CALLS/h", "ERR", "P95", "ROUTES")}}
	p.side = p.about
	return p
}

func (p *functionsPage) title() string        { return "Functions" }
func (p *functionsPage) every() time.Duration { return 5 * time.Second }

func (p *functionsPage) read() func(context.Context) (any, error) {
	cl, id, env := p.cl, p.project.ID, p.env
	return func(ctx context.Context) (any, error) {
		list, err := cl.Functions(ctx, id, env, true)
		if err != nil {
			return nil, err
		}
		d := functionsData{List: list, Stats: map[string]cactus.Stat{}, Series: map[string][]cactus.Stat{}}
		// Without a history the list is there all the same.
		stats, _ := cl.Stats(ctx, cactus.Past{Project: id, Environment: env, Since: "1h"})
		for _, s := range stats {
			d.Stats[s.Function] = s
		}
		series, _ := cl.Stats(ctx, cactus.Past{Project: id, Environment: env, Since: "1h", Step: "2m"})
		for _, s := range series {
			d.Series[s.Function] = append(d.Series[s.Function], s)
		}
		return d, nil
	}
}

func (p *functionsPage) take(v any) {
	d := v.(functionsData)
	p.rows = nil
	for _, f := range d.List {
		cells := []string{clean(f.Name), "-", "-", "-", clean(strings.Join(f.Routes, ", "))}
		if s, ok := d.Stats[f.Name]; ok {
			cells[1], cells[2], cells[3] = count(s.Calls), p.errorRate(s.Errors, s.Calls), micros(s.P95)
		}
		p.rows = append(p.rows, row{id: f.Name, cells: cells, open: func() tea.Cmd { return p.openFunction(f.Name, "") }})
	}
}

func (p *functionsPage) about(r row, w, _ int) string {
	d := p.last.(functionsData)
	i := slices.IndexFunc(d.List, func(f cactus.FunctionDetail) bool { return f.Name == r.id })
	if i < 0 {
		return ""
	}
	f := d.List[i]
	visible := strings.Join(f.Visibility, ", ")
	where := ""
	if f.File != "" {
		where = fmt.Sprintf("%s:%d", f.File, f.Line)
	}
	s := p.st.strong.Render(clean(f.Name)) + "\n"
	if f.Description != "" {
		s += wrap(clean(f.Description), w) + "\n"
	}
	s += "\n" + p.facts(w, "routes", clean(cmp.Or(strings.Join(f.Routes, ", "), "none, by its name")), "visible to", clean(visible), "resources", resources(f), "source", clean(where))
	if series := d.Series[f.Name]; len(series) > 0 {
		s += "\n\n" + p.st.dim.Render("calls, last hour") + "\n" + p.chart(graph{w: w, h: 5, from: p.now().Add(-time.Hour), to: p.now(), lines: []line{p.lineOf(series, 0, calls)}})
	}
	return s
}

func resources(f cactus.FunctionDetail) string {
	if len(f.Visibility) == 0 {
		return "" // not told
	}
	return clean(strings.Join(slices.DeleteFunc([]string{f.Resources.Memory, f.Resources.CPU, fmt.Sprintf("warm %d", f.Warm), cmp.Or(f.Network, "isolated")}, func(s string) bool { return s == "" }), ", "))
}

func (p *functionsPage) actions() []action {
	r, ok := p.current()
	off := ""
	if !ok {
		off = "there is no function"
	}
	return []action{
		{key: "enter", name: "open", off: off, run: func() tea.Cmd { return p.openFunction(r.id, "") }},
		{key: "c", name: "call", need: "function.invoke", off: off, run: func() tea.Cmd { return p.invoke(r.id) }},
		{key: "L", name: "logs", need: "log.read", off: off, run: func() tea.Cmd { return p.openFunction(r.id, "Logs") }},
		{key: "C", name: "calls", need: "telemetry.read", off: off, run: func() tea.Cmd { return p.openFunction(r.id, "Calls") }},
		{key: "e", name: "compare stages", need: "function.get", off: off, run: func() tea.Cmd { return p.compare(r.id) }},
		p.search(),
	}
}

// openFunction goes to the level of one function.
func (a *app) openFunction(name, tab string) tea.Cmd {
	tabs := []page{a.newFlow(name), a.newCalls(name), a.newLogs(name), a.newMetrics(name), a.newFunctionSettings(name)}
	a.levels = append(a.levels, &level{name: name, tabs: tabs, at: max(slices.IndexFunc(tabs, func(p page) bool { return p.title() == tab }), 0)})
	return a.show()
}

// maxReply is how much of a reply is shown.
const maxReply = 256 << 10

// enough keeps the beginning of what is written to it.
type enough struct{ b []byte }

func (e *enough) Write(p []byte) (int, error) {
	e.b = append(e.b, p...)
	if len(e.b) > maxReply {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

// invoke asks how to call a function, and shows the reply.
func (a *app) invoke(name string) tea.Cmd {
	project, env := a.project, a.env
	return fetch(a, "reading "+name, func(ctx context.Context) (cactus.FunctionDetail, error) {
		f, err := a.cl.Function(ctx, project.ID, env, name)
		var api *cactus.APIError
		if errors.As(err, &api) && api.Status == 403 { // it may be called all the same
			return cactus.FunctionDetail{Name: name}, nil
		}
		return f, err
	}, func(f cactus.FunctionDetail) tea.Cmd {
		method, path, body, debug := "", "", "", false
		var routes []huh.Option[string]
		for _, r := range f.Routes {
			routes = append(routes, huh.NewOption(clean(r), r))
		}
		routes = append(routes, huh.NewOption("by its name", "")) // which the API calls by itself
		route := routes[0].Value
		var fields []huh.Field
		var takes []string
		for _, x := range f.Args {
			s := x.Name + ": " + x.Type
			if !x.Required {
				s += " (optional)"
			}
			takes = append(takes, s)
		}
		if len(routes) > 1 {
			fields = append(fields, huh.NewSelect[string]().Title("Route").Options(routes...).Value(&route))
		}
		set := func() { method, path, _ = strings.Cut(route, " "); path = strings.TrimLeft(path, "/") }
		set()
		query := ""
		fields = append(fields,
			huh.NewInput().Title("Path, instead of that of the route").Description("needed when the route has parts in { }; a query such as "+name+"?a=1 goes here too").Value(&query).Validate(func(s string) error {
				if set(); s != "" && method == "" {
					return fmt.Errorf("a call by name has no path: write its input as the body")
				}
				if s == "" && strings.Contains(path, "{") {
					return fmt.Errorf("write the path with values for the parts in { }")
				}
				return nil
			}),
			huh.NewText().Title("Body, as JSON").Lines(3).CharLimit(64<<10).Value(&body),
			huh.NewConfirm().Title("Take an X-ray?").Affirmative("Yes").Negative("No").Value(&debug))
		text := "It takes " + clean(strings.Join(takes, ", ")) + "."
		if len(takes) == 0 {
			text = "It is called in " + env + "."
		}
		cli := func() string {
			set()
			args := []string{"invoke", env, name, "--by-name"}
			if method != "" {
				args = []string{"invoke", env, cmpOr(query, path), "--method", method}
			}
			if body != "" {
				args = append(args, "--data", body)
			}
			if debug {
				args = append(args, "--debug")
			}
			return a.cliHere(args...)
		}
		return a.ask("Call "+name, text, cli, func() tea.Cmd {
			set()
			target := strings.TrimLeft(cmpOr(query, path), "/")
			a.say("calling " + name + "...")
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
				defer cancel()
				var out enough
				from := time.Now()
				var r cactus.Reply
				var err error
				if method == "" {
					r, err = a.cl.InvokeByName(ctx, project.ID, env, name, []byte(body), debug, &out)
				} else {
					r, err = a.cl.Invoke(ctx, project.ID, env, method, target, []byte(body), debug, &out)
				}
				took := time.Since(from)
				return then(func() tea.Cmd {
					a.say("")
					if err != nil && len(out.b) == 0 {
						a.fail(err)
						return nil
					}
					var acts []action
					if r.Xray {
						acts = append(acts, action{key: "x", name: "X-ray", run: func() tea.Cmd { return tea.Batch(a.openTrace(r.InvocationID), a.tab(1)) }})
					}
					text := output.Clean(string(out.b))
					if err != nil {
						text += "\n(the rest is left out)"
					}
					return a.tell(fmt.Sprintf("%s answered %d in %s", name, r.Status, took.Round(time.Millisecond)), text, acts...)
				})
			}
		}, fields...)
	})
}
