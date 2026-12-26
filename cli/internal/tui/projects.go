package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// projectLine is a project with what it serves and how much.
type projectLine struct {
	cactus.Project
	Envs   []cactus.Environment
	Calls  uint64
	Errors uint64
	Known  bool // the calls
}

// mostAsked is for how many projects the traffic is read: each is a request.
const mostAsked = 40

func readProjects(ctx context.Context, cl *cactus.Client) ([]projectLine, error) {
	all, err := cl.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]projectLine, len(all))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i, p := range all {
		out[i].Project = p
		if i >= mostAsked {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			out[i].Envs, _ = cl.Environments(ctx, p.ID)
			if stats, err := cl.Stats(ctx, cactus.Past{Project: p.ID, Since: "1h"}); err == nil {
				out[i].Known = true
				out[i].Calls, out[i].Errors = sum(stats)
			}
		})
	}
	wg.Wait()
	return out, ctx.Err()
}

func sum(stats []cactus.Stat) (calls, errs uint64) {
	for _, s := range stats {
		calls += s.Calls
		errs += s.Errors
	}
	return calls, errs
}

type projectsPage struct{ listPage }

func (a *app) newProjects() page {
	p := &projectsPage{listPage{base{app: a}, a.newList("There are no projects yet: n creates one, and cactus deploy too.", "PROJECT", "STATUS", "LIVE", "CALLS/h", "ERR")}}
	p.side = p.about
	return p
}

func (p *projectsPage) title() string        { return "Projects" }
func (p *projectsPage) every() time.Duration { return 10 * time.Second }
func (p *projectsPage) read() func(context.Context) (any, error) {
	cl := p.cl
	return func(ctx context.Context) (any, error) { return readProjects(ctx, cl) }
}

func (p *projectsPage) take(v any) {
	p.rows = nil
	for _, l := range v.([]projectLine) {
		p.rows = append(p.rows, p.projectRow(l))
	}
}

func (a *app) projectRow(l projectLine) row {
	live := "-"
	for _, e := range l.Envs {
		if e.Name == home(l.Envs) {
			live = e.Name + " " + serving(e)
		}
	}
	calls, errs := "-", "-"
	if l.Known {
		calls, errs = count(l.Calls), a.errorRate(l.Errors, l.Calls)
	}
	return row{id: l.ID, cells: []string{clean(l.Name), a.st.state(l.Status), live, calls, errs}, open: func() tea.Cmd { return a.enter(l.Project, "", "") }}
}

func (p *projectsPage) line() (projectLine, bool) {
	r, ok := p.current()
	if ok {
		for _, l := range p.last.([]projectLine) {
			if l.ID == r.id {
				return l, true
			}
		}
	}
	return projectLine{}, false
}

func (p *projectsPage) about(_ row, w, _ int) string {
	l, _ := p.line()
	s := p.st.strong.Render(clean(l.Name)) + "\n" + p.st.dim.Render(l.ID) + "\n\n"
	if len(l.Envs) == 0 {
		return s + p.st.dim.Render("nothing is deployed")
	}
	for _, e := range l.Envs {
		s += fmt.Sprintf("%s\n  %s, %s\n", clean(e.Name), serving(e), plural(len(e.Functions), "function"))
	}
	return s
}

func (p *projectsPage) actions() []action {
	l, ok := p.line()
	off := ""
	if !ok {
		off = "there is no project"
	}
	return []action{
		{key: "enter", name: "open", off: off, run: func() tea.Cmd { return p.enter(l.Project, "", "") }},
		{key: "n", name: "new", need: "project.create", run: p.create},
		{key: "e", name: "rename", need: "project.update", off: off, run: func() tea.Cmd { return p.rename(l.Project) }},
		{key: "x", name: "delete", need: "project.delete", off: off, run: func() tea.Cmd {
			return p.confirm("Delete "+l.Name, "This deletes the project with its functions, secrets and history, for good.", l.Name, p.cli("project", "delete", l.Name), func() tea.Cmd {
				return p.do("deleting "+l.Name, func(ctx context.Context) (string, error) {
					return l.Name + " deleted", p.cl.DeleteProject(ctx, l.ID, false)
				}, nil)
			})
		}},
	}
}

func filled(s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("this is needed")
	}
	return nil
}

func (p *projectsPage) create() tea.Cmd {
	name := ""
	return p.ask("New project", "It has no code until something is deployed to it.", func() string { return p.cli("project", "create", cmpOr(name, "NAME")) }, func() tea.Cmd {
		return p.do("creating "+name, func(ctx context.Context) (string, error) {
			_, err := p.cl.CreateProject(ctx, strings.TrimSpace(name))
			return name + " created", err
		}, nil)
	}, huh.NewInput().Title("Name").Value(&name).Validate(filled))
}

func (p *projectsPage) rename(q cactus.Project) tea.Cmd {
	name := q.Name
	return p.ask("Rename "+q.Name, "", func() string { return p.cli("project", "edit", q.Name, "--name", name) }, func() tea.Cmd {
		return p.do("renaming "+q.Name, func(ctx context.Context) (string, error) {
			_, err := p.cl.RenameProject(ctx, q.ID, strings.TrimSpace(name))
			return q.Name + " is now " + name, err
		}, nil)
	}, huh.NewInput().Title("New name").Value(&name).Validate(filled))
}

// count writes a number in few characters.
func count(n uint64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 1_000_000:
		return strings.Replace(fmt.Sprintf("%.1fk", float64(n)/1000), ".0k", "k", 1)
	}
	return strings.Replace(fmt.Sprintf("%.1fM", float64(n)/1e6), ".0M", "M", 1)
}

// rate writes a part of a whole, never rounding an error away.
func rate(part, whole uint64) string {
	if whole == 0 {
		return "-"
	}
	r := 100 * float64(part) / float64(whole)
	switch {
	case part == 0:
		return "0%"
	case r < 0.1:
		return "<.1%"
	case r < 10:
		return strings.TrimPrefix(strings.Replace(fmt.Sprintf("%.1f%%", r), ".0%", "%", 1), "0")
	}
	return fmt.Sprintf("%.0f%%", r)
}

func (a *app) errorRate(part, whole uint64) string {
	s := rate(part, whole)
	switch {
	case part == 0:
		return s
	case part*100 >= whole*2:
		return a.st.bad.Render(s)
	}
	return a.st.warn.Render(s)
}

// micros writes a time in microseconds.
func micros(us float64) string {
	switch {
	case us < 1000:
		return fmt.Sprintf("%.0fus", us)
	case us < 10_000:
		return fmt.Sprintf("%.1fms", us/1000)
	case us < 1_000_000:
		return fmt.Sprintf("%.0fms", us/1000)
	}
	return fmt.Sprintf("%.1fs", us/1e6)
}

// ago writes when something was.
func (a *app) ago(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	if d := a.now().Sub(t); d < 7*24*time.Hour {
		return short(d) + " ago"
	}
	return ops.When(&t)
}
