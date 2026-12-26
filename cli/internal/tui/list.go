package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// row is one line of a list. Its cells may be coloured.
type row struct {
	id    string
	cells []string
	open  func() tea.Cmd // enter
}

// list is a table with a filter, that keeps the selected row when its data
// changes. On a wide terminal, side is next to it.
type list struct {
	a      *app
	head   []string
	rows   []row
	empty  string
	side   func(r row, w, h int) string
	grid   table.Model
	filter textinput.Model
	text   bool   // keys go to the filter
	chosen string // the id
	width  int    // of the table
}

func (a *app) newList(empty string, head ...string) *list {
	l := &list{a: a, head: head, empty: empty, grid: table.New(table.WithFocused(true)), filter: textinput.New()}
	l.filter.Prompt = "/ "
	return l
}

// sideFrom is the width from which there is a side panel.
const sideFrom = 110

func (l *list) shown() []row {
	f := strings.ToLower(strings.TrimSpace(l.filter.Value()))
	if f == "" {
		return l.rows
	}
	return slices.DeleteFunc(slices.Clone(l.rows), func(r row) bool {
		return !strings.Contains(strings.ToLower(ansi.Strip(strings.Join(r.cells, " "))), f)
	})
}

func (l *list) index(rows []row) int {
	return max(slices.IndexFunc(rows, func(r row) bool { return r.id == l.chosen }), 0)
}

// current returns the selected row.
func (l *list) current() (row, bool) {
	rows := l.shown()
	if len(rows) == 0 {
		return row{}, false
	}
	return rows[l.index(rows)], true
}

func (l *list) move(by int) {
	if rows := l.shown(); len(rows) > 0 {
		l.chosen = rows[min(max(l.index(rows)+by, 0), len(rows)-1)].id
	}
}

func (l *list) update(m tea.Msg) (tea.Cmd, bool) {
	if l.text {
		if k, ok := m.(tea.KeyPressMsg); ok {
			switch k.String() {
			case "esc":
				l.filter.SetValue("")
				fallthrough
			case "enter":
				l.text = false
				l.filter.Blur()
				return nil, true
			}
		}
		var cmd tea.Cmd
		l.filter, cmd = l.filter.Update(m)
		return cmd, true
	}
	switch m := m.(type) {
	case tea.KeyPressMsg:
		switch m.String() {
		case "up", "k":
			l.move(-1)
		case "down", "j":
			l.move(1)
		case "pgup":
			l.move(-10)
		case "pgdown":
			l.move(10)
		case "home", "g":
			l.move(-len(l.rows))
		case "end", "G":
			l.move(len(l.rows))
		case "/":
			l.text = true
			return l.filter.Focus(), true
		case "esc":
			if l.filter.Value() == "" {
				return nil, false
			}
			l.filter.SetValue("")
		case "enter":
			if r, ok := l.current(); ok && r.open != nil {
				return r.open(), true
			}
			return nil, false
		default:
			return nil, false
		}
		return nil, true
	case tea.MouseWheelMsg:
		if m.Button == tea.MouseWheelUp {
			l.move(-1)
		} else {
			l.move(1)
		}
		return nil, true
	case tea.MouseClickMsg:
		if m.X > l.width {
			return nil, false
		}
		for i, r := range l.shown() {
			if z := l.a.zones.Get("row:" + strconv.Itoa(i)); !z.IsZero() && z.StartY == m.Y {
				if l.chosen == r.id && r.open != nil {
					return r.open(), true
				}
				l.chosen = r.id
				return nil, true
			}
		}
	}
	return nil, false
}

func (l *list) view(w, h int) string {
	if l.side == nil || w < sideFrom {
		return l.table(w, h)
	}
	left := w * 3 / 5
	s := ""
	if r, ok := l.current(); ok {
		s = l.side(r, w-left-3, h)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, frame(l.table(left, h), left, h),
		l.a.bar(h), frame(s, w-left-3, h))
}

func (a *app) bar(h int) string {
	return lipgloss.NewStyle().Foreground(a.st.line).Render(strings.TrimSuffix(strings.Repeat(" │ \n", h), "\n"))
}

func (l *list) table(w, h int) string {
	l.width = w
	rows := l.shown()
	above := ""
	if l.text || l.filter.Value() != "" {
		l.filter.SetWidth(w - 20)
		above = l.filter.View() + l.a.st.dim.Render(fmt.Sprintf("  %d of %d", len(rows), len(l.rows))) + "\n"
		h--
	}
	if len(rows) == 0 {
		text := l.empty
		if len(l.rows) > 0 {
			text = "nothing matches"
		}
		return above + "\n" + l.a.st.dim.Render(wrap(text, w))
	}
	at := l.index(rows)
	cells := make([]table.Row, len(rows))
	wide := make([]int, len(l.head))
	for i, t := range l.head {
		wide[i] = len(t)
	}
	wide[0] += 2 // the mark of the selected row
	for i, r := range rows {
		cells[i] = make(table.Row, len(l.head))
		copy(cells[i], r.cells)
		mark := "  "
		if i == at {
			mark = "> "
			for n := range cells[i] {
				cells[i][n] = ansi.Strip(cells[i][n])
			}
		}
		cells[i][0] = mark + cells[i][0]
		for n, c := range cells[i] {
			wide[n] = max(wide[n], ansi.StringWidth(c))
		}
		cells[i][0] = l.a.zones.Mark("row:"+strconv.Itoa(i), cells[i][0])
	}
	columns := make([]table.Column, len(l.head))
	for i, c := range fit(wide, w) {
		title := l.head[i]
		if i == 0 {
			title = "  " + title
		}
		columns[i] = table.Column{Title: title, Width: c}
	}
	l.grid.SetStyles(table.Styles{Header: l.a.st.header.PaddingRight(2), Cell: lipgloss.NewStyle().PaddingRight(2), Selected: l.a.st.pick})
	l.grid.SetRows(nil) // the columns must not be narrower than the rows meanwhile
	l.grid.SetColumns(columns)
	l.grid.SetRows(cells)
	l.grid.SetWidth(w)
	l.grid.SetHeight(h)
	l.grid.SetCursor(at)
	return above + l.grid.View()
}

// fit takes space from the widest columns until all fit in w, with 2 cells after
// each. What does not fit at all is left out: the last columns.
func fit(wide []int, w int) []int {
	out := slices.Clone(wide)
	sum := func() (n int) {
		for _, c := range out {
			if c > 0 {
				n += c + 2
			}
		}
		return n
	}
	for sum() > w {
		i := 0
		for n := range out {
			if out[n] > out[i] {
				i = n
			}
		}
		if out[i] > 10 {
			out[i]--
			continue
		}
		last := len(out) - 1
		for last > 0 && out[last] == 0 {
			last--
		}
		if last == 0 {
			break
		}
		out[last] = 0
	}
	return out
}

// facts writes names and their values, for side panels.
func (a *app) facts(w int, pairs ...string) string {
	wide := 0
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			wide = max(wide, ansi.StringWidth(pairs[i]))
		}
	}
	var out []string
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			continue
		}
		for n, s := range strings.Split(wrap(pairs[i+1], w-wide-2), "\n") {
			name := ""
			if n == 0 {
				name = pairs[i]
			}
			out = append(out, a.st.dim.Render(pad(name, wide+2))+s)
		}
	}
	return strings.Join(out, "\n")
}

// listPage is a page that is a list.
type listPage struct {
	base
	*list
}

func (p *listPage) typing() bool                     { return p.list.text }
func (p *listPage) update(m tea.Msg) (tea.Cmd, bool) { return p.list.update(m) }
func (p *listPage) view(w, h int) string             { return p.list.view(w, h) }

func (p *listPage) search() action {
	return action{key: "/", name: "filter", run: func() tea.Cmd {
		p.list.text = true
		return p.list.filter.Focus()
	}}
}
