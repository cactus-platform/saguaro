package tui

import (
	"errors"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// dialog lies over the page, and gets everything that the user does.
type dialog interface {
	update(tea.Msg) tea.Cmd
	view(w int) string
	width() int
	place(x, y int) // where its text begins on the screen
}

type spot struct{ x, y int }

func (s *spot) place(x, y int) { s.x, s.y = x, y }

func (a *app) push(d dialog) { a.dialogs = append(a.dialogs, d) }

func (a *app) pop() {
	if n := len(a.dialogs); n > 0 {
		a.dialogs = a.dialogs[:n-1]
	}
}

// question is a dialog with fields.
type question struct {
	spot
	*app
	title, text string
	cli         func() string // the command that does the same
	form        *huh.Form
	submit      func() tea.Cmd
}

// ask shows fields, and calls submit when all are filled in.
func (a *app) ask(title, text string, cli func() string, submit func() tea.Cmd, fields ...huh.Field) tea.Cmd {
	keys := huh.NewDefaultKeyMap()
	q := &question{app: a, title: title, text: text, cli: cli, submit: submit,
		form: huh.NewForm(huh.NewGroup(fields...)).WithTheme(a.st.forms()).WithShowHelp(false).WithKeyMap(keys)}
	a.push(q)
	return q.form.Init()
}

func (q *question) width() int { return 72 }

func (q *question) update(m tea.Msg) tea.Cmd {
	if k, ok := m.(tea.KeyPressMsg); ok && k.String() == "esc" {
		q.pop()
		q.say("nothing was changed")
		return nil
	}
	f, cmd := q.form.Update(m)
	q.form = f.(*huh.Form)
	switch q.form.State {
	case huh.StateCompleted:
		q.pop()
		return q.submit()
	case huh.StateAborted:
		q.pop()
		return nil
	}
	return cmd
}

func (q *question) view(w int) string {
	parts := []string{q.st.title.Render(clean(q.title))}
	if q.text != "" {
		parts = append(parts, wrap(q.text, w))
	}
	same := ""
	if q.cli != nil {
		same = q.st.dim.Render(wrap("the same as: "+q.cli(), w))
	}
	q.form.WithWidth(w)
	fields := strings.TrimRight(q.form.View(), "\n ")
	if room := q.h - lipgloss.Height(strings.Join(append(parts, same), "\n")) - 6; lipgloss.Height(fields) > room { // it scrolls with the field in use
		q.form.WithHeight(max(room, 3))
		fields = strings.TrimRight(q.form.View(), "\n ")
	}
	parts = append(parts, "", fields, "")
	if same != "" {
		parts = append(parts, same)
	}
	return strings.Join(append(parts, q.st.dim.Render("enter next or confirm   shift+tab before   esc cancel")), "\n")
}

// confirm asks before run. With a name, that has to be typed.
func (a *app) confirm(title, text, name, cli string, run func() tea.Cmd) tea.Cmd {
	same := func() string { return cli }
	if name != "" {
		return a.ask(title, text, same, run, huh.NewInput().Title("Type "+clean(name)+" to confirm").Validate(func(s string) error {
			if strings.TrimSpace(s) != name {
				return errors.New("this is not the name")
			}
			return nil
		}))
	}
	yes := false
	return a.ask(title, text, same, func() tea.Cmd {
		if !yes {
			a.say("nothing was changed")
			return nil
		}
		return run()
	}, huh.NewConfirm().Affirmative("Yes").Negative("No").Value(&yes))
}

// item is one choice.
type item struct {
	name, note string
	off        string
	run        func() tea.Cmd
}

// chooser is a list to choose from, by typing or with the arrows.
type chooser struct {
	spot
	*app
	title  string
	items  []item
	filter textinput.Model
	at     int
	from   int // the first one shown
	typed  bool
	none   func() tea.Cmd // esc, instead of closing
}

const choices = 12

func (a *app) choose(title string, items []item) *chooser {
	c := &chooser{app: a, title: title, items: items, filter: textinput.New()}
	c.filter.Prompt, c.filter.Placeholder = "/ ", "type to search"
	c.filter.SetVirtualCursor(true)
	c.filter.Focus()
	a.push(c)
	return c
}

func (c *chooser) width() int { return 72 }

func (c *chooser) matches() (out []item) {
	words := strings.Fields(strings.ToLower(c.filter.Value()))
next:
	for _, i := range c.items {
		for _, w := range words {
			if !strings.Contains(strings.ToLower(i.name+" "+i.note), w) {
				continue next
			}
		}
		out = append(out, i)
	}
	return out
}

func (c *chooser) update(m tea.Msg) tea.Cmd {
	list := c.matches()
	pick := func(i int) tea.Cmd {
		if i < 0 || i >= len(list) {
			return nil
		}
		if list[i].off != "" {
			c.fail(errors.New(list[i].off))
			return nil
		}
		c.pop()
		return list[i].run()
	}
	switch m := m.(type) {
	case tea.KeyPressMsg:
		switch m.String() {
		case "esc":
			c.pop()
			if c.none != nil {
				return c.none()
			}
			return nil
		case "up", "shift+tab", "ctrl+p":
			c.at = max(c.at-1, 0)
			return nil
		case "down", "tab", "ctrl+n":
			c.at = min(c.at+1, max(len(list)-1, 0))
			return nil
		case "enter":
			return pick(c.at)
		}
	case tea.MouseWheelMsg:
		if m.Button == tea.MouseWheelUp {
			c.at = max(c.at-1, 0)
		} else {
			c.at = min(c.at+1, max(len(list)-1, 0))
		}
		return nil
	case tea.MouseClickMsg:
		if row := m.Y - c.y - 3; row >= 0 && row < choices && m.X >= c.x {
			return pick(c.from + row)
		}
		return nil
	}
	before := c.filter.Value()
	var cmd tea.Cmd
	c.filter, cmd = c.filter.Update(m)
	if c.filter.Value() != before {
		c.at = 0
	}
	return cmd
}

func (c *chooser) view(w int) string {
	c.filter.SetWidth(w - 4)
	list := c.matches()
	c.from = max(min(c.from, c.at), c.at-choices+1, 0)
	lines := []string{c.st.title.Render(c.title), c.filter.View(), ""}
	wide := 0
	for _, i := range list {
		wide = min(max(wide, ansi.StringWidth(clean(i.name))), w*2/3)
	}
	for n := c.from; n < min(len(list), c.from+choices); n++ {
		i := list[n]
		name := ansi.Truncate(clean(i.name), wide, "…")
		s := "  " + name + strings.Repeat(" ", wide-ansi.StringWidth(name)+2)
		note := clean(i.note)
		switch {
		case i.off != "":
			s = c.st.dim.Render(ansi.Truncate(s+clean(i.off), w, "…"))
		case n == c.at:
			s = c.st.pick.Render("> "+s[2:]) + ansi.Truncate(note, max(w-wide-4, 0), "…")
		default:
			s += c.st.dim.Render(ansi.Truncate(note, max(w-wide-4, 0), "…"))
		}
		lines = append(lines, s)
	}
	if len(list) == 0 {
		lines = append(lines, c.st.dim.Render("  nothing has this name"))
	}
	more := ""
	if len(list) > choices {
		more = "   " + plural(len(list), "choice")
	}
	return strings.Join(append(lines, "", c.st.dim.Render("enter choose   esc close"+more)), "\n")
}

// text shows something to read.
type text struct {
	spot
	*app
	title string
	body  string
	pane  viewport.Model
	acts  []action
}

func (a *app) tell(title, body string, acts ...action) tea.Cmd {
	a.push(&text{app: a, title: title, body: body, pane: viewport.New(), acts: acts})
	return nil
}

func (t *text) width() int { return 100 }

func (t *text) update(m tea.Msg) tea.Cmd {
	if k, ok := m.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "esc", "enter", "q":
			t.pop()
			return nil
		}
		for _, x := range t.acts {
			if x.key == k.String() {
				t.pop()
				return t.run(x)
			}
		}
	}
	var cmd tea.Cmd
	t.pane, cmd = t.pane.Update(m)
	return cmd
}

func (t *text) view(w int) string {
	body := ansi.Hardwrap(ansi.Wrap(t.body, w, ""), w, true)
	n := strings.Count(body, "\n") + 1
	t.pane.SetWidth(w)
	t.pane.SetHeight(min(n, t.h-10))
	t.pane.SetContent(body)
	foot := "esc close"
	if n > t.h-10 {
		foot += "   up/down scroll"
	}
	for _, x := range t.acts {
		foot += "   " + x.key + " " + x.name
	}
	return t.st.title.Render(clean(t.title)) + "\n\n" + strings.TrimRight(t.pane.View(), "\n") + "\n\n" + t.st.dim.Render(foot)
}

func (a *app) palette() tea.Cmd {
	var items []item
	for _, x := range a.commands() {
		i := item{name: x.name, note: x.key, off: x.off, run: x.run}
		if !a.may(x.need) {
			i.off = "needs " + x.need
		}
		items = append(items, i)
	}
	if l := a.top(); len(l.tabs) > 1 {
		for n, p := range l.tabs {
			items = append(items, item{name: "go to " + p.title(), note: string(rune('1' + n)), run: func() tea.Cmd { return a.tab(n) }})
		}
	}
	a.choose("What do you want to do?", items)
	return nil
}

func (a *app) help() tea.Cmd {
	var b strings.Builder
	line := func(k, s string) { b.WriteString(a.st.key.Render(pad(k, 14)) + s + "\n") }
	for _, x := range a.commands() {
		s := x.name
		if !a.may(x.need) {
			s += a.st.dim.Render("  (needs " + x.need + ")")
		}
		line(x.key, s)
	}
	line("1 to 9", "go to a tab, as left and right do")
	line("up, down, j, k", "move")
	line("tab", "go to the next part of the page")
	line("/", "filter a list")
	line(":", "find an action by its name")
	return a.tell("Keys", strings.TrimRight(b.String(), "\n"))
}

func pad(s string, w int) string { return s + strings.Repeat(" ", max(w-ansi.StringWidth(s), 0)) }

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strings.TrimSpace(count(uint64(n)) + " " + what + "s")
}
