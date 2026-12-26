package tui

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/cactus-platform/saguaro/cli/internal/gitstate"
	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

type deploymentsPage struct {
	listPage
	most int
}

func (a *app) newDeployments() page {
	p := &deploymentsPage{listPage{base{app: a}, a.newList("Nothing was deployed since the platform records deployments.", "NUMBER", "ENVIRONMENT", "STATUS", "SOURCE", "COMMIT", "BY", "STARTED", "TOOK")}, 100}
	p.side = p.about
	return p
}

func (p *deploymentsPage) title() string { return "Deployments" }
func (p *deploymentsPage) every() time.Duration {
	if l, ok := p.last.([]cactus.Deployment); ok && slices.ContainsFunc(l, cactus.Deployment.Building) {
		return 2 * time.Second
	}
	return 5 * time.Second
}

func (p *deploymentsPage) read() func(context.Context) (any, error) {
	cl, id, most := p.cl, p.project.ID, p.most
	return func(ctx context.Context) (any, error) { return cl.Deployments(ctx, id, "", most, 0) }
}

func (p *deploymentsPage) take(v any) {
	p.rows = nil
	for _, d := range v.([]cactus.Deployment) {
		took := ops.Lasted(d)
		if d.Building() {
			took = short(p.now().Sub(d.StartedAt)) + "..."
		}
		p.rows = append(p.rows, row{id: d.ID, open: func() tea.Cmd { return p.openDeployment(d) }, cells: []string{
			fmt.Sprintf("#%d", d.Number), clean(cmp.Or(d.Environment, "-")), p.st.state(d.Status), clean(d.Source), cmp.Or(ops.Commit(d), "-"), clean(cmp.Or(d.By, "-")), p.ago(d.StartedAt), cmp.Or(took, "-")}})
	}
}

func (p *deploymentsPage) one() (cactus.Deployment, bool) {
	r, ok := p.current()
	if ok {
		for _, d := range p.last.([]cactus.Deployment) {
			if d.ID == r.id {
				return d, true
			}
		}
	}
	return cactus.Deployment{}, false
}

func (p *deploymentsPage) about(_ row, w, _ int) string {
	d, _ := p.one()
	return p.summary(d, w)
}

func (a *app) summary(d cactus.Deployment, w int) string {
	s := a.st.strong.Render(ops.Name(d)) + "  " + a.st.state(d.Status) + "\n\n" +
		a.facts(w, "environment", clean(cmp.Or(d.Environment, "not known")), "source", clean(d.Source), "branch or tag", clean(d.Ref), "commit", clean(d.Commit), "by", clean(d.By),
			"started", ops.When(&d.StartedAt), "took", ops.Lasted(d), "release", clean(d.Release))
	if d.Reason != "" {
		s += "\n\n" + a.st.bad.Render(wrap(clean(d.Reason), w))
	}
	return s
}

func (p *deploymentsPage) actions() []action {
	d, ok := p.one()
	back := waiting(ok, "deployment")
	switch {
	case ok && d.Status != "ready":
		back = "only what was deployed can be served again"
	case ok && d.Kind != "env" && d.Kind != "":
		back = "tags and previews cannot go back"
	}
	acts := []action{
		{key: "enter", name: "open", off: waiting(ok, "deployment"), run: func() tea.Cmd { return p.openDeployment(d) }},
		{key: "d", name: "deploy", need: "project.deploy", run: p.deploy},
		{key: "b", name: "roll back to it", need: "project.deploy", off: back, run: func() tea.Cmd { return p.rollback(d.Environment, &d) }},
	}
	if len(p.rows) == p.most && p.most < 200 {
		acts = append(acts, action{key: "m", name: "more", run: func() tea.Cmd { p.most = 200; return p.load() }})
	}
	return acts
}

// guarded returns the name to type before changing e, if it needs one.
func guarded(e cactus.Environment) string {
	if e.Restricted || e.Name == "prod" {
		return e.Name
	}
	return ""
}

// rollback serves an earlier deployment again: to, or the one before when nil.
func (a *app) rollback(env string, to *cactus.Deployment) tea.Cmd {
	type found struct {
		env cactus.Environment
		to  cactus.Deployment
	}
	id := a.project.ID
	return fetch(a, "reading "+env, func(ctx context.Context) (f found, err error) {
		if f.env, err = a.cl.Environment(ctx, id, env); err != nil {
			return f, err
		}
		if to != nil {
			if f.env.Deployment != nil && to.Release == f.env.Deployment.Release {
				return f, fmt.Errorf("%s serves %s already", env, ops.Name(*to))
			}
			f.to = *to
			return f, nil
		}
		f.to, err = ops.Earlier(ctx, a.cl, id, f.env)
		return f, err
	}, func(f found) tea.Cmd {
		text := fmt.Sprintf("%s serves %s now, and will serve %s of %s again. Nothing is built. The settings and the names of the variables come back too, not the values of secrets.",
			env, serving(f.env), ops.Name(f.to), ops.When(&f.to.StartedAt))
		return a.confirm("Roll back "+env, text, guarded(f.env), a.cliHere("rollback", fmt.Sprint(f.to.Number), "--env", env), func() tea.Cmd {
			return a.do("rolling back "+env, func(ctx context.Context) (string, error) {
				d, err := a.cl.Rollback(ctx, id, env, f.to.ID)
				return fmt.Sprintf("%s serves %s again, as deployment #%d", env, ops.Name(f.to), d.Number), err
			}, nil)
		})
	})
}

// deploymentPage is one deployment, while it runs and after.
type deploymentPage struct {
	base
	d    cactus.Deployment
	pane viewport.Model
}

func (a *app) openDeployment(d cactus.Deployment) tea.Cmd {
	return a.open(fmt.Sprintf("#%d", d.Number), &deploymentPage{base{app: a}, d, viewport.New()})
}

func (p *deploymentPage) title() string { return "Deployment" }
func (p *deploymentPage) every() time.Duration {
	if d, ok := p.last.(cactus.DeploymentDetail); ok && !d.Building() {
		return 0
	}
	return 2 * time.Second
}

func (p *deploymentPage) read() func(context.Context) (any, error) {
	cl, id, d := p.cl, p.project.ID, p.d.ID
	return func(ctx context.Context) (any, error) { return cl.Deployment(ctx, id, d) }
}

func (p *deploymentPage) take(v any) { p.d = v.(cactus.DeploymentDetail).Deployment }

func (p *deploymentPage) update(m tea.Msg) (tea.Cmd, bool) {
	if k, ok := m.(tea.KeyPressMsg); ok && !slices.Contains([]string{"up", "down", "j", "k", "pgup", "pgdown"}, k.String()) {
		return nil, false
	}
	var cmd tea.Cmd
	p.pane, cmd = p.pane.Update(m)
	return cmd, true
}

func (p *deploymentPage) view(w, h int) string {
	p.pane.SetWidth(w)
	p.pane.SetHeight(h)
	p.pane.SetContent(p.outcome(p.last.(cactus.DeploymentDetail), w))
	return p.pane.View()
}

// outcome is everything that is known about a deployment.
func (a *app) outcome(d cactus.DeploymentDetail, w int) string {
	s := "\n" + a.summary(d.Deployment, w)
	if d.Building() {
		s += "\n\n" + a.st.warn.Render("building for "+short(a.now().Sub(d.StartedAt)))
	}
	if len(d.Diagnostics) > 0 && !(len(d.Diagnostics) == 1 && d.Diagnostics[0] == d.Reason) {
		s += "\n\n" + a.st.title.Render("What was found in the code") + "\n" + paragraph(strings.Join(d.Diagnostics, "\n"), w)
	}
	if d.Output != "" {
		s += "\n\n" + a.st.title.Render("The end of the output of the build") + "\n" + wrap(strings.TrimSpace(output.Clean(d.Output)), w)
	}
	if d.OutputHidden {
		s += "\n\n" + a.st.dim.Render("The build wrote more, which needs log.read to be read.")
	}
	return s
}

func (p *deploymentPage) actions() []action {
	off := ""
	if p.d.Status != "ready" {
		off = "only what was deployed can be served again"
	} else if p.d.Kind != "env" && p.d.Kind != "" {
		off = "tags and previews cannot go back"
	}
	return []action{{key: "b", name: "roll back to it", need: "project.deploy", off: off, run: func() tea.Cmd { return p.rollback(p.d.Environment, &p.d) }}}
}

// deployPage takes a directory from its files to being live. It goes on when the
// user looks at something else.
type deployPage struct {
	base
	project cactus.Project
	dir     string
	env     string   // empty lets cactus.yaml say
	envs    []string // to choose from; empty when the platform cannot
	files   []cactus.File
	left    []cactus.Left
	archive []byte
	git     *gitstate.State
	other   bool // the directory belongs to another project

	phase   phase
	id      string // of the deployment
	failure error
	mu      sync.Mutex // guards what the upload writes
	sent    int64
	total   int64
}

type phase int

const (
	choosing phase = iota
	uploading
	building
	over
)

// deploy opens the last deployment made here while it runs, or prepares one.
func (a *app) deploy() tea.Cmd {
	if s := a.shipped; s != nil && s.project.ID == a.project.ID && (s.phase == uploading || s.phase == building) {
		return a.open("deploy", s)
	}
	p := &deployPage{base: base{app: a}, project: a.project, dir: a.opt.Dir}
	stages := a.stages
	return fetch(a, "packing "+p.dir, func(ctx context.Context) (*deployPage, error) {
		var err error
		if p.files, p.left, err = cactus.Files(p.dir); err != nil {
			return nil, err
		}
		if p.archive, err = cactus.ZipFiles(p.dir, p.files); err != nil {
			return nil, err
		}
		if len(p.archive) > cactus.MaxUpload {
			return nil, fmt.Errorf("the archive has %s, and the most is %s: leave files out with %s", output.Bytes(int64(len(p.archive))), output.Bytes(cactus.MaxUpload), cactus.IgnoreFile)
		}
		p.git = gitstate.Read(ctx, p.dir)
		here := ops.ReadProject(p.dir)
		p.other = here != p.project.ID
		if has, err := p.cl.HasDeployments(ctx); err != nil {
			return nil, err
		} else if has {
			p.envs = append([]string{""}, stages...)
			if all, err := p.cl.Environments(ctx, p.project.ID); err == nil {
				for _, e := range all {
					if (e.Kind == "env" || e.Kind == "") && !slices.Contains(p.envs, e.Name) {
						p.envs = append(p.envs, e.Name)
					}
				}
			}
		}
		return p, nil
	}, func(p *deployPage) tea.Cmd { return a.open("deploy", p) })
}

func (p *deployPage) title() string { return "Deploy" }

func (p *deployPage) every() time.Duration {
	switch p.phase {
	case uploading:
		return 200 * time.Millisecond
	case building:
		return 2 * time.Second
	}
	return 0
}

func (p *deployPage) read() func(context.Context) (any, error) {
	switch p.phase {
	case uploading:
		return func(context.Context) (any, error) {
			p.mu.Lock()
			defer p.mu.Unlock()
			return [2]int64{p.sent, p.total}, nil
		}
	case building, over:
		if p.failure != nil {
			return nil
		}
		cl, project, id := p.cl, p.project.ID, p.id
		return func(ctx context.Context) (any, error) {
			if id == "" { // an older platform
				return cl.Status(ctx, project)
			}
			return cl.Deployment(ctx, project, id)
		}
	}
	return nil
}

func (p *deployPage) take(v any) {
	switch v := v.(type) {
	case cactus.DeploymentDetail:
		if !v.Building() {
			p.phase = over
		}
	case cactus.Project:
		if v.Status == "ready" || v.Status == "failed" {
			p.phase = over
		}
	}
}

func (p *deployPage) send() tea.Cmd {
	p.phase, p.shipped = uploading, p
	source := cactus.Source{Project: p.project.ID, Environment: p.env, Progress: func(sent, total int64) {
		p.mu.Lock()
		p.sent, p.total = sent, total
		p.mu.Unlock()
	}}
	if p.git != nil {
		source.Commit, source.Ref, source.Dirty = p.git.Commit, p.git.Branch, p.git.Changed+p.git.Untracked > 0
	}
	cl := p.cl
	return tea.Batch(p.load(), func() tea.Msg {
		up, err := cl.Deploy(p.ctx, source, bytes.NewReader(p.archive)) // not that of the page: leaving it does not stop this
		return then(func() tea.Cmd {
			p.have, p.last, p.loading = false, nil, false
			if p.phase, p.id = building, up.Deployment; err != nil {
				p.phase, p.failure = over, err
			}
			if p.page() != page(p) {
				if err != nil {
					p.fail(fmt.Errorf("the upload failed: %w", err))
				} else {
					p.say("uploaded; the build goes on: D shows it")
				}
				return nil
			}
			return p.show()
		})
	})
}

func (p *deployPage) view(w, h int) string {
	target := cmp.Or(clean(p.env), "the main environment of cactus.yaml")
	switch {
	case p.failure != nil:
		return "\n" + p.st.bad.Render("! ") + "The upload failed: " + wrap(p.explain(p.failure), w-20)
	case p.phase == uploading:
		p.mu.Lock()
		sent, total := p.sent, p.total
		p.mu.Unlock()
		if total == 0 || sent == total {
			return "\nSent " + output.Bytes(total) + ", waiting for the platform..."
		}
		bar := progress.New(progress.WithWidth(min(w-30, 60)), progress.WithColors(p.st.accent.GetForeground()))
		return "\nUploading to " + target + "\n\n" + bar.ViewAs(float64(sent)/float64(total)) + "  " + output.Bytes(sent) + " of " + output.Bytes(total)
	case p.phase != choosing:
		switch v := p.last.(type) {
		case cactus.DeploymentDetail:
			s := p.outcome(v, w)
			if v.Status == "ready" {
				s += "\n\n" + p.st.good.Render("It is live in "+clean(v.Environment)+".")
			}
			return s
		case cactus.Project:
			return "\nstatus: " + p.st.state(v.Status)
		}
		return "\nbuilding..."
	}

	var size int64
	for _, f := range p.files {
		size += f.Size
	}
	git := "not in a Git repository"
	if g := p.git; g != nil {
		git = strings.TrimSpace(cmp.Or(g.Branch, "no branch") + " " + gitstate.Short(g.Commit) + " " + g.Subject)
		if n := g.Changed + g.Untracked; n > 0 {
			git += fmt.Sprintf(" (and %s that are not committed)", plural(n, "file"))
		}
		if g.Ahead != nil && *g.Ahead > 0 {
			git += fmt.Sprintf(" (%s not pushed)", plural(*g.Ahead, "commit"))
		}
	}
	s := "\n" + p.facts(w, "directory", clean(p.dir), "project", clean(p.project.Name), "environment", target, "git", clean(git),
		"sends", fmt.Sprintf("%s, %s, packed %s", plural(len(p.files), "file"), output.Bytes(size), output.Bytes(int64(len(p.archive)))))
	if p.other {
		s += "\n\n" + p.st.warn.Render(wrap("! This directory does not belong to "+clean(p.project.Name)+": its "+ops.ProjectFile+" names another project, or there is none.", w))
	}
	room := h - strings.Count(s, "\n") - 3
	names := []string{"", p.st.title.Render("Files")}
	for _, l := range p.left {
		names = append(names, p.st.warn.Render("- "+clean(l.Name))+p.st.dim.Render("  left out: "+string(l.Why)))
	}
	for _, f := range p.files {
		names = append(names, "  "+clean(f.Name)+p.st.dim.Render("  "+output.Bytes(f.Size)))
	}
	if len(names) > room && room > 2 {
		more := len(names) - room + 1
		names = append(names[:room-1], p.st.dim.Render(fmt.Sprintf("  and %d more: cactus deploy --dry-run lists them", more)))
	}
	return s + "\n" + strings.Join(names, "\n")
}

func (p *deployPage) actions() []action {
	switch p.phase {
	case choosing:
		off := ""
		if len(p.envs) == 0 {
			off = "the platform must be upgraded to deploy to a chosen environment"
		}
		return []action{
			{key: "enter", name: "deploy", need: "project.deploy", run: p.agree},
			{key: "e", name: "environment", off: off, run: func() tea.Cmd {
				var opts []huh.Option[string]
				for _, e := range p.envs {
					opts = append(opts, huh.NewOption(cmp.Or(clean(e), "the main one of cactus.yaml"), e))
				}
				env := p.env
				return p.ask("Deploy to", "It must be declared in cactus.yaml.", nil, func() tea.Cmd { p.env = env; return nil }, huh.NewSelect[string]().Options(opts...).Value(&env))
			}},
		}
	case over:
		return []action{{key: "d", name: "deploy again", need: "project.deploy", run: func() tea.Cmd { p.back(); return p.deploy() }}}
	}
	return nil
}

func (p *deployPage) agree() tea.Cmd {
	args := []string{"deploy"}
	if p.dir != "." {
		args = append(args, p.dir)
	}
	if p.env != "" {
		args = append(args, "--env", p.env)
	}
	text := "This builds the code, and serves it in " + cmp.Or(p.env, "the main environment of cactus.yaml") + " when that works."
	if p.other {
		text += " The directory does not belong to this project."
	}
	return p.confirm("Deploy "+p.project.Name, text, "", p.cliHere(args...), p.send)
}

var errNoStages = errors.New(`the project has no stages: add a line such as "stages: [dev, prod]" to cactus.yaml, and deploy`)
