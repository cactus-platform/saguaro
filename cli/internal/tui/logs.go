package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

const keepLines = 5000

// logsPage follows the output of functions.
type logsPage struct {
	base
	function, level string
	fixed           bool // the page is that of one function
	filter          textinput.Model
	text            bool // keys go to the filter
	lines           []cactus.LogLine
	paused          bool
	at              int // the selected line while paused, among the shown ones
	seen            map[string]bool
	from            context.Context
	height          int
}

func (a *app) newLogs(function string) page {
	p := &logsPage{base: base{app: a}, function: function, fixed: function != "", filter: textinput.New(), seen: map[string]bool{}}
	p.filter.Prompt = "/ "
	return p
}

func (p *logsPage) title() string { return "Logs" }
func (p *logsPage) typing() bool  { return p.text }

// more is what the stream brought, or how it ended.
type more struct {
	page  *logsPage
	from  context.Context
	lines []cactus.LogLine
	next  tea.Cmd
}

func (p *logsPage) start(ctx context.Context) tea.Cmd {
	p.lines, p.err, p.from = nil, nil, ctx
	f := cactus.LogFilter{Project: p.project.ID, Environment: p.env, Function: p.function, Level: p.level, Backlog: 200}
	cl := p.cl
	ch := make(chan cactus.LogLine, 256)
	end := make(chan error, 1)
	go func() {
		end <- cl.Logs(ctx, f, true, 0, func(l cactus.LogLine) {
			select {
			case ch <- l:
			case <-ctx.Done():
			}
		})
	}()
	var wait tea.Cmd
	wait = func() tea.Msg {
		var got []cactus.LogLine
		select {
		case l := <-ch:
			got = append(got, l)
		case err := <-end:
			return then(func() tea.Cmd {
				if p.from == ctx && ctx.Err() == nil {
					p.err = err
				}
				return nil
			})
		}
		// A busy project writes faster than anyone reads: draw what came in one go.
		for t := time.After(50 * time.Millisecond); len(got) < keepLines; {
			select {
			case l := <-ch:
				got = append(got, l)
				continue
			case <-t:
			}
			break
		}
		return then(func() tea.Cmd {
			if p.from != ctx {
				return nil
			}
			p.add(got)
			return wait
		})
	}
	return wait
}

func (p *logsPage) add(got []cactus.LogLine) {
	for _, l := range got {
		p.seen[l.Function] = true
	}
	p.lines = append(p.lines, got...)
	if drop := len(p.lines) - keepLines; drop > 0 {
		p.lines = slices.Clone(p.lines[drop:])
		if p.paused {
			p.at = max(p.at-drop, 0)
		}
	}
}

func (p *logsPage) shown() []cactus.LogLine {
	f := strings.ToLower(strings.TrimSpace(p.filter.Value()))
	if f == "" {
		return p.lines
	}
	return slices.DeleteFunc(slices.Clone(p.lines), func(l cactus.LogLine) bool {
		return !strings.Contains(strings.ToLower(l.Function+" "+l.Message), f)
	})
}

func (p *logsPage) update(m tea.Msg) (tea.Cmd, bool) {
	if p.text {
		if k, ok := m.(tea.KeyPressMsg); ok && (k.String() == "enter" || k.String() == "esc") {
			if k.String() == "esc" {
				p.filter.SetValue("")
			}
			p.text = false
			p.filter.Blur()
			return nil, true
		}
		var cmd tea.Cmd
		p.filter, cmd = p.filter.Update(m)
		p.at = max(len(p.shown())-1, 0)
		return cmd, true
	}
	move := func(by int) {
		n := len(p.shown())
		if !p.paused {
			p.paused, p.at = true, n-1
		}
		p.at = max(min(p.at+by, n-1), 0)
		if by > 0 && p.at >= n-1 {
			p.paused = false
		}
	}
	switch m := m.(type) {
	case tea.KeyPressMsg:
		switch m.String() {
		case "up", "k":
			move(-1)
		case "down", "j":
			move(1)
		case "pgup":
			move(-p.height)
		case "pgdown":
			move(p.height)
		case "home", "g":
			move(-keepLines)
		case "end", "G":
			move(keepLines)
		case "esc":
			switch {
			case p.paused:
				p.paused = false
			case p.filter.Value() != "":
				p.filter.SetValue("")
			default:
				return nil, false
			}
		default:
			return nil, false
		}
		return nil, true
	case tea.MouseWheelMsg:
		if m.Button == tea.MouseWheelUp {
			move(-3)
		} else {
			move(3)
		}
		return nil, true
	}
	return nil, false
}

func (p *logsPage) view(w, h int) string {
	var head []string
	if p.function != "" && !p.fixed {
		head = append(head, "function "+clean(p.function))
	}
	if p.level != "" {
		head = append(head, "level "+p.level)
	}
	switch {
	case p.text:
		p.filter.SetWidth(w / 2)
		head = append(head, p.filter.View())
	case p.filter.Value() != "":
		head = append(head, "with "+clean(p.filter.Value()))
	}
	state := p.st.good.Render("following")
	if p.paused {
		state = p.st.warn.Render("paused")
	}
	if p.err != nil {
		state = p.st.bad.Render("ended")
	}
	top := ends(p.st.dim.Render(cmpOr(strings.Join(head, ", "), "all lines")), state, w)
	h--
	if p.err != nil {
		return top + "\n\n" + p.problem(p.err, w)
	}
	lines := p.shown()
	if len(lines) == 0 {
		return top + "\n\n" + p.st.dim.Render("nothing was written yet; new lines appear here")
	}
	p.height = h
	last := len(lines) - 1
	at := last
	if p.paused {
		at = min(p.at, last)
	}
	from := max(min(at-h/2, len(lines)-h), 0)
	if !p.paused {
		from = max(len(lines)-h, 0)
	}
	out := []string{top}
	for i := from; i < min(from+h, len(lines)); i++ {
		s := p.line(lines[i], w)
		if p.paused && i == at {
			s = p.st.pick.Render("> " + ansi.Strip(s))
		} else {
			s = "  " + s
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func (a *app) line(l cactus.LogLine, w int) string {
	message := clean(l.Message)
	switch strings.ToLower(l.Level) {
	case "error", "fatal", "critical":
		message = a.st.bad.Render(message)
	case "warn", "warning":
		message = a.st.warn.Render(message)
	}
	return ansi.Truncate(a.st.dim.Render(l.Time.Local().Format("15:04:05"))+" "+a.st.accent.Render(pad(ansi.Truncate(clean(l.Function), 12, "…"), 12))+" "+message, w-2, "…")
}

func (p *logsPage) actions() []action {
	pause := "pause"
	if p.paused {
		pause = "follow"
	}
	lines := p.shown()
	off := "pause and choose a line first"
	var l cactus.LogLine
	if p.paused && p.at < len(lines) {
		if l, off = lines[p.at], ""; l.Invocation == "" {
			off = "this line belongs to no call"
		}
	}
	acts := []action{
		{key: "space", name: pause, run: func() tea.Cmd { p.paused, p.at = !p.paused, max(len(p.shown())-1, 0); return nil }},
		{key: "/", name: "search", run: func() tea.Cmd { p.text = true; return p.filter.Focus() }},
		{key: "v", name: "level", run: p.pickLevel},
		{key: "f", name: "function", hidden: p.fixed, run: func() tea.Cmd { return p.pickFunction(p.function, p.only) }},
		{key: "enter", name: "its call", need: "telemetry.read", off: off, run: func() tea.Cmd { return p.openTrace(l.Invocation) }},
		{key: "y", name: "read the whole line", hidden: true, off: strings.Replace(off, "this line belongs to no call", "", 1), run: func() tea.Cmd {
			return p.tell(l.Function+", "+l.Time.Local().Format(time.DateTime), paragraph(l.Message, 90))
		}},
	}
	if p.fixed {
		acts = slices.Delete(acts, 3, 4)
	}
	return acts
}

func (p *logsPage) only(name string) tea.Cmd {
	p.function, p.paused = name, false
	return p.show()
}

func (p *logsPage) pickLevel() tea.Cmd {
	var items []item
	for _, l := range []string{"", "error", "warn", "info", "debug"} {
		items = append(items, item{name: cmpOr(l, "all"), run: func() tea.Cmd { p.level, p.paused = l, false; return p.show() }})
	}
	p.choose("Which level? Only lines that are JSON have one.", items)
	return nil
}

// pickFunction asks for a function of the environment, or all of them.
func (a *app) pickFunction(now string, next func(string) tea.Cmd) tea.Cmd {
	id, env := a.project.ID, a.env
	return fetch(a, "asking for the functions", func(ctx context.Context) ([]cactus.FunctionDetail, error) {
		return a.cl.Functions(ctx, id, env, false)
	}, func(all []cactus.FunctionDetail) tea.Cmd {
		items := []item{{name: "all functions", run: func() tea.Cmd { return next("") }}}
		for _, f := range all {
			note := ""
			if f.Name == now {
				note = "shown now"
			}
			items = append(items, item{name: f.Name, note: note, run: func() tea.Cmd { return next(f.Name) }})
		}
		a.choose(fmt.Sprintf("Which function of %s?", env), items)
		return nil
	})
}
