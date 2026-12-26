// Package tui is the terminal interface of Cactus, "cactus ui".
//
// One model, app, holds where the user is: a stack of levels, each with tabs. A
// tab is a page. Pages never block: they return what to ask the platform, and get
// the answer as a message. Only the page that is visible asks.
package tui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	zone "github.com/lrstanley/bubblezone/v2"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	"github.com/cactus-platform/saguaro/cli/internal/selection"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// Options say where the TUI starts and what it may use.
type Options struct {
	Client   *cactus.Client
	Platform string // its name: the profile, or the host
	// Profiles are the other platforms, and Connect opens one.
	Profiles []string
	Connect  func(profile string) (*cactus.Client, error)
	Getenv   func(string) string
	Dir      string // the directory to deploy

	// Project goes to a project at once, and OnPlatform to the platform. Without
	// them, the TUI asks.
	Project     string
	Environment string
	OnPlatform  bool

	Mouse bool
	// Program is given to Bubble Tea, for tests.
	Program []tea.ProgramOption
}

// Run shows the TUI until the user leaves it.
func Run(ctx context.Context, o Options) error {
	a := newApp(ctx, o)
	defer a.close()
	_, err := tea.NewProgram(a, append([]tea.ProgramOption{tea.WithContext(ctx)}, o.Program...)...).Run()
	if errors.Is(err, tea.ErrInterrupted) || ctx.Err() != nil {
		return nil
	}
	return err
}

// page is a tab, or what opens from one.
type page interface {
	title() string
	// read returns what asks the platform, without touching the page: it runs next
	// to it. nil means that there is nothing to ask.
	read() func(context.Context) (any, error)
	every() time.Duration // 0 asks once
	take(any)             // the answer of read
	// update handles a key or a click, and says whether it did.
	update(tea.Msg) (tea.Cmd, bool)
	view(w, h int) string
	actions() []action
	state() *feed
}

// streamer is a page that is told things without asking.
type streamer interface {
	start(ctx context.Context) tea.Cmd
}

// typer is a page where keys may be text.
type typer interface{ typing() bool }

// feed is how fresh the data of a page is.
type feed struct {
	have    bool
	loading bool
	at      time.Time
	err     error
	last    any
	same    int // answers in a row that brought nothing new
	fails   int
}

func (f *feed) state() *feed { return f }

// base answers for what a page does not have.
type base struct {
	*app
	feed
}

func (base) read() func(context.Context) (any, error) { return nil }
func (base) every() time.Duration                     { return 0 }
func (base) take(any)                                 {}
func (base) update(tea.Msg) (tea.Cmd, bool)           { return nil, false }
func (base) actions() []action                        { return nil }

// action is something that the user can do, by its key or by its name.
type action struct {
	key, name string
	need      string // the right that it needs
	off       string // why it is not possible now
	hidden    bool   // left out of the bottom line
	run       func() tea.Cmd
}

type level struct {
	name string
	tabs []page
	at   int
}

func (l *level) page() page { return l.tabs[l.at] }

type app struct {
	ctx    context.Context
	stop   context.CancelFunc
	opt    Options
	cl     *cactus.Client
	st     theme
	zones  *zone.Manager
	w, h   int
	levels []*level
	// project and env are where the project level is.
	project cactus.Project
	env     string
	stages  []string
	dialogs []dialog

	me      cactus.Me
	meKnown bool
	blurred bool
	note    string
	bad     bool
	shipped *deployPage // the last deployment made here

	seen  context.Context // ends when the visible page changes
	leave context.CancelFunc
	gen   int // of the visible page
	now   func() time.Time
	after func(time.Duration, tea.Msg) tea.Cmd
}

func newApp(ctx context.Context, o Options) *app {
	a := &app{opt: o, cl: o.Client, zones: zone.New(), st: newTheme(true), now: time.Now, after: later}
	a.ctx, a.stop = context.WithCancel(ctx)
	a.seen, a.leave = context.WithCancel(a.ctx)
	return a
}

func (a *app) close() {
	a.stop()
	a.zones.Close()
}

func later(d time.Duration, m tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return m })
}

// Messages.
type (
	// loaded is the answer to what a page asked.
	loaded struct {
		page page
		gen  int
		data any
		err  error
	}
	poll  struct{ gen int }
	clock struct{}
	// then runs in the program, with what something in the background found.
	then func() tea.Cmd
)

func (a *app) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, a.after(time.Second, clock{}), a.whoAmI(), a.begin())
}

func (a *app) whoAmI() tea.Cmd {
	cl := a.cl
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(a.ctx, patience)
		defer cancel()
		me, err := cl.Me(ctx)
		return then(func() tea.Cmd {
			if err == nil && cl == a.cl {
				a.me, a.meKnown = me, true
			}
			return nil
		})
	}
}

const patience = 30 * time.Second

// may reports whether the user has a right somewhere. The API decides for real.
func (a *app) may(right string) bool {
	return right == "" || !a.meKnown || len(a.me.Actions) == 0 || slices.ContainsFunc(a.me.Actions, func(s string) bool {
		return s == right || strings.HasSuffix(s, "."+right)
	})
}

func (a *app) top() *level {
	if len(a.levels) == 0 {
		return nil
	}
	return a.levels[len(a.levels)-1]
}

func (a *app) page() page {
	if l := a.top(); l != nil {
		return l.page()
	}
	return nil
}

// open goes down a level.
func (a *app) open(name string, tabs ...page) tea.Cmd {
	a.levels = append(a.levels, &level{name: name, tabs: tabs})
	return a.show()
}

// back goes up a level.
func (a *app) back() tea.Cmd {
	if len(a.levels) < 2 {
		return nil
	}
	a.levels = a.levels[:len(a.levels)-1]
	return a.show()
}

func (a *app) tab(i int) tea.Cmd {
	l := a.top()
	if l == nil || i < 0 || i >= len(l.tabs) || i == l.at {
		return nil
	}
	l.at = i
	return a.show()
}

// tabNamed goes to a tab of the project level, from anywhere.
func (a *app) tabNamed(name string) tea.Cmd {
	for n := len(a.levels) - 1; n >= 0; n-- {
		for i, p := range a.levels[n].tabs {
			if p.title() == name {
				a.levels = a.levels[:n+1]
				a.levels[n].at = i
				return a.show()
			}
		}
	}
	return nil
}

// show makes the page that is on top now the one that asks.
func (a *app) show() tea.Cmd {
	a.leave()
	a.seen, a.leave = context.WithCancel(a.ctx)
	a.gen++
	p := a.page()
	if p == nil {
		return nil
	}
	p.state().loading, p.state().same, p.state().fails = false, 0, 0
	var start tea.Cmd
	if s, ok := p.(streamer); ok {
		start = s.start(a.seen)
	}
	return tea.Batch(start, a.load())
}

// load asks what the visible page wants to know.
func (a *app) load() tea.Cmd {
	p := a.page()
	if p == nil || p.state().loading {
		return nil
	}
	read := p.read()
	if read == nil {
		return nil
	}
	p.state().loading = true
	gen, seen := a.gen, a.seen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(seen, patience)
		defer cancel()
		data, err := read(ctx)
		return loaded{p, gen, data, err}
	}
}

func (a *app) loaded(m loaded) tea.Cmd {
	if m.gen != a.gen {
		return nil
	}
	f := m.page.state()
	f.loading = false
	if f.err = m.err; m.err != nil {
		f.fails++
	} else {
		f.fails = 0
		if f.have && reflect.DeepEqual(f.last, m.data) {
			f.same++
		} else {
			f.same = 0
		}
		f.last, f.have, f.at = m.data, true, a.now()
		m.page.take(m.data)
	}
	every := m.page.every()
	if every == 0 {
		return nil
	}
	return a.after(every<<max(min(f.same/5, 2), min(f.fails, 3)), poll{a.gen})
}

// do runs something that changes the platform, and tells how it went.
func (a *app) do(what string, run func(context.Context) (string, error), next func() tea.Cmd) tea.Cmd {
	a.say(what + "...")
	return func() tea.Msg {
		text, err := run(a.ctx)
		return then(func() tea.Cmd {
			if err != nil {
				a.fail(err)
				return nil
			}
			a.say(text)
			var cmd tea.Cmd
			if next != nil {
				cmd = next()
			}
			return tea.Batch(cmd, a.load())
		})
	}
}

// fetch reads something once, for what to do next.
func fetch[T any](a *app, what string, read func(context.Context) (T, error), next func(T) tea.Cmd) tea.Cmd {
	a.say(what + "...")
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(a.ctx, patience)
		defer cancel()
		v, err := read(ctx)
		return then(func() tea.Cmd {
			if err != nil {
				a.fail(err)
				return nil
			}
			a.say("")
			return next(v)
		})
	}
}

func (a *app) say(s string)   { a.note, a.bad = s, false }
func (a *app) fail(err error) { a.note, a.bad = a.explain(err), true }

func (a *app) Update(m tea.Msg) (tea.Model, tea.Cmd) { return a, a.handle(m) }

func (a *app) handle(m tea.Msg) tea.Cmd {
	switch m := m.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = m.Width, m.Height
		return nil
	case tea.BackgroundColorMsg:
		a.st = newTheme(m.IsDark())
		return nil
	case tea.BlurMsg:
		a.blurred = true
		return nil
	case tea.FocusMsg:
		was := a.blurred
		if a.blurred = false; was {
			return a.load()
		}
		return nil
	case clock:
		return a.after(time.Second, clock{})
	case loaded:
		return a.loaded(m)
	case poll:
		if m.gen != a.gen || a.blurred { // the focus asks again
			return nil
		}
		return a.load()
	case then:
		return m()
	case tea.KeyPressMsg:
		if m.String() == "ctrl+c" {
			return a.quit()
		}
	}
	if n := len(a.dialogs); n > 0 {
		d := a.dialogs[n-1]
		return d.update(m)
	}
	p := a.page()
	if p == nil {
		return nil
	}
	if t, ok := p.(typer); ok && t.typing() {
		cmd, _ := p.update(m)
		return cmd
	}
	switch m := m.(type) {
	case tea.KeyPressMsg:
		a.say("")
		if cmd, ok := p.update(m); ok {
			return cmd
		}
		return a.key(m.String())
	case tea.MouseClickMsg:
		if m.Button != tea.MouseLeft {
			return nil
		}
		for i := range a.top().tabs {
			if a.zones.Get("tab:" + strconv.Itoa(i)).InBounds(m) {
				return a.tab(i)
			}
		}
	}
	cmd, _ := p.update(m)
	return cmd
}

// key does what a key means on every page.
func (a *app) key(k string) tea.Cmd {
	for _, x := range a.commands() {
		if x.key == k {
			return a.run(x)
		}
	}
	l := a.top()
	switch k {
	case "left", "h", "[":
		return a.tab(l.at - 1)
	case "right", "l", "]":
		return a.tab(l.at + 1)
	case ":":
		return a.palette()
	case "?":
		return a.help()
	}
	if n, err := strconv.Atoi(k); err == nil {
		return a.tab(n - 1)
	}
	return nil
}

func (a *app) run(x action) tea.Cmd {
	switch {
	case !a.may(x.need):
		a.fail(fmt.Errorf("you may not do this: it needs %s", x.need))
		return nil
	case x.off != "":
		a.fail(errors.New(x.off))
		return nil
	}
	return x.run()
}

// commands are the actions of the page, then those that are always there.
func (a *app) commands() []action {
	var all []action
	if p := a.page(); p != nil {
		all = p.actions()
	}
	all = append(all,
		action{key: "r", name: "refresh", hidden: true, run: func() tea.Cmd { return a.load() }},
		action{key: "O", name: "change project", hidden: true, run: a.pickProject},
		action{key: "P", name: "change platform", hidden: true, run: a.pickPlatform},
	)
	if a.inProject() {
		all = append(all,
			action{key: "E", name: "change environment", hidden: true, run: a.pickEnvironment},
			action{key: "U", name: "remember this project for the commands (cactus project use)", hidden: true, run: a.remember},
			action{key: "D", name: "deploy the directory", need: "project.deploy", hidden: true, run: a.deploy})
	}
	if len(a.levels) > 1 {
		all = append(all, action{key: "esc", name: "back", hidden: true, run: a.back})
	}
	return append(all, action{key: "q", name: "quit", hidden: true, run: a.quit})
}

func (a *app) inProject() bool { return len(a.levels) > 1 }

func (a *app) quit() tea.Cmd {
	if a.inProject() {
		// Only a convenience for the next start.
		_ = selection.Leave(a.opt.Getenv, a.cl.BaseURL, selection.Place{Selection: a.selected(), Tab: a.levels[1].page().title()})
	}
	a.stop()
	return tea.Quit
}

func (a *app) selected() selection.Selection {
	return selection.Selection{ID: a.project.ID, Name: a.project.Name, Environment: a.env}
}

func (a *app) remember() tea.Cmd {
	if err := selection.Save(a.opt.Getenv, a.cl.BaseURL, a.selected()); err != nil {
		a.fail(err)
	} else {
		a.say("the commands now use " + a.selected().String())
	}
	return nil
}

// cli writes the command that does the same, for the project here.
func (a *app) cli(args ...string) string {
	out := "cactus"
	for _, s := range args {
		if s == "" || strings.ContainsAny(s, " '\"?&*$<>|;()#`\\") {
			s = "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
		out += " " + s
	}
	return out
}

func (a *app) cliHere(args ...string) string {
	return a.cli(append(args, "--project", a.project.Name)...)
}

// explain says what an error means, and what may help.
func (a *app) explain(err error) string {
	var api *cactus.APIError
	switch {
	case errors.As(err, &api):
		switch {
		case api.Status == 401:
			return "this token is not valid (any more): cactus login"
		case api.Code == "history_off":
			return "this platform keeps no history: an administrator has to set up ClickHouse"
		case api.NoRoute(), api.Status == 403 && api.Message == "":
			return ops.Why(err)
		case api.Status == 403:
			return "not allowed: " + clean(api.Message)
		}
		return clean(api.Message)
	case errors.Is(err, context.DeadlineExceeded):
		return "the platform does not answer"
	}
	return clean(err.Error())
}

// clean makes one line of what others wrote.
func clean(s string) string {
	return strings.Join(strings.Fields(output.Clean(s)), " ")
}

func (a *app) View() tea.View {
	v := tea.NewView(a.zones.Scan(a.screen()))
	if n := len(a.dialogs); n > 0 && a.fits() {
		d := a.dialogs[n-1]
		box := a.st.box.Render(d.view(min(a.w-6, d.width())))
		x, y := max((a.w-lipgloss.Width(box))/2, 0), max((a.h-lipgloss.Height(box))/3, 0)
		d.place(x+2, y+1)
		v.SetContent(lipgloss.NewCompositor(lipgloss.NewLayer(v.Content), lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render())
	}
	v.AltScreen, v.ReportFocus = true, true
	v.WindowTitle = "cactus " + a.opt.Platform
	if a.opt.Mouse {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

const minWidth, minHeight = 80, 24

func (a *app) fits() bool { return a.w >= minWidth && a.h >= minHeight }

func (a *app) screen() string {
	if a.w == 0 {
		return ""
	}
	if !a.fits() {
		return lipgloss.Place(a.w, a.h, lipgloss.Center, lipgloss.Center, fmt.Sprintf("%d x %d is needed", minWidth, minHeight))
	}
	body := ""
	if p := a.page(); p != nil {
		body = a.body(p, a.w-2, a.h-3)
	}
	body = frame(body, a.w-2, a.h-3)
	return a.header() + "\n" + a.tabs() + "\n" + lipgloss.NewStyle().MarginLeft(1).Render(body) + "\n" + a.footer()
}

// body is the page, or why there is none.
func (a *app) body(p page, w, h int) string {
	f := p.state()
	switch {
	case p.read() == nil || f.have:
		return p.view(w, h)
	case f.err != nil:
		return "\n" + a.problem(f.err, w)
	}
	return "\n" + a.st.dim.Render("loading...")
}

// problem explains an error in place of what it hides.
func (a *app) problem(err error, w int) string {
	s := a.st.warn.Render("! ") + wrap(a.explain(err), w-2)
	var api *cactus.APIError
	if errors.As(err, &api) && api.Code == "history_off" && a.may("platform.admin") {
		s += "\n\n" + a.st.dim.Render(wrap("Calls, graphs and the map need it. Set the address of ClickHouse for the API, then keep calls with:", w)) +
			"\n  " + a.cli("settings", "set", "telemetry.calls_keep", "168h")
	}
	return s
}

// frame cuts and fills s to a size.
func frame(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	out := make([]string, h)
	for i := range out {
		if i < len(lines) {
			out[i] = ansi.Truncate(lines[i], w, "…")
		}
		out[i] += strings.Repeat(" ", max(w-ansi.StringWidth(out[i]), 0))
	}
	return strings.Join(out, "\n")
}

func wrap(s string, w int) string { return ansi.Wrap(s, max(w, 10), "") }

// ends writes left and right on one line of w cells.
func ends(left, right string, w int) string {
	room := w - ansi.StringWidth(right) - 1
	left = ansi.Truncate(left, max(room, 0), "…")
	return left + strings.Repeat(" ", max(w-ansi.StringWidth(left)-ansi.StringWidth(right), 0)) + right
}

func (a *app) header() string {
	where := []string{clean(a.opt.Platform)}
	for i, l := range a.levels {
		if i > 0 {
			where = append(where, clean(l.name))
		}
	}
	if a.inProject() && a.env != "" {
		where = slices.Insert(where, 2, clean(a.env))
	}
	right := ""
	if a.meKnown {
		right = clean(cmpOr(a.me.User, "an API token")) + "   "
	}
	if p := a.page(); p != nil {
		right += a.freshness(p)
	}
	return " " + ends(a.st.strong.Render(strings.Join(where, " > ")), right, a.w-2) + " "
}

func (a *app) freshness(p page) string {
	f := p.state()
	age := ""
	if f.have {
		age = " " + short(a.now().Sub(f.at))
	}
	switch {
	case a.blurred:
		return a.st.dim.Render("paused" + age)
	case f.err != nil && f.have:
		return a.st.warn.Render("old" + age)
	case f.err != nil:
		return a.st.bad.Render("no data")
	case f.have && p.every() > 0:
		return a.st.good.Render("live" + age)
	case f.have:
		return a.st.dim.Render("read" + age + " ago")
	case p.read() != nil:
		return a.st.dim.Render("loading")
	}
	return ""
}

func (a *app) tabs() string {
	l := a.top()
	if l == nil || len(l.tabs) < 2 {
		return ""
	}
	draw := func(full bool) string {
		parts := make([]string, len(l.tabs))
		for i, p := range l.tabs {
			s := " " + p.title() + " "
			if !full {
				s = strconv.Itoa(i + 1)
			}
			if i == l.at {
				s = a.st.tab.Render("[" + p.title() + "]")
			}
			parts[i] = a.zones.Mark("tab:"+strconv.Itoa(i), s)
		}
		return strings.Join(parts, " ")
	}
	s := draw(true)
	if ansi.StringWidth(s) > a.w-2 {
		s = draw(false)
	}
	return " " + s
}

func (a *app) footer() string {
	if a.note != "" {
		if a.bad {
			return " " + a.st.bad.Render(ansi.Truncate("! "+a.note, a.w-2, "…"))
		}
		return " " + ansi.Truncate(a.note, a.w-2, "…")
	}
	const always = ": commands   ? help"
	var parts []string
	room := a.w - 2 - len(always)
	p := a.page()
	if p == nil {
		return ""
	}
	for _, x := range p.actions() {
		s := x.key + " " + x.name
		if x.hidden || room < len(s)+5 {
			continue
		}
		room -= len(s) + 5
		if x.off != "" || !a.may(x.need) {
			s = a.st.dim.Render("(" + s + ")")
		} else {
			s = a.st.key.Render(x.key) + " " + x.name
		}
		parts = append(parts, s)
	}
	return " " + strings.Join(append(parts, a.st.dim.Render(always)), "   ")
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// short writes a duration with one unit.
func short(d time.Duration) string {
	switch d = max(d, 0); {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}
