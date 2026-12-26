package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/cactus-platform/saguaro/cli/internal/flow"
	"github.com/cactus-platform/saguaro/cli/internal/ops"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

type flowData struct {
	Function cactus.FunctionDetail
	Calls    []string
	Other    *cactus.FunctionDetail // to compare with
}

// flowPage draws what a call of a function goes through.
type flowPage struct {
	base
	name  string
	steps []flow.Step
	at    int
	top   int    // the first line shown
	other string // the environment to compare with
	// call is laid over the steps, and took says how long each part of it was.
	call  *cactus.Call
	took  map[string]int64
	ended string // the step that ended it early
}

func (a *app) newFlow(name string) page { return &flowPage{base: base{app: a}, name: name} }

func (p *flowPage) title() string        { return "Flow" }
func (p *flowPage) every() time.Duration { return 15 * time.Second }

func (p *flowPage) read() func(context.Context) (any, error) {
	cl, id, env, name, other := p.cl, p.project.ID, p.env, p.name, p.other
	return func(ctx context.Context) (any, error) {
		f, err := cl.Function(ctx, id, env, name)
		if err != nil {
			return nil, err
		}
		seen, _ := cl.Map(ctx, cactus.Past{Project: id, Environment: env, Since: "24h"}) // there may be no history
		d := flowData{Function: f, Calls: ops.Called(seen, id, env, name)}
		if other != "" {
			o, err := cl.Function(ctx, id, other, name)
			if err != nil {
				return nil, fmt.Errorf("%s in %s: %w", name, other, err)
			}
			d.Other = &o
		}
		return d, nil
	}
}

func (p *flowPage) take(v any) {
	d := v.(flowData)
	p.steps = flow.Of(d.Function, d.Calls)
	p.at = min(p.at, len(p.steps)-1)
}

// differs reports whether a step is another one in the other environment.
func (p *flowPage) differs(i int) (other []string, yes bool) {
	d := p.last.(flowData)
	if d.Other == nil {
		return nil, false
	}
	s := p.steps[i]
	for _, o := range flow.Of(*d.Other, d.Calls) { // the calls are not a difference
		if o.Name == s.Name {
			return o.Lines, !slices.Equal(o.Lines, s.Lines)
		}
	}
	return nil, true
}

func (p *flowPage) update(m tea.Msg) (tea.Cmd, bool) {
	switch m := m.(type) {
	case tea.KeyPressMsg:
		switch m.String() {
		case "up", "k":
			p.at = max(p.at-1, 0)
			return nil, true
		case "down", "j":
			p.at = min(p.at+1, max(len(p.steps)-1, 0))
			return nil, true
		case "esc":
			if p.call != nil || p.other != "" {
				p.call, p.other = nil, ""
				p.have = false
				return p.load(), true
			}
		}
	case tea.MouseWheelMsg:
		if m.Button == tea.MouseWheelUp {
			p.at = max(p.at-1, 0)
		} else {
			p.at = min(p.at+1, max(len(p.steps)-1, 0))
		}
		return nil, true
	case tea.MouseClickMsg:
		for i := range p.steps {
			if p.zones.Get(fmt.Sprintf("step:%d", i)).InBounds(m) {
				p.at = i
				return nil, true
			}
		}
	}
	return nil, false
}

func (p *flowPage) view(w, h int) string {
	d := p.last.(flowData)
	if !d.Function.Known() {
		return "\n" + p.st.warn.Render("! ") + "The platform must be upgraded to show what a call goes through.\n\n" + p.facts(w, "routes", clean(strings.Join(d.Function.Routes, ", ")), "resources", resources(d.Function))
	}
	left := w
	if w >= sideFrom {
		left = min(w*3/5, 90)
	}
	past := false // after what ended the call
	reached := make([]bool, len(p.steps))
	for i, s := range p.steps {
		reached[i] = !past
		past = past || p.call != nil && s.Name == p.ended
	}
	lines, at := flow.Draw(p.steps, left, flow.Style{
		Note: func(i int) string { return p.note(i) },
		Step: func(i int, s string) string {
			s = printable(s)
			switch st := p.steps[i]; {
			case i == p.at:
				s = p.st.pick.Render(">" + s[1:])
			case p.call != nil && s != "" && !reached[i], st.Off:
				s = p.st.dim.Render(s)
			case p.call != nil && st.Name == p.ended && p.failed():
				s = p.st.bad.Render(s)
			case st.Warn:
				s = p.st.warn.Render(s)
			}
			if _, yes := p.differs(i); yes && i != p.at {
				s = p.st.warn.Render(s)
			}
			return p.zones.Mark(fmt.Sprintf("step:%d", i), s)
		},
	})
	head := p.headline(d, left)
	h -= lipgloss.Height(head)
	if p.at < len(at) {
		end := len(lines)
		if p.at+1 < len(at) {
			end = at[p.at+1]
		}
		p.top = max(min(p.top, at[p.at]-1), end-h, 0)
	}
	p.top = min(p.top, max(len(lines)-h, 0))
	s := head + "\n" + strings.Join(lines[p.top:min(len(lines), p.top+h)], "\n")
	if w < sideFrom {
		return s
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, frame(s, left, h+lipgloss.Height(head)), p.bar(h+1), frame(p.about(w-left-3), w-left-3, h))
}

// printable removes control characters and keeps the spaces of the drawing.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func (p *flowPage) failed() bool { return p.call.Failed != "" || p.call.Status >= 400 }

func (p *flowPage) headline(d flowData, w int) string {
	switch f := d.Function; {
	case p.call != nil:
		return p.st.accent.Render(ends(fmt.Sprintf("the call of %s: %d in %s", p.call.Time.Local().Format("15:04:05"), p.call.Status, micros(float64(p.call.Total))), "esc removes it", w))
	case p.other != "":
		return p.st.accent.Render(ends("compared with "+clean(p.other)+": ! marks what differs", "esc ends it", w))
	case f.File != "":
		return p.st.dim.Render(ends("", clean(fmt.Sprintf("%s:%d", f.File, f.Line)), w))
	}
	return ""
}

// note is what the end of the line of a step says.
func (p *flowPage) note(i int) string {
	s := p.steps[i]
	if _, yes := p.differs(i); yes {
		return "!"
	}
	if p.call == nil {
		return ""
	}
	var us int64
	timed := false
	for _, name := range s.Stages {
		if t, ok := p.took[name]; ok {
			us, timed = us+t, true
		}
	}
	out := ""
	if timed {
		out = micros(float64(us))
	}
	if s.Name == p.ended {
		out = strings.TrimSpace(fmt.Sprintf("%s ended here, %d", out, p.call.Status))
	}
	return out
}

func (p *flowPage) about(w int) string {
	if p.at >= len(p.steps) {
		return ""
	}
	s := p.steps[p.at]
	out := p.st.title.Render(s.Name) + "\n\n" + paragraph(strings.Join(s.Lines, "\n"), w) + "\n\n" + wrap(s.About, w)
	if s.Else != "" {
		out += "\n\n" + wrap("A call can end here, with "+s.Else+".", w)
	}
	if o, yes := p.differs(p.at); yes {
		out += "\n\n" + p.st.warn.Render("In "+clean(p.other)+":") + "\n" + paragraph(cmpOr(strings.Join(o, "\n"), "it does not have this step"), w)
	}
	if p.call != nil && s.Inside && s.Name != flow.Handler {
		out += "\n\n" + p.st.dim.Render(wrap("Its time is part of that of the handler.", w))
	}
	return out + "\n\n" + p.st.dim.Render(wrap(s.Doc, w))
}

func paragraph(s string, w int) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = printable(lines[i])
	}
	return wrap(strings.Join(lines, "\n"), w)
}

func (p *flowPage) actions() []action {
	return []action{
		{key: "c", name: "call", need: "function.invoke", run: func() tea.Cmd { return p.invoke(p.name) }},
		{key: "t", name: "last calls", need: "telemetry.read", run: p.overlay},
		{key: "e", name: "compare", run: func() tea.Cmd { return p.compareWith() }},
		{key: "enter", name: "explain the step", hidden: true, run: func() tea.Cmd {
			return p.tell(p.name, p.about(90))
		}},
	}
}

// overlay asks for a call to lay over the steps.
func (p *flowPage) overlay() tea.Cmd {
	id, env := p.project.ID, p.env
	return fetch(p.app, "reading the last calls", func(ctx context.Context) ([]cactus.Call, error) {
		return p.cl.Calls(ctx, cactus.Past{Project: id, Environment: env, Function: p.name, Since: "24h", Limit: 50})
	}, func(calls []cactus.Call) tea.Cmd {
		var items []item
		for _, c := range calls {
			items = append(items, item{name: fmt.Sprintf("%s  %d  %s", c.Time.Local().Format("15:04:05"), c.Status, micros(float64(c.Total))), note: clean(strings.TrimSpace(c.Start + " " + c.ErrorCode)), run: func() tea.Cmd {
				return fetch(p.app, "reading the call", func(ctx context.Context) ([]cactus.Span, error) {
					spans, err := p.cl.Trace(ctx, c.Invocation)
					if err != nil {
						return nil, nil // not every call has a trace
					}
					return spans, nil
				}, func(spans []cactus.Span) tea.Cmd { p.lay(c, spans); return nil })
			}})
		}
		if len(items) == 0 {
			return p.tell(p.name, "It was not called in the last 24 hours.")
		}
		p.choose("Which call?", items)
		return nil
	})
}

// lay puts a call over the steps.
func (p *flowPage) lay(c cactus.Call, spans []cactus.Span) {
	p.call, p.took, p.ended = &c, map[string]int64{}, ""
	for _, s := range spans {
		if s.Invocation == c.Invocation && s.Name != s.Function {
			p.took[s.Name] = s.Took
		}
	}
	if len(p.took) == 0 && c.Handler > 0 && c.Failed == "" {
		p.took["handler"] = c.Handler
	}
	if c.Start == "cache" {
		p.ended = flow.Cache
		return
	}
	for _, s := range p.steps {
		if c.Failed != "" && slices.Contains(s.Stages, c.Failed) {
			p.ended = s.Name
			return
		}
	}
	switch {
	case c.Status == 401:
		p.ended = flow.Auth
	case c.Status == 504:
		p.ended = flow.Handler
	case c.Status >= 500:
		p.ended = flow.Handler
	}
}

func (p *flowPage) compareWith() tea.Cmd {
	return p.pickOther(func(env string) tea.Cmd {
		p.other, p.have = env, false
		return p.load()
	})
}

// compare opens the flow of a function next to the one of another environment.
func (a *app) compare(name string) tea.Cmd {
	return a.pickOther(func(env string) tea.Cmd {
		cmd := a.openFunction(name, "")
		p := a.page().(*flowPage)
		p.other = env
		p.loading = false
		a.leave()
		return tea.Batch(cmd, a.show())
	})
}

func (a *app) pickOther(next func(env string) tea.Cmd) tea.Cmd {
	id, env := a.project.ID, a.env
	return fetch(a, "asking for the environments", func(ctx context.Context) ([]cactus.Environment, error) {
		return a.cl.Environments(ctx, id)
	}, func(all []cactus.Environment) tea.Cmd {
		var items []item
		for _, e := range all {
			if e.Name != env {
				items = append(items, item{name: e.Name, note: serving(e), run: func() tea.Cmd { return next(e.Name) }})
			}
		}
		if len(items) == 0 {
			a.fail(fmt.Errorf("there is no other environment to compare with"))
			return nil
		}
		a.choose("Compare "+env+" with", items)
		return nil
	})
}

// settingsOf is the page that lists what a function declares.
type functionSettings struct {
	base
	name string
}

func (a *app) newFunctionSettings(name string) page {
	return &functionSettings{base{app: a}, name}
}

func (p *functionSettings) title() string        { return "Settings" }
func (p *functionSettings) every() time.Duration { return 0 }
func (p *functionSettings) read() func(context.Context) (any, error) {
	cl, id, env, name := p.cl, p.project.ID, p.env, p.name
	return func(ctx context.Context) (any, error) { return cl.Function(ctx, id, env, name) }
}

func (p *functionSettings) view(w, _ int) string {
	f := p.last.(cactus.FunctionDetail)
	or := func(s, none string) string { return clean(cmpOr(s, none)) }
	where := ""
	if f.File != "" {
		where = fmt.Sprintf("%s:%d", f.File, f.Line)
	}
	const platform = "that of the platform"
	return "\n" + p.facts(w,
		"description", clean(f.Description), "source", clean(where), "version", clean(f.Version),
		"routes", or(strings.Join(f.Routes, ", "), "none, it is called by its name"),
		"visible to", clean(strings.Join(f.Visibility, ", ")), "rights", clean(strings.Join(f.Scopes, ", ")),
		"network", or(f.Network, "isolated"), "isolation", or(f.Isolation, platform), "warm", fmt.Sprint(f.Warm),
		"memory", or(f.Resources.Memory, platform), "cpu", or(f.Resources.CPU, platform), "timeout", or(f.Resources.Timeout, platform),
		"at a time", or(zero(f.Resources.MaxConcurrency), "no limit"), "cache", or(f.Cache, "off"), "auth", or(f.Auth, "none"),
		"middlewares", or(strings.Join(f.Middlewares, ", "), "none")) +
		"\n\n" + p.st.dim.Render(wrap("They are in the code, next to the function. Deploy to change them.", w))
}

func zero(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}
