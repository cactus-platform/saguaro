package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/cactus-platform/saguaro/cli/internal/gitstate"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// newSettings lists the settings of the platform, or of the project here.
func (a *app) newSettings(project string) page {
	name := "Settings"
	if project != "" {
		name = "Values"
	}
	p := &listing[cactus.Setting]{listPage: listPage{base{app: a}, a.newList("There are no settings.", "KEY", "VALUE", "FROM", "AT MOST")}, name: name,
		fetch: func(ctx context.Context, cl *cactus.Client) ([]cactus.Setting, error) {
			return cl.Settings(ctx, project)
		},
		row: func(s cactus.Setting) row {
			from := clean(s.From)
			if s.From == "default" {
				from = a.st.dim.Render(from)
			}
			return row{id: s.Key, cells: []string{clean(s.Key), clean(s.Value), from, clean(cmpOr(s.Maximum, "-"))}, open: func() tea.Cmd { return a.setSetting(s, project, false) }}
		}}
	p.side = func(r row, w, _ int) string {
		for _, s := range p.all {
			if s.Key == r.id {
				return a.st.strong.Render(clean(s.Key)) + "\n\n" + wrap(clean(s.About), w) + "\n\n" + a.facts(w, "value", clean(s.Value), "from", clean(s.From), "at most", clean(s.Maximum))
			}
		}
		return ""
	}
	p.acts = func(s cactus.Setting, ok bool) []action {
		off := waiting(ok, "setting")
		return []action{
			{key: "enter", name: "set", off: off, run: func() tea.Cmd { return a.setSetting(s, project, false) }},
			{key: "m", name: "set the maximum", need: admin, off: off, run: func() tea.Cmd { return a.setSetting(s, project, true) }},
			{key: "x", name: "reset", off: off, run: func() tea.Cmd { return a.resetSetting(s, project, false) }},
			{key: "X", name: "reset the maximum", hidden: true, need: admin, off: off, run: func() tea.Cmd { return a.resetSetting(s, project, true) }},
			p.search(),
		}
	}
	return p
}

func (a *app) settingCLI(project string, most bool, args ...string) string {
	args = append([]string{"settings"}, args...)
	if most {
		args = append(args, "--max")
	}
	if project != "" {
		return a.cliHere(args...)
	}
	return a.cli(args...)
}

func (a *app) setSetting(s cactus.Setting, project string, most bool) tea.Cmd {
	value, title := s.Value, "Set "+s.Key
	if most {
		value, title = s.Maximum, "The most that projects may ask for: "+s.Key
	}
	return a.ask(title, clean(s.About), func() string { return a.settingCLI(project, most, "set", s.Key, value) }, func() tea.Cmd {
		return a.do("setting "+s.Key, func(ctx context.Context) (string, error) {
			_, err := a.cl.SetSetting(ctx, s.Key, value, project, most)
			return s.Key + " set to " + value, err
		}, nil)
	}, huh.NewInput().Title("Value").Value(&value).Validate(filled))
}

func (a *app) resetSetting(s cactus.Setting, project string, most bool) tea.Cmd {
	return a.confirm("Reset "+s.Key, "It goes back to the default.", "", a.settingCLI(project, most, "reset", s.Key), func() tea.Cmd {
		return a.do("resetting "+s.Key, func(ctx context.Context) (string, error) {
			_, err := a.cl.ResetSetting(ctx, s.Key, project, most)
			return s.Key + " is the default again", err
		}, nil)
	})
}

func (a *app) newProjectSettings() page {
	return &parted{base: base{app: a}, name: "Settings", parts: []page{a.newSettings(a.project.ID), &bindingPage{base{app: a}}, &limitPage{base{app: a}}}}
}

type bindingData struct {
	Remote *cactus.Remote
	Git    *gitstate.State // of the directory
}

// bindingPage is the Git repository that deploys the project.
type bindingPage struct{ base }

func (p *bindingPage) title() string        { return "Git" }
func (p *bindingPage) every() time.Duration { return 0 }
func (p *bindingPage) read() func(context.Context) (any, error) {
	cl, id, dir := p.cl, p.project.ID, p.opt.Dir
	return func(ctx context.Context) (any, error) {
		d := bindingData{Git: gitstate.Read(ctx, dir)}
		r, err := cl.Binding(ctx, id)
		var api *cactus.APIError
		if errors.As(err, &api) && api.Status == 404 {
			return d, nil
		}
		d.Remote = &r
		return d, err
	}
}

// suggestion is the GitHub repository of the directory.
func (d bindingData) suggestion() string {
	if d.Git == nil || d.Git.Remote == nil {
		return ""
	}
	if owner, name, ok := d.Git.Remote.GitHub(); ok {
		return owner + "/" + name
	}
	return ""
}

func (p *bindingPage) view(w, _ int) string {
	d := p.last.(bindingData)
	if d.Remote == nil {
		s := "\nThis project is not bound to a Git repository: only uploads deploy it."
		if x := d.suggestion(); x != "" {
			s += "\n\n" + p.st.dim.Render("This directory has the remote "+clean(x)+".")
		}
		return s
	}
	s := "\n" + p.facts(w, "bound to", clean(d.Remote.String()))
	if x := d.suggestion(); x != "" && !strings.EqualFold(x, d.Remote.Owner+"/"+d.Remote.Name) {
		s += "\n\n" + p.st.warn.Render(wrap("! This directory has another remote: "+clean(x), w))
	}
	return s + "\n\n" + p.st.dim.Render("A push deploys the environment that names its branch in cactus.yaml.")
}

func (p *bindingPage) actions() []action {
	d, _ := p.last.(bindingData)
	off := ""
	if d.Remote == nil {
		off = "the project is not bound"
	}
	id := p.project.ID
	return []action{
		{key: "b", name: "bind", need: "binding.set", run: func() tea.Cmd {
			repo := d.suggestion()
			return p.ask("Bind "+p.project.Name, "Pushes to this GitHub repository then deploy the project.", func() string { return p.cliHere("bind", cmpOr(repo, "owner/repo")) }, func() tea.Cmd {
				owner, name, _ := strings.Cut(repo, "/")
				return p.do("binding", func(ctx context.Context) (string, error) {
					return "bound to " + repo, p.cl.Bind(ctx, id, "github", owner, name)
				}, nil)
			}, huh.NewInput().Title("Repository").Description("owner/repo").Value(&repo).Validate(func(s string) error {
				if o, n, ok := strings.Cut(s, "/"); !ok || o == "" || n == "" || strings.Contains(n, "/") {
					return errors.New("write it as owner/repo")
				}
				return nil
			}))
		}},
		{key: "x", name: "unbind", need: "binding.set", off: off, run: func() tea.Cmd {
			name := d.Remote.Owner + "/" + d.Remote.Name
			return p.confirm("Unbind "+p.project.Name, "Pushes to "+name+" no longer deploy the project. What it serves stays.", name, p.cliHere("unbind"), func() tea.Cmd {
				return p.do("unbinding", func(ctx context.Context) (string, error) {
					_, err := p.cl.Unbind(ctx, id)
					return "no longer bound to " + name, err
				}, nil)
			})
		}},
	}
}

// limitPage is what the functions of the project may do at most.
type limitPage struct{ base }

func (p *limitPage) title() string { return "Limit" }
func (p *limitPage) read() func(context.Context) (any, error) {
	cl, id := p.cl, p.project.ID
	return func(ctx context.Context) (any, error) { return cl.Limit(ctx, id) }
}

func (p *limitPage) view(w, _ int) string {
	l := p.last.(cactus.Limit)
	s := "\n" + p.st.dim.Render(wrap("This is the most that the functions of this project may do on Cactus, whatever rights they are given.", w)) + "\n\n"
	if len(l.Allow) == 0 {
		return s + "They may do nothing."
	}
	for _, x := range l.Allow {
		s += "  " + clean(x) + "\n"
	}
	if l.Default {
		s += "\n" + p.st.dim.Render("It is the default.")
	}
	return s
}

func (p *limitPage) actions() []action {
	l, _ := p.last.(cactus.Limit)
	id := p.project.ID
	off := ""
	if l.Default {
		off = "it is the default"
	}
	return []action{
		{key: "s", name: "set", need: admin, run: func() tea.Cmd {
			allow := strings.Join(l.Allow, "\n")
			return p.ask("Limit "+p.project.Name, "One action@pattern on each line. Without any, the functions may do nothing on Cactus.", func() string {
				return p.cli(append([]string{"limit", "set", p.project.Name}, strings.Fields(allow)...)...)
			}, func() tea.Cmd {
				return p.do("setting the limit", func(ctx context.Context) (string, error) {
					_, err := p.cl.SetLimit(ctx, id, strings.Fields(allow))
					return "the limit is set", err
				}, nil)
			}, huh.NewText().Title("They may").Lines(6).Value(&allow))
		}},
		{key: "x", name: "reset", need: admin, off: off, run: func() tea.Cmd {
			return p.confirm("Reset the limit", "It goes back to the default.", "", p.cli("limit", "reset", p.project.Name), func() tea.Cmd {
				return p.do("resetting the limit", func(ctx context.Context) (string, error) {
					_, err := p.cl.ResetLimit(ctx, id)
					return "the limit is the default again", err
				}, nil)
			})
		}},
	}
}
