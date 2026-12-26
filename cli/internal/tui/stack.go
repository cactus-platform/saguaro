package tui

import (
	"context"
	"time"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

type stackPage struct{ listPage }

func (a *app) newStack() page {
	p := &stackPage{listPage{base{app: a}, a.newList("The platform told nothing.", "SERVICE", "STATE", "TIME", "NEEDED FOR")}}
	p.side = p.about
	return p
}

func (p *stackPage) title() string        { return "Stack" }
func (p *stackPage) every() time.Duration { return 5 * time.Second }
func (p *stackPage) read() func(context.Context) (any, error) {
	cl := p.cl
	return func(ctx context.Context) (any, error) { return cl.Stack(ctx) }
}

func (p *stackPage) take(v any) {
	p.rows = nil
	for _, s := range v.(cactus.Stack).Services {
		p.rows = append(p.rows, row{id: s.Name, cells: []string{clean(s.Name), p.service(s), took(s), clean(s.Needed)}})
	}
}

func (a *app) service(s cactus.Service) string {
	if s.State == "not_set_up" {
		return a.st.dim.Render("not set up")
	}
	return a.st.state(s.State)
}

func took(s cactus.Service) string {
	if s.State != "ok" {
		return "-"
	}
	return micros(s.TookMS * 1000)
}

func (p *stackPage) about(r row, w, _ int) string {
	d := p.last.(cactus.Stack)
	for _, s := range d.Services {
		if s.Name != r.id {
			continue
		}
		out := p.st.strong.Render(clean(s.Name)) + "\n\n" + p.facts(w, "state", p.service(s), "answered in", took(s), "needed for", clean(s.Needed), "platform", clean(d.Version))
		switch s.State {
		case "down":
			out += "\n\n" + p.st.bad.Render(wrap("Without it, this does not work: "+clean(s.Needed)+". The log of the API says why.", w))
		case "not_set_up":
			out += "\n\n" + p.st.dim.Render(wrap("It is optional. Without it, there is no "+clean(s.Needed)+".", w))
		}
		return out
	}
	return ""
}

func (p *stackPage) actions() []action {
	return []action{{key: "r", name: "refresh", run: p.load}}
}
