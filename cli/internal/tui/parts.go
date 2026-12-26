package tui

import (
	"context"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// parted is a page of several, one at a time: tab goes to the next.
type parted struct {
	base
	name  string
	parts []page
	at    int
}

func (p *parted) part() page                               { return p.parts[p.at] }
func (p *parted) title() string                            { return p.name }
func (p *parted) read() func(context.Context) (any, error) { return p.part().read() }
func (p *parted) every() time.Duration                     { return p.part().every() }
func (p *parted) take(v any)                               { p.part().take(v) }
func (p *parted) state() *feed                             { return p.part().state() }

func (p *parted) typing() bool {
	t, ok := p.part().(typer)
	return ok && t.typing()
}

func (p *parted) actions() []action {
	return append(p.part().actions(), action{key: "tab", name: "next part", hidden: true, run: func() tea.Cmd { return p.to((p.at + 1) % len(p.parts)) }},
		action{key: "shift+tab", name: "part before", hidden: true, run: func() tea.Cmd { return p.to((p.at + len(p.parts) - 1) % len(p.parts)) }})
}

func (p *parted) to(i int) tea.Cmd {
	p.at = i
	return p.show()
}

func (p *parted) update(m tea.Msg) (tea.Cmd, bool) {
	if c, ok := m.(tea.MouseClickMsg); ok {
		for i := range p.parts {
			if p.zones.Get("part:" + strconv.Itoa(i)).InBounds(c) {
				return p.to(i), true
			}
		}
	}
	return p.part().update(m)
}

func (p *parted) view(w, h int) string {
	names := make([]string, len(p.parts))
	for i, q := range p.parts {
		s := q.title()
		if i == p.at {
			s = p.st.title.Underline(true).Render(s)
		} else {
			s = p.st.dim.Render(s)
		}
		names[i] = p.zones.Mark("part:"+strconv.Itoa(i), s)
	}
	return ends(strings.Join(names, "   "), p.st.dim.Render("tab"), w) + "\n" + p.body(p.part(), w, h-1)
}

// waiting is why an action cannot be used while a list is empty.
func waiting(ok bool, what string) string {
	if ok {
		return ""
	}
	return "there is no " + what
}
