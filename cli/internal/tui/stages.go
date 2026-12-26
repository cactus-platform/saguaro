package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// stage is an environment, deployed or not, with what can be compared.
type stage struct {
	Name     string
	Env      *cactus.Environment // nil when nothing was deployed
	Staged   bool                // it is one of the stages, not another environment
	Vars     []string
	VarsErr  string
	Versions map[string]string // by function; nil when not known
}

type stagesData struct{ List []stage }

func readStages(ctx context.Context, cl *cactus.Client, id string) (stagesData, error) {
	p, err := cl.Status(ctx, id)
	if err != nil {
		return stagesData{}, err
	}
	envs, err := cl.Environments(ctx, id)
	if err != nil {
		return stagesData{}, err
	}
	var d stagesData
	for _, name := range p.Stages {
		d.List = append(d.List, stage{Name: name, Staged: true})
	}
	for _, e := range envs {
		i := slices.IndexFunc(d.List, func(s stage) bool { return s.Name == e.Name })
		if i < 0 {
			i = len(d.List)
			d.List = append(d.List, stage{Name: e.Name})
		}
		d.List[i].Env = &e
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i := range d.List {
		s := &d.List[i]
		if s.Env != nil && s.Env.Kind != "env" && s.Env.Kind != "" {
			continue // tags and previews have the variables of an environment
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			vars, err := cl.EnvNames(ctx, id, s.Name)
			if err != nil {
				s.VarsErr = ops.Why(err)
			}
			slices.Sort(vars)
			s.Vars = vars
			if s.Env == nil {
				return
			}
			if list, err := cl.Functions(ctx, id, s.Name, true); err == nil {
				versions := map[string]string{}
				for _, f := range list {
					if f.Version == "" {
						return
					}
					versions[f.Name] = f.Version
				}
				s.Versions = versions
			}
		})
	}
	wg.Wait()
	return d, ctx.Err()
}

// before returns the stage that s is promoted from.
func (d stagesData) before(i int) *stage {
	if i > 0 && d.List[i].Staged {
		return &d.List[i-1]
	}
	return nil
}

// missing are the variables of one stage that the next one does not have.
func missing(from, to stage) (out []string) {
	if to.VarsErr != "" {
		return nil
	}
	for _, v := range from.Vars {
		if !slices.Contains(to.Vars, v) {
			out = append(out, v)
		}
	}
	return out
}

// changed are the functions that differ between two stages.
func changed(from, to stage) (out []string, known bool) {
	if from.Versions == nil || to.Versions == nil {
		return nil, false
	}
	for name, v := range from.Versions {
		if w, ok := to.Versions[name]; !ok {
			out = append(out, name+" is new")
		} else if v != w {
			out = append(out, name+" changed")
		}
	}
	for name := range to.Versions {
		if _, ok := from.Versions[name]; !ok {
			out = append(out, name+" is gone")
		}
	}
	slices.Sort(out)
	return out, true
}

type stagesPage struct {
	base
	at, on int // the stage, and its variable
}

func (a *app) newStages() page { return &stagesPage{base: base{app: a}} }

func (p *stagesPage) title() string        { return "Stages" }
func (p *stagesPage) every() time.Duration { return 5 * time.Second }
func (p *stagesPage) read() func(context.Context) (any, error) {
	cl, id := p.cl, p.project.ID
	return func(ctx context.Context) (any, error) { return readStages(ctx, cl, id) }
}

func (p *stagesPage) data() stagesData {
	d, _ := p.last.(stagesData)
	return d
}

func (p *stagesPage) take(any) {
	d := p.data()
	if p.at = min(p.at, max(len(d.List)-1, 0)); p.fresh() {
		p.at = max(slices.IndexFunc(d.List, func(s stage) bool { return s.Name == p.env }), 0)
	}
	p.bound()
}

// fresh reports whether the user chose no stage yet.
func (p *stagesPage) fresh() bool { return p.at == 0 && p.on == 0 }

func (p *stagesPage) bound() {
	if s, ok := p.stage(); ok {
		p.on = max(min(p.on, len(s.Vars)-1), 0)
	}
}

func (p *stagesPage) stage() (stage, bool) {
	d := p.data()
	if p.at >= len(d.List) {
		return stage{}, false
	}
	return d.List[p.at], true
}

func (p *stagesPage) update(m tea.Msg) (tea.Cmd, bool) {
	n := len(p.data().List)
	switch m := m.(type) {
	case tea.KeyPressMsg:
		switch m.String() {
		case "left", "h":
			if p.at == 0 {
				return nil, false
			}
			p.at, p.on = p.at-1, 0
		case "right", "l":
			if p.at >= n-1 {
				return nil, false
			}
			p.at, p.on = p.at+1, 0
		case "up", "k":
			p.on--
		case "down", "j":
			p.on++
		default:
			return nil, false
		}
		p.bound()
		return nil, true
	case tea.MouseClickMsg:
		for i := range n {
			if p.zones.Get("stage:" + strconv.Itoa(i)).InBounds(m) {
				p.at, p.on = i, 0
				return nil, true
			}
		}
	}
	return nil, false
}

func (p *stagesPage) view(w, h int) string {
	d := p.data()
	if len(d.List) == 0 {
		return "\n" + p.st.dim.Render("Nothing is deployed yet: D deploys the directory.")
	}
	top := p.pipeline(d, w, p.at, true)
	s, _ := p.stage()
	if !slices.ContainsFunc(d.List, func(s stage) bool { return s.Staged }) {
		top += "\n" + p.st.dim.Render(wrap(`There are no stages. A line such as "stages: [dev, prod]" in cactus.yaml puts environments in an order, to promote from one to the next.`, w))
	}
	left := w/2 - 2
	facts := p.st.title.Render(clean(s.Name)) + "\n\n"
	if s.Env == nil {
		facts += p.st.dim.Render("Nothing is deployed here yet.") + "\n"
	} else {
		live := ""
		if e := s.Env; e.Deployment != nil {
			live = ops.Name(*e.Deployment) + ", " + p.ago(e.Deployment.StartedAt) + by(e.Deployment.By)
		}
		kind := ""
		if s.Env.Restricted {
			kind = "restricted: it serves real users"
		}
		facts += p.facts(left, "serves", clean(cmpOr(live, "commit not known: deployed before the platform recorded it")), "functions", fmt.Sprint(len(s.Env.Functions)), "ends", ops.When(s.Env.ExpiresAt), "is", kind) + "\n"
	}
	if from := d.before(p.at); from != nil {
		facts += "\n" + p.st.title.Render("Compared with "+clean(from.Name)) + "\n"
		diff, known := changed(*from, s)
		switch {
		case s.Env == nil || from.Env == nil:
		case !known:
			facts += p.st.dim.Render("the functions cannot be compared") + "\n"
		case len(diff) == 0:
			facts += p.st.good.Render("the same functions") + "\n"
		}
		for _, x := range diff {
			facts += "  " + clean(x) + "\n"
		}
		for _, v := range missing(*from, s) {
			facts += p.st.warn.Render("! "+clean(v)+" is missing in "+clean(s.Name)) + "\n"
		}
	}
	room := h - lipgloss.Height(top) - 1
	vars := []string{p.st.title.Render("Variables") + p.st.dim.Render("  values are never shown"), ""}
	switch {
	case s.VarsErr != "":
		vars = append(vars, p.st.dim.Render(s.VarsErr))
	case len(s.Vars) == 0:
		vars = append(vars, p.st.dim.Render("none"))
	}
	from := max(p.on-(room-4), 0)
	for i := from; i < len(s.Vars); i++ {
		if name := clean(s.Vars[i]); i == p.on {
			vars = append(vars, p.st.pick.Render("> "+name))
		} else {
			vars = append(vars, "  "+name)
		}
	}
	return top + "\n\n" + lipgloss.JoinHorizontal(lipgloss.Top, frame(facts, left, room), p.bar(room), frame(strings.Join(vars, "\n"), w-left-3, room))
}

func by(who string) string {
	if who == "" {
		return ""
	}
	return " by " + who
}

// pipeline draws the stages in their order, then the other environments. chosen
// is -1 for none.
func (a *app) pipeline(d stagesData, w, chosen int, zones bool) string {
	var rows []string
	line, used := []string{}, 0
	flush := func() {
		if len(line) > 0 {
			rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Center, line...))
		}
		line, used = nil, 0
	}
	for i, s := range d.List {
		live, when := "nothing yet", ""
		if s.Env != nil {
			live = serving(*s.Env)
			if x := s.Env.Deployment; x != nil {
				when = a.ago(x.StartedAt)
			}
		}
		name := a.st.strong.Render(clean(s.Name))
		border := a.st.panel
		if i == chosen {
			name, border = a.st.pick.Render("> "+clean(s.Name)), a.st.chosen
		}
		state := []string{when}
		if from := d.before(i); from != nil && len(missing(*from, s)) > 0 {
			state = append(state, a.st.warn.Render("! "+plural(len(missing(*from, s)), "variable")+" missing"))
		}
		text := name + "\n" + live + "\n" + strings.TrimPrefix(strings.Join(state, "  "), "  ")
		box := border.Padding(0, 1).Render(text)
		arrow := "  "
		if d.before(i) != nil {
			arrow = " --> "
		}
		if len(line) == 0 {
			arrow = strings.TrimSpace(arrow)
			if arrow != "" {
				arrow += " "
			}
		}
		if used > 0 && (used+len(arrow)+ansi.StringWidth(strings.Split(box, "\n")[0]) > w || !s.Staged && d.List[i-1].Staged) {
			flush()
			arrow = strings.TrimPrefix(arrow, " ")
			if !s.Staged {
				arrow = ""
			}
		}
		if zones {
			box = a.zones.Mark("stage:"+strconv.Itoa(i), box)
		}
		if arrow != "" {
			line = append(line, arrow)
		}
		line = append(line, box)
		used += len(arrow) + ansi.StringWidth(strings.Split(box, "\n")[0])
	}
	flush()
	return strings.Join(rows, "\n")
}

func (p *stagesPage) actions() []action {
	d := p.data()
	s, ok := p.stage()
	none := waiting(ok, "environment")
	up := none
	if ok {
		up = d.whyNot(p.at)
	}
	deployed := none
	if ok && s.Env == nil {
		deployed = "nothing is deployed to " + s.Name
	}
	back := deployed
	if back == "" && s.Env.Kind != "env" && s.Env.Kind != "" {
		back = "tags and previews cannot go back"
	}
	variable := none
	if ok && len(s.Vars) == 0 {
		variable = "there is no variable"
	}
	return []action{
		{key: "p", name: "promote", need: "project.deploy", off: up, run: func() tea.Cmd { return p.promote(d, p.at) }},
		{key: "b", name: "roll back", need: "project.deploy", off: back, run: func() tea.Cmd { return p.rollback(s.Name, nil) }},
		{key: "s", name: "set", need: "variable.set", off: none, run: func() tea.Cmd { return p.setVariable(s) }},
		{key: "i", name: "import", need: "variable.set", off: none, run: func() tea.Cmd { return p.importFile(s) }},
		{key: "u", name: "unset", need: "variable.delete", off: variable, run: func() tea.Cmd { return p.unset(s, s.Vars[p.on]) }},
		{key: "x", name: "retire", need: "environment.retire", off: deployed, run: func() tea.Cmd { return p.retire(s) }},
		{key: "enter", name: "work here", off: deployed, run: func() tea.Cmd { return p.enter(p.project, s.Name, "Functions") }},
	}
}

// whyNot says why the stage i cannot be promoted, or nothing.
func (d stagesData) whyNot(i int) string {
	s := d.List[i]
	switch {
	case !s.Staged && !slices.ContainsFunc(d.List, func(s stage) bool { return s.Staged }):
		return errNoStages.Error()
	case !s.Staged:
		return s.Name + " is not a stage"
	case i+1 >= len(d.List) || !d.List[i+1].Staged:
		return s.Name + " is the last stage"
	case s.Env == nil:
		return "nothing is deployed to " + s.Name
	case s.Env.Deployment == nil:
		return s.Name + " was deployed before the platform recorded deployments: deploy to it again first"
	}
	return ""
}

// promote serves in the next stage what the stage i serves.
func (a *app) promote(d stagesData, i int) tea.Cmd {
	from, to := d.List[i], d.List[i+1]
	id, what := a.project.ID, *from.Env.Deployment
	now := "nothing yet"
	target := cactus.Environment{Name: to.Name}
	if to.Env != nil {
		target, now = *to.Env, serving(*to.Env)
	}
	text := fmt.Sprintf("%s serves %s now, and will serve %s, as %s does. Nothing is built: it is the same code, with the variables of %s.", to.Name, now, ops.Name(what), from.Name, to.Name)
	if diff, known := changed(from, to); known && len(diff) > 0 {
		text += "\n\n" + strings.Join(diff[:min(len(diff), 6)], ", ") + "."
	}
	if m := missing(from, to); len(m) > 0 {
		text += "\n\n" + a.st.warn.Render("! "+strings.Join(m, ", ")+" missing in "+to.Name+": it is refused if the code needs it.")
	}
	return a.confirm("Promote "+from.Name+" to "+to.Name, text, guarded(target), a.cliHere("promote", from.Name), func() tea.Cmd {
		return a.do("promoting "+from.Name, func(ctx context.Context) (string, error) {
			x, err := a.cl.Promote(ctx, id, to.Name, from.Name, what.ID)
			return fmt.Sprintf("%s serves %s, as deployment #%d", to.Name, ops.Name(what), x.Number), err
		}, nil)
	})
}

func (p *stagesPage) setVariable(s stage) tea.Cmd {
	name, value := "", ""
	id := p.project.ID
	return p.ask("Set a variable in "+s.Name, "The functions get it when they start again.", func() string { return p.cliHere("env", "set", cmpOr(name, "NAME"), "--env", s.Name) }, func() tea.Cmd {
		name = strings.TrimSpace(name)
		return p.do("setting "+name, func(ctx context.Context) (string, error) {
			_, err := p.cl.SetEnv(ctx, id, s.Name, name, value)
			return name + " set in " + s.Name, err
		}, nil)
	}, huh.NewInput().Title("Name").Suggestions(s.Vars).Value(&name).Validate(func(n string) error {
		return ops.CheckVariables([]ops.Variable{{Name: strings.TrimSpace(n), Value: "x"}})
	}), huh.NewInput().Title("Value").Description("it is not shown").EchoMode(huh.EchoModePassword).Value(&value).Validate(func(v string) error {
		if len(v) > ops.MaxValue {
			return fmt.Errorf("it is longer than %d bytes", ops.MaxValue)
		}
		return filled(v)
	}))
}

func (p *stagesPage) importFile(s stage) tea.Cmd {
	file := ".env"
	id := p.project.ID
	return p.ask("Import variables into "+s.Name, "The file has lines such as NAME=value. The names are shown before anything is set.", func() string { return p.cliHere("env", "import", file, "--env", s.Name) }, func() tea.Cmd {
		path := file
		if !filepath.IsAbs(path) {
			path = filepath.Join(p.opt.Dir, path)
		}
		b, err := os.ReadFile(path)
		var vars []ops.Variable
		if err == nil {
			vars, err = ops.ParseEnv(string(b))
		}
		if err == nil {
			err = ops.CheckVariables(vars)
		}
		if err == nil && len(vars) == 0 {
			err = errors.New("it has no variables")
		}
		if err != nil {
			p.fail(fmt.Errorf("%s: %w; nothing was set", file, err))
			return nil
		}
		names := make([]string, len(vars))
		for i, v := range vars {
			names[i] = v.Name
		}
		return p.confirm("Set "+plural(len(vars), "variable")+" in "+s.Name, "Those that exist are replaced:\n"+strings.Join(names, ", "), "", p.cliHere("env", "import", file, "--env", s.Name), func() tea.Cmd {
			return p.do("setting the variables", func(ctx context.Context) (string, error) {
				for i, v := range vars {
					if _, err := p.cl.SetEnv(ctx, id, s.Name, v.Name, v.Value); err != nil {
						return "", fmt.Errorf("%s could not be set: %w (set: %s)", v.Name, err, cmpOr(strings.Join(names[:i], ", "), "none"))
					}
				}
				return plural(len(vars), "variable") + " set in " + s.Name, nil
			}, nil)
		})
	}, huh.NewInput().Title("File").Value(&file).Validate(filled))
}

func (p *stagesPage) unset(s stage, name string) tea.Cmd {
	id := p.project.ID
	return p.confirm("Remove "+name, "It is removed from "+s.Name+", with its value.", guarded(cactus.Environment{Name: s.Name, Restricted: s.Env != nil && s.Env.Restricted}), p.cliHere("env", "unset", name, "--env", s.Name), func() tea.Cmd {
		return p.do("removing "+name, func(ctx context.Context) (string, error) {
			return name + " removed from " + s.Name, p.cl.UnsetEnv(ctx, id, s.Name, name)
		}, nil)
	})
}

func (p *stagesPage) retire(s stage) tea.Cmd {
	id := p.project.ID
	secrets := false
	typed := ""
	return p.ask("Retire "+s.Name, "It stops serving its functions. Deploying to it again brings it back.", func() string {
		args := []string{"environment", "retire", s.Name}
		if secrets {
			args = append(args, "--secrets")
		}
		return p.cliHere(args...)
	}, func() tea.Cmd {
		return p.do("retiring "+s.Name, func(ctx context.Context) (string, error) {
			n, err := p.cl.RetireEnv(ctx, id, s.Name, secrets)
			return fmt.Sprintf("%s retired, %s removed", s.Name, plural(n, "secret")), err
		}, nil)
	}, huh.NewConfirm().Title("Delete its variables and secrets too?").Affirmative("Yes").Negative("No").Value(&secrets),
		huh.NewInput().Title("Type "+clean(s.Name)+" to confirm").Value(&typed).Validate(func(v string) error {
			if strings.TrimSpace(v) != s.Name {
				return errors.New("this is not the name")
			}
			return nil
		}))
}
