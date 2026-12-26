package tui

import (
	"context"
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/selection"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// begin goes where the options say, or asks.
func (a *app) begin() tea.Cmd {
	platform := a.goPlatform()
	switch {
	case a.opt.OnPlatform:
		return platform
	case a.opt.Project != "":
		return a.enter(cactus.Project{ID: a.opt.Project}, a.opt.Environment, "")
	}
	here := ops.ReadProject(a.opt.Dir)
	chosen, hasChosen, _ := selection.Load(a.opt.Getenv, a.cl.BaseURL)
	left, hasLeft, _ := selection.Left(a.opt.Getenv, a.cl.BaseURL)
	return fetch(a, "asking "+a.opt.Platform, a.cl.ListProjects, func(all []cactus.Project) tea.Cmd {
		var items []item
		add := func(id, env, tab, note string) {
			if i := slices.IndexFunc(all, func(p cactus.Project) bool { return p.ID == id }); i >= 0 {
				name := all[i].Name
				if env != "" {
					name += " / " + env
				}
				items = append(items, item{name: name, note: note, run: func() tea.Cmd { return a.enter(all[i], env, tab) }})
			}
		}
		add(here, "", "", "this directory")
		if hasChosen {
			add(chosen.ID, chosen.Environment, "", "selected with cactus project use")
		}
		if hasLeft {
			add(left.ID, left.Environment, left.Tab, "where you left off, "+left.Tab)
		}
		items = append(items, item{name: "Platform", note: a.opt.Platform + ", " + plural(len(all), "project"), run: a.goPlatform})
		if len(all) > 0 {
			items = append(items, item{name: "Another project...", run: func() tea.Cmd { a.chooseProject(all); return nil }})
		}
		a.choose("Where do you want to go?", items)
		return nil
	})
}

func (a *app) goPlatform() tea.Cmd {
	a.levels, a.project, a.env, a.stages = nil, cactus.Project{}, "", nil
	return a.open("", a.platformTabs()...)
}

// enter opens a project. Without an environment it is prod, or what there is.
func (a *app) enter(p cactus.Project, env, tab string) tea.Cmd {
	type found struct {
		project cactus.Project
		envs    []cactus.Environment
	}
	cl := a.cl
	return fetch(a, "opening "+cmpOr(p.Name, p.ID), func(ctx context.Context) (found, error) {
		q, err := cl.Status(ctx, p.ID)
		if err != nil {
			return found{}, err
		}
		envs, _ := cl.Environments(ctx, p.ID) // the pages say what is wrong with it
		return found{q, envs}, nil
	}, func(f found) tea.Cmd {
		if env == "" {
			env = home(f.envs)
		}
		if len(a.levels) == 0 {
			a.levels = []*level{{tabs: a.platformTabs()}}
		}
		a.levels = a.levels[:1]
		a.project, a.env, a.stages = f.project, env, f.project.Stages
		tabs := a.projectTabs()
		at := max(slices.IndexFunc(tabs, func(p page) bool { return p.title() == tab }), 0)
		a.levels = append(a.levels, &level{name: f.project.Name, tabs: tabs, at: at})
		return a.show()
	})
}

// home is the environment to show first.
func home(envs []cactus.Environment) string {
	for _, e := range envs {
		if e.Name == "prod" {
			return e.Name
		}
	}
	for _, e := range envs {
		if e.Kind == "env" || e.Kind == "" {
			return e.Name
		}
	}
	return "prod"
}

func (a *app) platformTabs() []page {
	return []page{a.newPlatformDashboard(), a.newProjects(), a.newStack(), a.newAccess(), a.newSettings("")}
}

func (a *app) projectTabs() []page {
	return []page{a.newDashboard(), a.newFunctions(), a.newStages(), a.newDeployments(), a.newMap(), a.newMetrics(""), a.newLogs(""), a.newProjectSettings()}
}

func (a *app) pickProject() tea.Cmd {
	return fetch(a, "asking for the projects", a.cl.ListProjects, func(all []cactus.Project) tea.Cmd {
		a.chooseProject(all)
		return nil
	})
}

func (a *app) chooseProject(all []cactus.Project) {
	items := make([]item, len(all))
	for i, p := range all {
		items[i] = item{name: p.Name, note: p.Status, run: func() tea.Cmd { return a.enter(p, "", "") }}
	}
	a.choose("Which project?", items)
}

func (a *app) pickEnvironment() tea.Cmd {
	project := a.project
	return fetch(a, "asking for the environments", func(ctx context.Context) ([]cactus.Environment, error) {
		return a.cl.Environments(ctx, project.ID)
	}, func(all []cactus.Environment) tea.Cmd {
		var items []item
		for _, e := range all {
			items = append(items, item{name: e.Name, note: serving(e), run: func() tea.Cmd { return a.enter(project, e.Name, a.levels[1].page().title()) }})
		}
		if len(items) == 0 {
			return a.tell("Environments", "Nothing is deployed yet.")
		}
		a.choose("Which environment?", items)
		return nil
	})
}

// serving says what an environment serves.
func serving(e cactus.Environment) string {
	if e.Deployment == nil {
		return "commit not known"
	}
	return ops.Name(*e.Deployment)
}

func (a *app) pickPlatform() tea.Cmd {
	if len(a.opt.Profiles) == 0 || a.opt.Connect == nil {
		a.fail(fmt.Errorf("there is no other platform: add one with cactus login"))
		return nil
	}
	var items []item
	for _, name := range a.opt.Profiles {
		items = append(items, item{name: name, run: func() tea.Cmd {
			cl, err := a.opt.Connect(name)
			if err != nil {
				a.fail(err)
				return nil
			}
			a.cl, a.opt.Platform, a.me, a.meKnown, a.shipped = cl, name, cactus.Me{}, false, nil
			return tea.Batch(a.whoAmI(), a.goPlatform())
		}})
	}
	a.choose("Which platform?", items)
	return nil
}
