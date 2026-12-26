package command

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/gitstate"
	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	"github.com/cactus-platform/saguaro/cli/internal/selection"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// gather reads the sections of a page at the same time. One that cannot be read
// leaves a problem behind, and the others stay.
type gather struct {
	wg       sync.WaitGroup
	mu       sync.Mutex
	problems map[string]string
}

func section[T any](g *gather, name string, into *T, read func() (T, error)) {
	g.wg.Go(func() {
		v, err := read()
		if err == nil {
			*into = v
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.problems == nil {
			g.problems = map[string]string{}
		}
		g.problems[name] = ops.Why(err)
	})
}

func (g *gather) wait() map[string]string {
	g.wg.Wait()
	return g.problems
}

type platformPage struct {
	API       string               `json:"api"`
	Version   string               `json:"version,omitempty"`
	You       *cactus.Me           `json:"you"`
	Selection *selection.Selection `json:"selection"`
	Projects  []cactus.Project     `json:"projects"`
	Users     *int                 `json:"users"`
	Groups    *int                 `json:"groups"`
	Settings  []cactus.Setting     `json:"settings"` // those that are not the default
	Problems  map[string]string    `json:"problems,omitempty"`
}

type environmentLine struct {
	cactus.Environment
	Variables *int `json:"variables"`
}

type traffic struct {
	Calls  uint64  `json:"calls"`
	Errors uint64  `json:"errors"`
	P95    float64 `json:"slowest_p95_us"` // of the slowest function: they cannot be added up
}

type projectPage struct {
	Project      cactus.Project      `json:"project"`
	Binding      *cactus.Remote      `json:"binding"`
	Environments []environmentLine   `json:"environments"`
	Deployments  []cactus.Deployment `json:"deployments"` // the last ones
	LastHour     *traffic            `json:"last_hour"`
	Limit        *cactus.Limit       `json:"limit"`
	Settings     []cactus.Setting    `json:"settings"`      // those of this project
	Git          *gitstate.State     `json:"git,omitempty"` // when the directory has this project
	Problems     map[string]string   `json:"problems,omitempty"`
}

func count[T any](list []T, err error) (*int, error) {
	n := len(list)
	return &n, err
}

func point[T any](v T, err error) (*T, error) { return &v, err }

const notBound = "not bound to a Git repository"

func (a *App) readPlatform(ctx context.Context, cl *cactus.Client) (*platformPage, error) {
	p := &platformPage{API: cl.BaseURL}
	me, err := cl.Me(ctx) // first, since without it nothing else can be read
	var api *cactus.APIError
	if err != nil && (!errors.As(err, &api) || api.Status == 401) {
		return nil, err
	}
	if s, ok, err := selection.Load(a.Getenv, cl.BaseURL); err != nil {
		return nil, err
	} else if ok {
		p.Selection = &s
	}
	var g gather
	section(&g, "you", &p.You, func() (*cactus.Me, error) { return &me, err })
	section(&g, "version", &p.Version, func() (string, error) {
		v, err := cl.Platform(ctx)
		if errors.As(err, new(*cactus.APIError)) {
			err = errors.New("this platform does not tell its version")
		}
		return v.Version, err
	})
	section(&g, "projects", &p.Projects, func() ([]cactus.Project, error) { return cl.ListProjects(ctx) })
	section(&g, "users", &p.Users, func() (*int, error) { return count(cl.Users(ctx)) })
	section(&g, "groups", &p.Groups, func() (*int, error) { return count(cl.Groups(ctx)) })
	section(&g, "settings", &p.Settings, func() ([]cactus.Setting, error) {
		all, err := cl.Settings(ctx, "")
		return slices.DeleteFunc(append([]cactus.Setting{}, all...), func(s cactus.Setting) bool { return s.From == "default" && s.Maximum == "" }), err
	})
	p.Problems = g.wait()
	return p, ctx.Err()
}

func (a *App) readProject(ctx context.Context, cl *cactus.Client, id string) (*projectPage, error) {
	project, err := cl.Status(ctx, id)
	if err != nil {
		return nil, err
	}
	p := &projectPage{Project: project}
	var g gather
	section(&g, "binding", &p.Binding, func() (*cactus.Remote, error) {
		b, err := readBinding(ctx, cl, id)
		if b == nil && err == nil {
			err = errors.New(notBound)
		}
		return b, err
	})
	section(&g, "environments", &p.Environments, func() ([]environmentLine, error) {
		envs, err := cl.Environments(ctx, id)
		lines := make([]environmentLine, len(envs))
		for i, e := range envs {
			lines[i].Environment = e
		}
		return lines, err
	})
	section(&g, "deployments", &p.Deployments, func() ([]cactus.Deployment, error) { return cl.Deployments(ctx, id, "", 5, 0) })
	section(&g, "last_hour", &p.LastHour, func() (*traffic, error) {
		stats, err := cl.Stats(ctx, cactus.Past{Project: id, Since: "1h"})
		t := &traffic{}
		for _, s := range stats {
			t.Calls += s.Calls
			t.Errors += s.Errors
			t.P95 = max(t.P95, s.P95)
		}
		return t, err
	})
	section(&g, "limit", &p.Limit, func() (*cactus.Limit, error) { return point(cl.Limit(ctx, id)) })
	section(&g, "settings", &p.Settings, func() ([]cactus.Setting, error) {
		all, err := cl.Settings(ctx, id)
		return slices.DeleteFunc(append([]cactus.Setting{}, all...), func(s cactus.Setting) bool { return s.From == "default" || s.From == "platform" }), err
	})
	if ops.ReadProject(".") == id {
		p.Git = gitstate.Read(ctx, ".")
	}
	g.wait()
	for i := range p.Environments {
		if e := &p.Environments[i]; kind(e.Kind) == "environment" { // the others borrow theirs
			section(&g, "variables of "+e.Name, &e.Variables, func() (*int, error) { return count(cl.EnvNames(ctx, id, e.Name)) })
		}
	}
	p.Problems = g.wait()
	return p, ctx.Err()
}

func (a *App) overviewCmd() *cobra.Command {
	return a.asJSON(&cobra.Command{
		Use: "overview [project]", Short: "Show the platform, or one project, on one page", Args: args(0, 1),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			if len(pos) == 0 {
				p, err := a.readPlatform(ctx, cl)
				if err != nil {
					return err
				}
				return a.show(p, func(out output.Printer) error { return p.print(out) })
			}
			id, err := resolve(ctx, cl, pos[0])
			if err != nil {
				return err
			}
			p, err := a.readProject(ctx, cl, id)
			if err != nil {
				return err
			}
			if err := a.show(p, func(out output.Printer) error { return p.print(out) }); err != nil {
				return err
			}
			if p.Binding != nil || p.Problems["binding"] == notBound {
				a.checkBinding(p.Git, p.Binding)
			}
			return nil
		}),
	})
}

func (p *platformPage) print(out output.Printer) error {
	you := p.Problems["you"]
	if p.You != nil && you == "" {
		you = cmp.Or(p.You.User, p.You.Function, "an API token, not a user")
	}
	selected := "none (cactus project use)"
	if p.Selection != nil {
		selected = p.Selection.String()
	}
	number := func(n *int, name string) string {
		if n == nil {
			return p.Problems[name]
		}
		return fmt.Sprint(*n)
	}
	if err := out.List([][]any{
		{"Platform", p.API},
		{"Version", cmp.Or(p.Version, p.Problems["version"])},
		{"You", you},
		{"Selected", selected},
		{"Users", number(p.Users, "users")},
		{"Groups", number(p.Groups, "groups")},
	}); err != nil {
		return err
	}
	var rows [][]any
	for _, p := range p.Projects {
		rows = append(rows, []any{"  " + p.Name, output.State(p.Status), p.ID})
	}
	if err := block(out, "Projects", rows, p.Problems["projects"]); err != nil {
		return err
	}
	return block(out, "Settings that are not the default", settingRows(p.Settings), p.Problems["settings"])
}

func (p *projectPage) print(out output.Printer) error {
	bound := p.Problems["binding"]
	if p.Binding != nil && bound == "" {
		bound = p.Binding.String()
	}
	calls := p.Problems["last_hour"]
	if t := p.LastHour; t != nil && calls == "" {
		calls = fmt.Sprintf("%d calls, %d errors", t.Calls, t.Errors)
		if t.Calls > 0 {
			calls += ", p95 up to " + took(int64(t.P95))
		}
	}
	limit := p.Problems["limit"]
	if l := p.Limit; l != nil && limit == "" {
		switch {
		case l.Default:
			limit = "the default"
		case len(l.Allow) == 0:
			limit = "functions may do nothing on Cactus"
		default:
			limit = strings.Join(l.Allow, ", ")
		}
	}
	if err := out.List([][]any{
		{"Project", p.Project.Name},
		{"Id", p.Project.ID},
		{"Build", output.State(p.Project.Status)},
		{"Git", bound},
		{"Last hour", calls},
		{"Limit", limit},
	}); err != nil {
		return err
	}
	var rows [][]any
	for _, e := range p.Environments {
		names := make([]string, len(e.Functions))
		for i, f := range e.Functions {
			names[i] = f.Name
		}
		variables := ""
		if e.Variables != nil {
			variables = fmt.Sprintf("%d variables", *e.Variables)
		} else if s := p.Problems["variables of "+e.Name]; s != "" {
			variables = "variables: " + s
		}
		rows = append(rows, []any{"  " + e.Name, kind(e.Kind), ops.When(&e.UpdatedAt), commitOf(e), variables, cmp.Or(strings.Join(names, ", "), "(no functions)")})
	}
	if err := block(out, "Environments", rows, p.Problems["environments"]); err != nil {
		return err
	}
	rows = nil
	for _, r := range deploymentRows(p.Deployments) {
		r[0] = "  " + r[0].(string)
		rows = append(rows, r)
	}
	if err := block(out, "Last deployments", rows, p.Problems["deployments"]); err != nil {
		return err
	}
	if err := block(out, "Settings of the project", settingRows(p.Settings), p.Problems["settings"]); err != nil || p.Git == nil {
		return err
	}
	return gitBlock(out, p.Git)
}

func commitOf(e environmentLine) string {
	if e.Deployment == nil {
		return "-"
	}
	return ops.Name(*e.Deployment)
}

func settingRows(list []cactus.Setting) (rows [][]any) {
	for _, s := range list {
		most := ""
		if s.Maximum != "" {
			most = "at most " + s.Maximum
		}
		rows = append(rows, []any{"  " + s.Key, s.Value, s.From, most})
	}
	return rows
}

// block writes a titled list, or why it cannot be read.
func block(out output.Printer, title string, rows [][]any, problem string) error {
	fmt.Fprintf(out.W, "\n%s\n", title)
	if len(rows) == 0 {
		_, err := fmt.Fprintf(out.W, "  %s\n", cmp.Or(problem, "none"))
		return err
	}
	return out.List(rows)
}
